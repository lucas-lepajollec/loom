package loom

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/policy"
)

func TestQuickEngineHardwareAndRecommendation(t *testing.T) {
	testHome(t)
	fixture := "\nLOOM-OUTPUT-BEGIN\nLinux\nx86_64\n32768\nLOOM-ENGINE-TOOLS\npython3\nuv\n" +
		"LOOM-METRICS:nvidia\nFixture GPU, 0, 24576, 0, 25\n" +
		"LOOM-METRICS:amd-static\n\nLOOM-METRICS:amd-metric\n\nLOOM-METRICS:rocm\n"
	target, err := parseSSHQuickTarget(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if target.Host.OS != "linux" || target.Host.Arch != "amd64" || target.Host.VRAMMiB != 24576 || target.Host.RAMMiB != 32768 {
		t.Fatalf("hardware = %+v", target.Host)
	}
	for kind, model := range map[string]string{"llama.cpp": quickEngineModel("llama.cpp", "3B"), "vllm": "Qwen/Qwen2.5-7B-Instruct", "sglang": "Qwen/Qwen2.5-7B-Instruct"} {
		option, err := deployOption(target, kind, "")
		if err != nil || option.Model != model {
			t.Fatalf("%s = %+v, %v", kind, option, err)
		}
	}
	if _, err := deployOption(target, "mlx", ""); err == nil {
		t.Fatal("MLX allowed on Linux")
	}
	apple := catalogHost{OS: "darwin", Arch: "arm64", RAMMiB: 32768}
	if option, err := deployOption(quickTarget(apple, "local", true, false, false), "mlx", ""); err != nil || option.Model != "mlx-community/Qwen2.5-7B-Instruct-4bit" {
		t.Fatalf("Apple Silicon target = %+v, %v", option, err)
	}
	if _, err := deployOption(quickTarget(apple, "ssh", true, false, false), "mlx", ""); err == nil {
		t.Fatal("automatic node bootstrap allowed on SSH macOS")
	}
}

func TestEngineDeploymentUsesPairedNodeAndSavesSelection(t *testing.T) {
	testHome(t)
	const token = "fixture-management-key"
	const model = "qwen2.5-0.5b-instruct-q4_k_m.gguf"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.URL.Path != nodeDeployPath || r.Method != http.MethodPost || r.Header.Get("Origin") != "" {
			t.Errorf("unexpected node request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var req engineDeployRequest
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Kind != "llama.cpp" || req.Model != model || req.Machine != "" {
			t.Errorf("worker request = %+v", req)
		}
		_, _ = io.WriteString(w, "{\"phase\":\"downloading\",\"percent\":50}\n{\"phase\":\"ready\",\"model\":\""+model+"\"}\n")
	}))
	defer server.Close()
	n := &engineNode{URL: server.URL, V1: server.URL, WebKey: token, APIKey: "fixture-inference-key",
		Role: "engine-node", NodeID: "fixture-node", Modules: []string{"engine"}, Handshake: nodeHandshake}
	m, err := savePairedMachineMode(RemoteMachine{Host: "127.0.0.1", Name: "Fixture"}, n, false)
	if err != nil {
		t.Fatal(err)
	}
	var updates []string
	report := func(update engineDeployUpdate) { updates = append(updates, update.Phase) }
	req := engineDeployRequest{Machine: m.ID, Kind: "llama.cpp", Model: model}
	for range 2 {
		if got, err := deployAndConnect(context.Background(), req, m, report); err != nil || got != model {
			t.Fatalf("deployment = %q, %v", got, err)
		}
	}
	got := registryRequest(t, nil, 200)
	if len(got) != 1 || !got[0].Active || got[0].Machine != m.ID || got[0].Model != model {
		t.Fatalf("managed profiles = %+v", got)
	}
	if strings.Join(updates, ",") != "downloading,connecting,downloading,connecting" {
		t.Fatal(updates)
	}

	savePolicyRules(t, policy.Rule{ID: "no-install", Scope: "machine", ScopeID: m.ID, Subject: "node.install", Decision: policy.Deny})
	if _, err := deployAndConnect(context.Background(), req, m, report); err == nil || err.Error() != "policy" {
		t.Fatalf("policy allowed deployment: %v", err)
	}
}

func TestEngineDeploymentCancelsItsOwnJob(t *testing.T) {
	testHome(t)
	started, stopped := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "{\"phase\":\"installing\"}\n")
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	defer server.Close()
	n := &engineNode{URL: server.URL, V1: server.URL, WebKey: "fixture-key", Role: "engine-node", NodeID: "fixture-node",
		Modules: []string{"engine"}, Handshake: nodeHandshake}
	m, err := savePairedMachineMode(RemoteMachine{Host: "127.0.0.1", Name: "Fixture"}, n, false)
	if err != nil {
		t.Fatal(err)
	}
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/engines/deploy", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		handleEngineDeploy(w, r)
		return w
	}
	w := post(`{"action":"start","machine":"` + m.ID + `","kind":"llama.cpp"}`)
	var startedJob struct{ Job engineDeployJob }
	if w.Code != http.StatusAccepted || json.Unmarshal(w.Body.Bytes(), &startedJob) != nil || startedJob.Job.ID == "" {
		t.Fatal(w.Code, w.Body.String())
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("node job did not start")
	}
	if w := post(`{"action":"cancel","job_id":"some-other-job"}`); w.Code != http.StatusConflict {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := post(`{"action":"cancel","job_id":"` + startedJob.Job.ID + `"}`); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body.String())
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("node request was not cancelled")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		w := httptest.NewRecorder()
		handleEngineDeploy(w, httptest.NewRequest(http.MethodGet, "/api/engines/deploy", nil))
		if strings.Contains(w.Body.String(), `"phase":"cancelled"`) {
			if currentEngineNode() != nil {
				t.Fatal("cancelled job activated a node")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("main job did not finish")
}

func TestEngineDeploymentMigratesSSHOnce(t *testing.T) {
	m, node := migrationFixture(t)
	code := pairTestCode(t, false, time.Now())
	oldMetrics := runMachineMetricsSSH
	t.Cleanup(func() { runMachineMetricsSSH = oldMetrics })
	runMachineMetricsSSH = func(_ context.Context, target RemoteMachine, _ string) ([]byte, error) {
		if target.ID != m.ID || target.User == "" {
			t.Fatal("hardware probe did not use the SSH machine")
		}
		return []byte("\nLOOM-OUTPUT-BEGIN\nLinux\nx86_64\n2048\nLOOM-ENGINE-TOOLS\n"), nil
	}
	installs := 0
	runNodeMigrationSSH = func(_ context.Context, target RemoteMachine, _ string) (string, error) {
		if target.ID != m.ID || target.User == "" {
			t.Fatal("migration did not use the SSH machine")
		}
		installs++
		return "LOOM-NODE-PAIR " + `{"address":"http://192.168.1.20:2511","code":"` + code + `"}`, nil
	}
	const model = "qwen2.5-0.5b-instruct-q4_k_m.gguf"
	pairTestTransport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != nodeDeployPath {
			node.ServeHTTP(w, r)
			return
		}
		if !checkBearer(r, hashWebKey(savedMachineNode(loadRemoteMachines()[0]).WebKey)) {
			t.Fatal("deployment did not authenticate with the pairing credential")
		}
		_, _ = io.WriteString(w, `{"phase":"ready","model":"`+model+`"}`)
	}))
	req := engineDeployRequest{Machine: m.ID, Kind: "llama.cpp"}
	for range 2 {
		if got, err := deployAndConnect(context.Background(), req, m, func(engineDeployUpdate) {}); err != nil || got != model {
			t.Fatalf("deployment = %q, %v", got, err)
		}
	}
	if installs != 1 || loadRemoteMachines()[0].User != "" || currentEngineNode().Model != model {
		t.Fatal("deployment did not reuse the migrated machine and select its ready model")
	}
}
