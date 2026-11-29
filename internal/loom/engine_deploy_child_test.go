package loom

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestGuidedRecipesAndMemory(t *testing.T) {
	testHome(t)
	tools := []string{"git", "cmake", "cxx", "uv", "tar", "zstd", "vulkan"}
	linux := catalogHost{OS: "linux", Arch: "amd64", RAMMiB: 16000, VRAMMiB: 12288, Glibc: "2.39",
		Accelerators: []string{"CPU", "CUDA"}, NVIDIACap: "8.6", NVIDIADriver: "590.10"}
	for _, tc := range []struct{ kind, backend, file string }{
		{"ollama", "", "ollama-linux-amd64.tar.zst"},
		{"koboldcpp", "cuda", "koboldcpp-linux-x64"},
		{"mistral.rs", "cuda", "mistralrs-cuda128-sm86-x86_64-unknown-linux-gnu.tar.gz"},
		{"lemonade", "cpu", "lemonade-embeddable-2026.48.3-ubuntu-x64.tar.gz"},
	} {
		recipe, reason := selectGuidedRecipe(tc.kind, linux, tools, false)
		if reason != "" || recipe.backend != tc.backend || len(recipe.assets) == 0 || recipe.assets[0].file != tc.file {
			t.Errorf("%s: %+v, %s", tc.kind, recipe, reason)
		}
	}
	withTools := quickTarget(linux, "ssh", true, true, false, tools...)
	if opt, err := deployOption(withTools, "tabbyapi", ""); err != nil || opt.Model != "Qwen3-4B-exl3-4bpw" {
		t.Fatalf("Tabby 12 GiB: %+v, %v", opt, err)
	}
	linux.VRAMMiB = 4096
	limited := quickTarget(linux, "node", true, true, false, tools...)
	if _, err := deployOption(limited, "tabbyapi", "Qwen3-4B-exl3-4bpw"); err == nil || err.Error() != "memory" {
		t.Fatalf("large model accepted on smaller target: %v", err)
	}
	if _, err := deployOption(limited, "koboldcpp", "../model.gguf"); err == nil || err.Error() != "model" {
		t.Fatalf("unknown starter accepted: %v", err)
	}
	for _, kind := range []string{"exo", "lmstudio", "strata", "basalt", "ktransformers"} {
		i := slices.IndexFunc(limited.Options, func(o engineDeployOption) bool { return o.Kind == kind })
		if i < 0 || limited.Options[i].Reason == "" || limited.Options[i].Command == "" || limited.Options[i].Guide == "" || limited.Options[i].Port == 0 {
			t.Errorf("incomplete guide: %s", kind)
		}
	}
}

func TestGuidedReleaseVerifiesBeforePublishing(t *testing.T) {
	testHome(t)
	const contents = "fixture engine, never executed"
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		io.WriteString(w, contents)
	}))
	defer srv.Close()
	artifact := guidedArtifact{file: "fixture", url: srv.URL, sha256: fmt.Sprintf("%x", sha256.Sum256([]byte(contents))), size: int64(len(contents))}
	progress := func(engineDeployUpdate) {}
	for range 2 {
		dir, err := installGuidedRelease(context.Background(), "fixture", guidedRecipe{variant: "v1", binary: "fixture", assets: []guidedArtifact{artifact}}, progress)
		if err != nil || !regularFile(filepath.Join(dir, "fixture")) {
			t.Fatalf("install: %s, %v", dir, err)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("completed install fetched %d times", requests.Load())
	}
	artifact.sha256 = strings.Repeat("0", 64)
	if _, err := installGuidedRelease(context.Background(), "fixture", guidedRecipe{variant: "v2", binary: "fixture", assets: []guidedArtifact{artifact}}, progress); err == nil {
		t.Fatal("accepted an unverified release")
	}
	if isDir(filepath.Join(guidedEngineDir("fixture"), "v2")) {
		t.Fatal("failed checksum left a published install")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := installGuidedRelease(ctx, "fixture", guidedRecipe{variant: "v3", binary: "fixture", assets: []guidedArtifact{artifact}}, progress); err == nil || requests.Load() != 2 {
		t.Fatalf("cancelled install reached upstream: %d, %v", requests.Load(), err)
	}
}

func TestGuidedChildFixtureProcess(t *testing.T) {
	mode := os.Getenv("LOOM_GUIDED_ENGINE_FIXTURE")
	if mode == "" {
		return
	}
	if mode == "exit" {
		os.Exit(3)
	}
	var pulled atomic.Pointer[string]
	pulled.Store(new(""))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"version":"fixture"}`) })
	mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) {
		sendJSON(w, 200, map[string]any{"models": []map[string]string{{"name": *pulled.Load(), "digest": ollamaStarterDigests[*pulled.Load()]}}})
	})
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		sendJSON(w, 200, map[string]any{"data": []map[string]string{{"id": *pulled.Load(), "owned_by": "ollama"}}})
	})
	mux.HandleFunc("POST /api/pull", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Model string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if mode == "stall" {
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		pulled.Store(&req.Model)
		io.WriteString(w, "{\"status\":\"downloading\",\"total\":10,\"completed\":8}\n{\"status\":\"success\"}\n")
	})
	mux.HandleFunc("POST /api/generate", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Model, Prompt string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Model != *pulled.Load() || req.Prompt != "" {
			w.WriteHeader(400)
			return
		}
		io.WriteString(w, `{"done":true}`)
	})
	ln, err := net.Listen("tcp", os.Getenv("OLLAMA_HOST"))
	if err != nil {
		os.Exit(4)
	}
	_ = http.Serve(ln, mux)
	os.Exit(5)
}

func TestGuidedChildKeepsSelectionUntilReady(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux release layout fixture")
	}
	testHome(t)
	host := detectCatalogHost()
	recipe, reason := selectGuidedRecipe("ollama", host, nil, true)
	if reason != "" {
		t.Skipf("fixture requires an Ollama platform: %s", reason)
	}
	if _, err := prepareEngineInstallDir("ollama", ""); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(guidedEngineDir("ollama"), recipe.variant, recipe.binary)
	if err := os.MkdirAll(filepath.Dir(bin), 0o700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec "+shellQuote(exe)+" -test.run='^TestGuidedChildFixtureProcess$'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := setEngineNode(&engineNode{Kind: "openai", V1: ownedEngineBase(48999), Direct: true}); err != nil {
		t.Fatal(err)
	}
	previous := currentEngineNode()
	request := engineDeployRequest{Kind: "ollama"}
	machine := RemoteMachine{ID: "local"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	defer stopSelectedGuidedChild()
	for _, mode := range []string{"exit", "stall", "ready"} {
		t.Setenv("LOOM_GUIDED_ENGINE_FIXTURE", mode)
		attempt, cancelAttempt := context.WithCancel(ctx)
		var phases []string
		model, err := deployAndConnect(attempt, request, machine, func(u engineDeployUpdate) {
			phases = append(phases, u.Phase)
			if currentEngineNode() != previous {
				t.Fatal("selection changed before commit")
			}
			if mode == "stall" && u.Phase == "downloading" {
				cancelAttempt()
			}
		})
		cancelAttempt()
		if mode != "ready" {
			if err == nil || currentEngineNode() != previous {
				t.Fatalf("%s replaced the previous selection: %v", mode, err)
			}
			continue
		}
		if err != nil || model == "" || !slices.Contains(phases, "downloading") {
			t.Fatalf("ready: %s, %v (%v)", model, err, phases)
		}
		active := currentEngineNode()
		if active.Child == nil || active.Starter != model || active.Model != model {
			t.Fatalf("active: %+v", active)
		}
		profiles := registryRequest(t, nil, 200)
		if len(profiles) != 2 || !profiles[0].Active || profiles[0].Kind != "ollama" {
			t.Fatalf("profiles: %+v", profiles)
		}
		if _, err := deployAndConnect(ctx, request, machine, func(engineDeployUpdate) {}); err != nil || currentEngineNode().Child != active.Child {
			t.Fatalf("retry restarted the running child: %v", err)
		}
	}
}

func TestNormalizeNodeDeployOptionsKeepsLocalGuideLinks(t *testing.T) {
	target := engineDeployTarget{Host: catalogHost{OS: "linux"}, Options: []engineDeployOption{{Kind: "llama.cpp", Model: quickEngineModel("llama.cpp", "0.5B"), Guide: "javascript:fixture"}}}
	normalizeNodeDeployOptions(&target)
	if len(target.Options) != len(engineCatalogEntries()) || target.Mode != "node" {
		t.Fatalf("normalized options: %+v", target)
	}
	for _, opt := range target.Options {
		if opt.Kind == "llama.cpp" && (opt.Reason != "" || !strings.HasPrefix(opt.Guide, "https://github.com/ggml-org/")) {
			t.Fatal(opt)
		}
		if opt.Kind == "tabbyapi" && (opt.Reason != "node_version" || opt.Port != 0) {
			t.Fatal(opt)
		}
	}
}
