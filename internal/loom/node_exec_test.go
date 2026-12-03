package loom

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestExecLocalCommandAndTimeout(t *testing.T) {
	dir := t.TempDir()
	res, err := execLocalCommand(context.Background(), dir, "echo hello-direct", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		t.Fatalf("expected exit 0, got %+v", res)
	}
	if strings.TrimSpace(res.Output) != "hello-direct" {
		t.Fatalf("unexpected output: %q", res.Output)
	}

	// Non-zero exit code is returned cleanly without error.
	resFail, err := execLocalCommand(context.Background(), dir, "echo boom >&2; exit 7", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if resFail.ExitCode == nil || *resFail.ExitCode != 7 || !strings.Contains(resFail.Output, "boom") {
		t.Fatalf("expected exit 7 with stderr output, got %+v", resFail)
	}

	// Timeout returns TimedOut=true.
	resSlow, err := execLocalCommand(context.Background(), dir, "sleep 5", 200*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if !resSlow.TimedOut {
		t.Fatalf("expected TimedOut=true, got %+v", resSlow)
	}
}

func TestHandleNodeExec(t *testing.T) {
	gatewayTestHome(t)
	t.Setenv("LOOM_NODE_TERMINAL", "1")
	dir := t.TempDir()

	body, _ := json.Marshal(nodeExecRequest{
		Dir:            dir,
		Command:        "printf ok-node-exec",
		TimeoutSeconds: 5,
	})
	req := httptest.NewRequest(http.MethodPost, nodeExecPath, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handleNodeExec(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var out nodeExecResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.ExitCode == nil || *out.ExitCode != 0 || out.Output != "ok-node-exec" {
		t.Fatalf("unexpected node exec response: %+v", out)
	}
}

func TestMCPBridgeConcurrentPipelining(t *testing.T) {
	var mu sync.Mutex
	inFlight := 0
	maxInFlight := 0
	ready := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		inFlight++
		if inFlight > maxInFlight {
			maxInFlight = inFlight
		}
		if inFlight == 2 {
			close(ready)
		}
		mu.Unlock()
		select {
		case <-ready:
		case <-time.After(1 * time.Second):
		}
		mu.Lock()
		inFlight--
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": map[string]any{"ok": true}})
	}))
	defer srv.Close()

	input := strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"ping\"}\n")
	var out bytes.Buffer
	if err := mcpBridgeWithSession(input, &out, srv.URL, "", "", srv.Client()); err != nil {
		t.Fatal(err)
	}
	if maxInFlight < 2 {
		t.Fatalf("expected concurrent bridge calls (maxInFlight >= 2), got %d", maxInFlight)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSON-RPC responses, got %d: %q", len(lines), out.String())
	}
}
