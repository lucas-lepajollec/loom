package loom

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

// engineDetails describes the linked engine serving discussions: what its
// server reports about the model (loaded or asleep, inputs, context) and the
// sampling values it applies when a request leaves them unset.
type engineDetails struct {
	OK       bool               `json:"ok"`
	Linked   bool               `json:"linked"`
	Name     string             `json:"name,omitempty"`
	Kind     string             `json:"kind,omitempty"`
	URL      string             `json:"url,omitempty"`
	Hostname string             `json:"hostname,omitempty"`
	Version  string             `json:"version,omitempty"`
	Model    string             `json:"model,omitempty"`
	Loaded   *bool              `json:"loaded,omitempty"`
	Loading  bool               `json:"loading,omitempty"`
	Busy     *bool              `json:"busy,omitempty"`
	Inputs   []string           `json:"inputs,omitempty"`
	Context  int                `json:"context,omitempty"`
	Slots    int                `json:"slots,omitempty"`
	Sampling map[string]float64 `json:"sampling,omitempty"`
}

// GET /api/engine/details: without a linked engine, Loom's own llama.cpp has
// its parameters panel and nothing more is reported here.
func handleEngineDetails(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	sendJSON(w, 200, engineDetails{OK: true})
}

var linkedSamplingKeys = []string{"temperature", "top_p", "top_k", "min_p", "repeat_penalty", "presence_penalty", "frequency_penalty"}

func probeEngineDetails(ctx context.Context, n *engineNode) engineDetails {
	d := engineDetails{OK: true, Linked: true, Kind: n.Kind, URL: n.V1, Hostname: directHostname(n), Model: n.Model, Context: n.Ctx}
	if snapshot, _, err := engineConnectionSnapshot(); err == nil {
		for _, p := range snapshot {
			if p.Active || p.ID == n.ProfileID {
				d.Name = p.Name
				break
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var (
		models struct {
			Data []struct {
				ID     string          `json:"id"`
				Status json.RawMessage `json:"status"`
				Arch   struct {
					Inputs []string `json:"input_modalities"`
				} `json:"architecture"`
			} `json:"data"`
		}
		health struct {
			Loaded  *bool `json:"loaded"`
			Loading bool  `json:"loading"`
			Images  *bool `json:"images"`
			Context int   `json:"max_context"`
		}
		props struct {
			Settings struct {
				Ctx    int            `json:"n_ctx"`
				Params map[string]any `json:"params"`
			} `json:"default_generation_settings"`
			Slots int    `json:"total_slots"`
			Build string `json:"build_info"`
		}
		status struct {
			Busy *bool `json:"busy"`
		}
		wg sync.WaitGroup
	)
	wg.Go(func() { _, _ = directGET(ctx, n.V1, "/v1/models", n.APIKey, &models) })
	wg.Go(func() { _, _ = directGET(ctx, n.V1, "/health", n.APIKey, &health) })
	wg.Go(func() { _, _ = directGET(ctx, n.V1, "/props", n.APIKey, &props) })
	if n.Kind == "strata" {
		wg.Go(func() { _, _ = directGET(ctx, n.V1, "/status", n.APIKey, &status) })
	}
	wg.Wait()
	for _, m := range models.Data {
		if m.ID != n.Model && len(models.Data) > 1 {
			continue
		}
		d.Inputs = m.Arch.Inputs
		var state struct {
			Value string `json:"value"`
		}
		if json.Unmarshal(m.Status, &state) == nil && state.Value != "" {
			loaded := state.Value == "loaded"
			d.Loaded = &loaded
			d.Loading = state.Value == "loading"
		}
		break
	}
	if health.Loaded != nil {
		d.Loaded, d.Loading = health.Loaded, health.Loading
	}
	if len(d.Inputs) == 0 && health.Images != nil {
		d.Inputs = []string{"text"}
		if *health.Images {
			d.Inputs = append(d.Inputs, "image")
		}
	}
	d.Context = max(d.Context, health.Context, props.Settings.Ctx)
	d.Slots, d.Version, d.Busy = props.Slots, props.Build, status.Busy
	for _, key := range linkedSamplingKeys {
		if value, ok := props.Settings.Params[key].(float64); ok {
			if d.Sampling == nil {
				d.Sampling = map[string]float64{}
			}
			d.Sampling[key] = value
		}
	}
	return d
}
