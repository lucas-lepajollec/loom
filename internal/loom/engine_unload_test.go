package loom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
)

func TestUnloadDirectUsesEachEngineAPI(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		mu.Unlock()
		switch r.URL.Path {
		case "/api/ps":
			_, _ = w.Write([]byte(`{"models":[{"name":"qwen3:8b"},{"name":"gemma3:4b"}]}`))
		case "/api/generate":
			if body["keep_alive"] != float64(0) {
				w.WriteHeader(400)
			}
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"a","status":{"value":"loaded"}},{"id":"b","status":{"value":"unloaded"}}]}`))
		case "/api/v1/models":
			_, _ = w.Write([]byte(`{"models":[{"loaded_instances":[{"id":"phi-4"}]}]}`))
		case "/models/unload", "/api/v1/models/unload", "/unload":
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	run := func(n engineNode, model string) ([]string, error) {
		mu.Lock()
		calls = nil
		mu.Unlock()
		n.V1 = srv.URL
		err := unloadDirect(context.Background(), &n, model)
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls), err
	}

	got, err := run(engineNode{Kind: "ollama"}, "")
	if err != nil || !slices.Equal(got, []string{"GET /api/ps", "POST /api/generate", "POST /api/generate"}) {
		t.Fatalf("ollama: %v %v", got, err)
	}
	got, err = run(engineNode{Kind: "llama.cpp", Router: true}, "")
	if err != nil || !slices.Equal(got, []string{"GET /v1/models", "POST /models/unload"}) {
		t.Fatalf("router: %v %v", got, err)
	}
	got, err = run(engineNode{Kind: "lmstudio"}, "")
	if err != nil || !slices.Equal(got, []string{"GET /api/v1/models", "POST /api/v1/models/unload"}) {
		t.Fatalf("lmstudio: %v %v", got, err)
	}
	for _, kind := range []string{"strata", "basalt"} {
		got, err = run(engineNode{Kind: kind}, "")
		if err != nil || !slices.Equal(got, []string{"POST /unload?wait=30"}) {
			t.Fatalf("%s: %v %v", kind, got, err)
		}
	}
	if _, err = run(engineNode{Kind: "koboldcpp"}, ""); err != errUnloadUnsupported {
		t.Fatalf("an engine without an unload API must say so, got %v", err)
	}
}
