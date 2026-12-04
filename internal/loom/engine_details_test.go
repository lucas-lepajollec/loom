package loom

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEngineDetailsReadWhatTheLinkedServerReports(t *testing.T) {
	testHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			io.WriteString(w, `{"data":[{"id":"qwen","owned_by":"strata","status":{"value":"unloaded"},"architecture":{"input_modalities":["text","image"]}}]}`)
		case "/health":
			io.WriteString(w, `{"status":"ok","max_context":98304,"loaded":false}`)
		case "/props":
			io.WriteString(w, `{"default_generation_settings":{"n_ctx":98304,"params":{"temperature":1.0,"top_p":0.95,"top_k":20,"n_predict":-1}},"total_slots":1}`)
		case "/status":
			io.WriteString(w, `{"busy":true}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	d := probeEngineDetails(context.Background(), &engineNode{Direct: true, Kind: "strata", V1: srv.URL, Model: "qwen", Hostname: "tower"})
	if d.Loaded == nil || *d.Loaded || d.Context != 98304 || d.Slots != 1 || len(d.Inputs) != 2 || d.Busy == nil || !*d.Busy {
		t.Fatalf("details = %+v", d)
	}
	if d.Sampling["temperature"] != 1 || d.Sampling["top_k"] != 20 || len(d.Sampling) != 3 {
		t.Fatalf("sampling = %v", d.Sampling)
	}
}

func TestLlamaBuildVersionsReadEachBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script binary")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "llama-server")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 'version: 1.1.0-dev (build 12845, commit b80ec40d0)'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	got := llamaBuildVersions([]string{bin, filepath.Join(dir, "missing"), ""})
	if len(got) != 1 || got[bin] != "b12845" {
		t.Fatalf("versions = %v", got)
	}
}
