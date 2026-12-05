package loom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// errUnloadUnsupported: the engine has no API to free its memory and Loom
// did not start it, so only stopping it on its machine frees the GPU.
var errUnloadUnsupported = errors.New("this engine cannot unload a model from its API: stop it on its machine")

func directPOST(ctx context.Context, base, path, key string, body any) (int, error) {
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+path, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := nodeClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, nil
}

// unloadDirect frees the memory of a linked engine through its own API:
// one model when named, otherwise every loaded model. The engine keeps
// running and loads a model again on the next request.
func unloadDirect(ctx context.Context, n *engineNode, model string) error {
	base, _, err := cleanDirectURL(n.V1)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	key := n.APIKey
	post := func(path string, body any) error {
		code, err := directPOST(ctx, base, path, key, body)
		if err != nil {
			return fmt.Errorf("engine unreachable: %w", err)
		}
		if code < 200 || code > 299 {
			return fmt.Errorf("%s: HTTP %d", path, code)
		}
		return nil
	}
	each := func(loaded []string, unload func(string) error) error {
		if model != "" {
			loaded = []string{model}
		}
		for _, id := range loaded {
			if err := unload(id); err != nil {
				return err
			}
		}
		return nil
	}
	switch {
	case n.Kind == "ollama":
		var ps struct {
			Models []struct{ Name, Model string } `json:"models"`
		}
		if _, err := directGET(ctx, base, "/api/ps", key, &ps); err != nil {
			return fmt.Errorf("engine unreachable: %w", err)
		}
		loaded := []string{}
		for _, m := range ps.Models {
			loaded = append(loaded, cmpOr(m.Name, m.Model))
		}
		return each(loaded, func(id string) error {
			return post("/api/generate", map[string]any{"model": id, "keep_alive": 0, "stream": false})
		})
	case n.Kind == "lmstudio":
		var list struct {
			Models []struct {
				Instances []struct {
					ID string `json:"id"`
				} `json:"loaded_instances"`
			} `json:"models"`
		}
		if code, err := directGET(ctx, base, "/api/v1/models", key, &list); err != nil || code != 200 {
			return errors.New("LM Studio 0.4 or newer is needed to unload a model from Loom")
		}
		loaded := []string{}
		for _, m := range list.Models {
			for _, in := range m.Instances {
				loaded = append(loaded, in.ID)
			}
		}
		return each(loaded, func(id string) error { return post("/api/v1/models/unload", map[string]string{"instance_id": id}) })
	case n.Router:
		var list struct {
			Data []struct {
				ID     string `json:"id"`
				Status struct {
					Value string `json:"value"`
				} `json:"status"`
			} `json:"data"`
		}
		if _, err := directGET(ctx, base, "/v1/models", key, &list); err != nil {
			return fmt.Errorf("engine unreachable: %w", err)
		}
		loaded := []string{}
		for _, m := range list.Data {
			if m.Status.Value == "loaded" || m.Status.Value == "loading" {
				loaded = append(loaded, m.ID)
			}
		}
		return each(loaded, func(id string) error { return post("/models/unload", map[string]string{"model": id}) })
	case n.Kind == "strata" || n.Kind == "basalt":
		// Both serve one model and free the GPU between requests on /unload;
		// a request still running answers 409, so wait for it a little.
		code, err := directPOST(ctx, base, "/unload?wait=30", key, map[string]any{})
		switch {
		case err != nil:
			return fmt.Errorf("engine unreachable: %w", err)
		case code == http.StatusConflict:
			return errors.New("a request is still running: unload again once it ends")
		case code < 200 || code > 299:
			return fmt.Errorf("/unload: HTTP %d", code)
		}
		return nil
	case n.Kind == "tabbyapi":
		return post("/v1/model/unload", map[string]any{})
	case n.Kind == "lemonade":
		return post("/api/v1/unload", map[string]any{})
	case n.Kind == "vllm":
		// Sleep mode frees the weights and the KV cache; vLLM wakes on /wake_up.
		if post("/sleep?level=1", map[string]any{}) == nil {
			return nil
		}
	case n.Kind == "sglang":
		if post("/release_memory_occupation", map[string]any{}) == nil {
			return nil
		}
	}
	return errUnloadUnsupported
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// unloadCurrentDirect unloads the active linked engine; an engine Loom
// started itself and that cannot unload from its API is stopped instead.
func unloadCurrentDirect(ctx context.Context, n *engineNode, model string) error {
	err := unloadDirect(ctx, n, model)
	if err != nil && stopManagedDirect(n) {
		return nil
	}
	return err
}
