package loom

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

type catalogModelWire struct {
	SupportedParams json.RawMessage `json:"supported_parameters"`
	EffortLevels    json.RawMessage `json:"reasoning_effort_levels"`
	Architecture    json.RawMessage `json:"architecture"`
	Capabilities    json.RawMessage `json:"capabilities"`
}

type catalogModelFeatures struct {
	Known      bool     `json:"known"`
	Params     []string `json:"params,omitempty"`
	Effort     []string `json:"effort,omitempty"`
	Vision     bool     `json:"vision"`
	Tools      bool     `json:"tools"`
	ToolsKnown bool     `json:"tools_known"`
	Reasoning  bool     `json:"reasoning"`
}

func (w catalogModelWire) features() catalogModelFeatures {
	var params, capabilities, efforts []string
	var architecture struct {
		Inputs []string `json:"input_modalities"`
	}
	_ = json.Unmarshal(w.SupportedParams, &params)
	_ = json.Unmarshal(w.EffortLevels, &efforts)
	_ = json.Unmarshal(w.Capabilities, &capabilities)
	_ = json.Unmarshal(w.Architecture, &architecture)
	features := catalogModelFeatures{Known: params != nil || capabilities != nil || architecture.Inputs != nil}
	for _, key := range []string{"temperature", "top_p", "seed", "max_tokens", "max_completion_tokens", "reasoning_effort"} {
		if slices.Contains(params, key) {
			features.Params = append(features.Params, key)
		}
	}
	for _, level := range []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"} {
		if slices.Contains(efforts, level) {
			features.Effort = append(features.Effort, level)
		}
	}
	features.Vision = slices.Contains(architecture.Inputs, "image") || slices.Contains(capabilities, "vision")
	features.ToolsKnown = params != nil || capabilities != nil
	features.Tools = slices.Contains(params, "tools") || slices.Contains(capabilities, "tools")
	features.Reasoning = slices.Contains(params, "reasoning") || slices.Contains(params, "reasoning_effort") || slices.Contains(capabilities, "thinking")
	return features
}

type generationControl struct {
	Key     string   `json:"key"`
	Min     float64  `json:"min,omitempty"`
	Max     float64  `json:"max,omitempty"`
	Step    float64  `json:"step,omitempty"`
	Choices []string `json:"choices,omitempty"`
}

func generationControls(f catalogModelFeatures, window int) []generationControl {
	out := []generationControl{}
	limits := []generationControl{
		{Key: "temperature", Max: 2, Step: .05},
		{Key: "top_p", Max: 1, Step: .01},
		{Key: "seed", Min: 0, Max: math.MaxInt32, Step: 1},
	}
	if window > 1 {
		key := "max_tokens"
		if slices.Contains(f.Params, "max_completion_tokens") {
			key = "max_completion_tokens"
		}
		limits = append(limits, generationControl{Key: key, Min: 1, Max: float64(window - 1), Step: 1})
	}
	if len(f.Effort) > 0 {
		limits = append(limits, generationControl{Key: "reasoning_effort", Choices: f.Effort})
	}
	for _, control := range limits {
		if slices.Contains(f.Params, control.Key) {
			out = append(out, control)
		}
	}
	return out
}

func generationPayload(f catalogModelFeatures, values map[string]string, window int) map[string]any {
	out := map[string]any{}
	for _, spec := range generationControls(f, window) {
		raw := values[spec.Key]
		if len(spec.Choices) > 0 {
			if slices.Contains(spec.Choices, raw) {
				out[spec.Key] = raw
			}
			continue
		}
		if spec.Step == 1 {
			if n, err := strconv.ParseInt(raw, 10, 32); err == nil && float64(n) >= spec.Min && float64(n) <= spec.Max {
				out[spec.Key] = n
			}
		} else if n, err := strconv.ParseFloat(raw, 64); err == nil && n >= spec.Min && n <= spec.Max {
			out[spec.Key] = n
		}
	}
	return out
}

type modelSettings struct {
	OK       bool                 `json:"ok"`
	Model    string               `json:"model"`
	Context  int                  `json:"context,omitempty"`
	Features catalogModelFeatures `json:"features"`
	Controls []generationControl  `json:"controls,omitempty"`
	Values   map[string]string    `json:"values,omitempty"`
}

func cloudModelSettings(s RuntimeSession) modelSettings {
	out := modelSettings{OK: true, Model: s.Model}
	var p CloudProvider
	if getStoreJSON(bkProviders, s.ProviderID, &p) && p.Endpoint == s.Endpoint {
		out.Context = p.ContextWindows[s.Model]
		out.Features = p.ModelFeatures[s.Model]
		out.Controls = generationControls(out.Features, out.Context)
		out.Values = s.Generation
		// The discussion pipeline forwards text and function calls. Image
		// capability of the upstream model alone does not enable uploads.
		out.Features.Vision = false
	}
	return out
}

func directDiscussionModelSettings(ctx context.Context, n *engineNode, model string) modelSettings {
	out := modelSettings{OK: true, Model: model}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var models directModelList
	if code, err := directGET(ctx, n.V1, "/v1/models", n.APIKey, &models); err == nil && code == 200 {
		for _, entry := range models.Data {
			if entry.ID != model {
				continue
			}
			out.Features = entry.catalogModelWire.features()
			out.Context = entry.contextLimit()
			break
		}
	}
	if out.Context == 0 && n.Direct && (n.Kind == "lmstudio" || n.Kind == "ollama") {
		out.Context = probeDirectNative(ctx, n.V1, n.APIKey, n.Kind).Details[model].MaxContext
	}
	if model == n.Model && out.Context <= 0 {
		out.Context = n.Ctx
	}
	return out
}

func handleDiscussionModelSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !usageVaultAccess(w) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		if id := r.URL.Query().Get("id"); id != "" {
			s, ok := workspaceSessions.get(id)
			if !ok || s.RuntimeID != "openai-compatible" {
				sendJSON(w, 404, map[string]any{"error": "cloud discussion unavailable"})
				return
			}
			sendJSON(w, 200, cloudModelSettings(s))
			return
		}
		n := currentEngineNode()
		model := strings.TrimSpace(r.URL.Query().Get("model"))
		if n != nil && (n.Direct || n.Role == "engine-node") && model != "" && len(model) <= 512 {
			sendJSON(w, 200, directDiscussionModelSettings(r.Context(), n, model))
			return
		}
		sendJSON(w, 200, modelSettings{OK: true, Model: model})
	case http.MethodPost:
		var input struct {
			ID         string            `json:"id"`
			ProviderID string            `json:"provider_id"`
			Model      string            `json:"model"`
			Endpoint   string            `json:"endpoint"`
			Values     map[string]string `json:"values"`
		}
		if !workspaceDecode(w, r, &input) {
			return
		}
		m := workspaceSessions
		m.mu.Lock()
		defer m.mu.Unlock()
		s, ok := m.getLocked(input.ID)
		if !ok || s.RuntimeID != "openai-compatible" || s.ProviderID != input.ProviderID || s.Model != input.Model || s.Endpoint != input.Endpoint || m.runs[s.ID] != nil || m.preparing[s.ID] {
			sendJSON(w, 409, map[string]any{"error": "discussion model changed or is busy"})
			return
		}
		if err := saveCloudModelSettings(s, input.Values); err != nil {
			sendJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true})
	default:
		workspaceMethod(w, r, http.MethodGet)
	}
}

func saveCloudModelSettings(s RuntimeSession, values map[string]string) error {
	settings := cloudModelSettings(s)
	if len(generationPayload(settings.Features, values, settings.Context)) != len(values) {
		return errors.New("unsupported or invalid model setting")
	}
	s.Generation = values
	s.UpdatedAt = time.Now().UnixMilli()
	return putStoreJSON(bkRuntimeSessions, s.ID, s)
}
