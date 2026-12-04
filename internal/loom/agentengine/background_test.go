package agentengine

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func backgroundFixture(t *testing.T, mode string) (*Engine, []string, func(string)) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", mode+"-background.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	e := &Engine{sessions: map[string]*runtimeSession{}}
	e.sessions["fixture"] = newRuntimeSession(e, &Session{ID: "fixture", Status: "idle", Mode: mode, TranscriptPath: path})
	appendText := func(text string) {
		t.Helper()
		file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = file.WriteString(text)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			t.Fatalf("append transcript: write %v, close %v", err, closeErr)
		}
	}
	return e, strings.SplitAfter(string(data), "\n"), appendText
}

func assertBackgroundTasks(t *testing.T, e *Engine, want []BackgroundTask) {
	t.Helper()
	got, err := e.BackgroundTasks("fixture")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("background tasks = %+v, %v; want %+v", got, err, want)
	}
}

func TestClaudeBackgroundTasks(t *testing.T) {
	e, lines, appendText := backgroundFixture(t, "claude")
	appendText(strings.Join(lines[:13], ""))
	active := e.ActiveTools("fixture")
	if len(active) != 1 || active[0]["id"] != "toolu_stop" {
		t.Fatalf("active tools = %+v; want pending stop call", active)
	}
	want := []BackgroundTask{
		{ID: "bdemo1234", Kind: "shell", Command: "npm run dev", StartedAt: parseTime("2026-01-02T10:00:01Z")},
		{ID: "bbuild123", Kind: "shell", Command: "make build", StartedAt: parseTime("2026-01-02T10:00:03Z")},
		{ID: "ademo1234", Kind: "agent", Description: "Review the sample", StartedAt: parseTime("2026-01-02T10:00:05Z")},
		{ID: "mdemo1234", Kind: "other", Command: "tail -f example.log", Description: "Watch the log", StartedAt: parseTime("2026-01-02T10:00:07Z")},
	}
	assertBackgroundTasks(t, e, want)

	stopResult := lines[13]
	appendText(strings.TrimSuffix(stopResult, "\n"))
	assertBackgroundTasks(t, e, want)
	appendText("\n")
	assertBackgroundTasks(t, e, want[1:])
	if active := e.ActiveTools("fixture"); len(active) != 0 {
		t.Fatalf("active tools after stop = %+v; want none", active)
	}
	appendText(strings.Join(lines[14:16], ""))
	assertBackgroundTasks(t, e, want[3:])
	appendText(lines[16])
	assertBackgroundTasks(t, e, []BackgroundTask{})
}

func TestCodexBackgroundTasks(t *testing.T) {
	e, lines, appendText := backgroundFixture(t, "codex")
	appendText(strings.Join(lines[:8], ""))
	want := []BackgroundTask{
		{ID: "12345", Kind: "shell", Command: "npm run dev", Description: "Codex exec", StartedAt: parseTime("2026-01-02T10:00:00Z")},
		{ID: "67890", Kind: "shell", Description: "Codex exec", StartedAt: parseTime("2026-01-02T10:00:05Z")},
	}
	assertBackgroundTasks(t, e, want)
	appendText(lines[8])
	assertBackgroundTasks(t, e, want[1:])
	appendText(lines[9])
	assertBackgroundTasks(t, e, []BackgroundTask{})
}

func TestBackgroundTasksHTTP(t *testing.T) {
	e, lines, appendText := backgroundFixture(t, "claude")
	appendText(strings.Join(lines[:3], ""))
	h := e.Handler()
	path := "/api/v1/sessions/fixture/background"
	code, out := call(t, h, "GET", path, "")
	want := map[string]any{"success": true, "data": map[string]any{"tasks": []any{
		map[string]any{"id": "bdemo1234", "kind": "shell", "command": "npm run dev", "startedAt": float64(parseTime("2026-01-02T10:00:01Z"))},
	}}}
	if code != 200 || !reflect.DeepEqual(out, want) {
		t.Fatalf("GET background = %d, %+v; want 200, %+v", code, out, want)
	}
	e.sessions["fixture"].s.Status = "stopped"
	code, out = call(t, h, "GET", path, "")
	want["data"] = map[string]any{"tasks": []any{}}
	if code != 200 || !reflect.DeepEqual(out, want) {
		t.Fatalf("stopped session = %d, %+v; want 200, %+v", code, out, want)
	}
	code, out = call(t, h, "GET", "/api/v1/sessions/missing/background", "")
	if code != 404 || out["errorCode"] != "NOT_FOUND" {
		t.Fatalf("missing session = %d, %+v; want 404 NOT_FOUND", code, out)
	}
}
