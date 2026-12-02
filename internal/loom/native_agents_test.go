package loom

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lucas-lepajollec/loom/internal/loom/nativeagent"
)

func TestNativeImportSourceIsReadOnlyAndRepeatable(t *testing.T) {
	testHome(t)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("mutated source with %s", r.Method)
		}
		var data any
		switch r.URL.Path {
		case "/api/v1/sessions/example":
			data = codemanSessionInfo{ID: "example", Name: "fixture", Mode: "codex", WorkingDir: "/example"}
		case "/api/v1/sessions/example/last-response":
			if r.URL.Query().Get("context") != "full" {
				t.Error("short import")
			}
			data = map[string]any{"messages": []map[string]string{{"kind": "prompt", "text": "first"}, {"kind": "response", "text": "second"}}}
		default:
			t.Errorf("unexpected source read %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
	}))
	defer source.Close()
	if e := saveCodemanConfig(codemanConfig{URL: source.URL, Username: "fixture"}); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/agents/native/import", strings.NewReader(`{"sessionId":"example"}`))
		handleNativeImport(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	list, e := nativeagent.List(nativeRoot())
	if e != nil || len(list) != 1 || !list[0].Archive {
		t.Fatal(list, e)
	}
	page, e := nativeagent.History(context.Background(), nativeRoot(), list[0].ID, 0)
	if e != nil || len(page.Events) != 2 || page.Live {
		t.Fatal(page, e)
	}
	if e = nativeagent.Resume(context.Background(), nativeRoot(), list[0].ID); e == nil {
		t.Fatal("archive acquired an executor")
	}
}
func TestNativeAgentNodeRoute(t *testing.T) {
	testHome(t)
	const token = "native-fixture-token"
	addr := nodeTerminalPipeServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || strings.Contains(r.URL.String(), token) {
			t.Error("node credential routing")
		}
		if r.URL.Path != nodeAgentsPath {
			t.Errorf("wrong node route: %s", r.URL.Path)
		}
		sendJSON(w, 200, map[string]any{"ok": true, "sessions": []any{}})
	}))
	machine, e := savePairedMachine(RemoteMachine{Name: "fixture", Host: "127.0.0.1"}, &engineNode{URL: addr, WebKey: token, Role: "engine-node", NodeID: "native-fixture", Modules: []string{"engine", "terminal"}, Handshake: 1})
	if e != nil {
		t.Fatal(e)
	}
	r := httptest.NewRequest("GET", fmt.Sprintf("/api/machines/%s/agents/native", machine.ID), nil)
	r.SetPathValue("machine", machine.ID)
	w := httptest.NewRecorder()
	handleRemoteNative(w, r)
	if w.Code != 200 || strings.Contains(w.Body.String(), token) {
		t.Fatal(w.Code, w.Body.String())
	}
	r = httptest.NewRequest("GET", "/api/node/agents/native", nil)
	node := newEngineWorkerMux(token)
	w = httptest.NewRecorder()
	node.ServeHTTP(w, r)
	if w.Code != 401 && w.Code != 403 {
		t.Fatalf("node accepted uncredentialed request: %d", w.Code)
	}
}

func TestCopyLegacyJobKeepsSourceScheduleAndLocalEdits(t *testing.T) {
	testHome(t)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/cron/jobs/old" {
			t.Errorf("unexpected import request %s %s", r.Method, r.URL.Path)
		}
		j := nativeJob{ID: "old", Name: "source", Dir: "/example", Agent: "shell", Prompt: "pwd", PromptMode: "inline_text", Enabled: true, Type: "interval", Minutes: 60, Concurrency: "warn_only"}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "data": j})
	}))
	defer source.Close()
	if err := saveCodemanConfig(codemanConfig{URL: source.URL, Username: "fixture"}); err != nil {
		t.Fatal(err)
	}
	j, err := copyNativeJob(context.Background(), "old")
	if err != nil || j.Enabled || j.Next != 0 || j.ID == "old" {
		t.Fatal(j, err)
	}
	if err := scheduleTx(true, func(d *scheduleData) error { j.Name = "local edit"; d.Jobs[j.ID] = j; return nil }); err != nil {
		t.Fatal(err)
	}
	again, err := copyNativeJob(context.Background(), "old")
	if err != nil || again.ID != j.ID || again.Name != j.Name {
		t.Fatal(again, err)
	}
}

func TestNativeNotificationContainsOnlyMetadataAndSessionRoute(t *testing.T) {
	id := nativeagent.NewID()
	r := nativeagent.Row{Session: nativeagent.Session{ID: id, Name: "private session", Dir: "/private"},
		Summary: nativeagent.Summary{StartedAt: 100, FinishedAt: 5100, NoticeAt: 5010, Notice: "private frame", Pending: 1}}
	seen := nativeChanges(r, nativeagent.Summary{})
	if len(seen) != 3 || seen[0].DurationSeconds != 5 {
		t.Fatal(seen)
	}
	for _, e := range seen {
		raw, _ := json.Marshal(e)
		target, ok := nativeEventSession(e)
		if !ok || target != id || strings.Contains(string(raw), "private") {
			t.Fatal(e)
		}
	}
	if len(nativeChanges(r, r.Summary)) != 0 {
		t.Fatal("duplicate notifications")
	}
}
