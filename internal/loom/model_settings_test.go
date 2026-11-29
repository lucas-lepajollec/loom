package loom

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestCloudModelSettingsFollowCatalogAndReachProvider(t *testing.T) {
	testHome(t)
	var payload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"tunable","context_length":8192,"supported_parameters":["temperature","seed","max_completion_tokens","reasoning_effort"],"reasoning_effort_levels":["low","high"]},{"id":"fixed","supported_parameters":[]}]}`)
		case "/v1/chat/completions":
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Fixture\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	_, windows, features, err := cloudModelCatalog(context.Background(), srv.URL+"/v1", "fixture-key", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	p := CloudProvider{Endpoint: srv.URL + "/v1", Model: "tunable", ContextWindows: windows, ModelFeatures: features}
	config := map[string]string{"temperature": "0.3", "seed": "9", "max_completion_tokens": "42", "reasoning_effort": "high", "top_p": "0.4"}
	run := func() {
		t.Helper()
		payload = nil
		a := cloudRuntimeAdapter{provider: p, key: "fixture-key", client: srv.Client(), generation: config}
		if _, err := a.Run(context.Background(), RuntimeTurn{MaxTokens: 20, Caps: Caps{Internet: true}}, func(StreamEvent) bool { return true }); err != nil {
			t.Fatal(err)
		}
	}
	run()
	for field, want := range map[string]any{"temperature": 0.3, "seed": float64(9), "max_completion_tokens": float64(42), "reasoning_effort": "high"} {
		if !reflect.DeepEqual(payload[field], want) {
			t.Fatalf("%s = %#v, want %#v", field, payload[field], want)
		}
	}
	if payload["top_p"] != nil || payload["tools"] != nil || payload["max_tokens"] != nil {
		t.Fatalf("provider received unsupported options: %v", payload)
	}
	p.Model = "fixed"
	run()
	if payload["temperature"] != nil || payload["seed"] != nil || payload["reasoning_effort"] != nil || payload["max_completion_tokens"] != nil {
		t.Fatalf("settings from previous model carried over: %v", payload)
	}
}

func TestDirectModelSettingsDoNotReuseAnotherModelsContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/models") {
			t.Error(r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"vision","max_context_length":32000,"capabilities":["vision","tools"]},{"id":"text","max_model_len":4096}]}`)
	}))
	defer srv.Close()
	n := &engineNode{V1: srv.URL, Model: "vision", Ctx: 32000, Direct: true}
	vision := directDiscussionModelSettings(context.Background(), n, "vision")
	text := directDiscussionModelSettings(context.Background(), n, "text")
	unknown := directDiscussionModelSettings(context.Background(), n, "other")
	if !vision.Features.Tools || !vision.Features.Vision || vision.Context != 32000 || text.Features.Vision || text.Context != 4096 || unknown.Context != 0 {
		t.Fatalf("incorrect model-specific capabilities: %+v, %+v, %+v", vision, text, unknown)
	}
}
