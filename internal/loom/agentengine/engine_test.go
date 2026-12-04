package agentengine

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAntigravityDatabase(t *testing.T) {
	for _, name := range []string{"agy.sqlite", "agy-wal.sqlite"} {
		path := filepath.Join("testdata", name)
		blocks, unknown, err := decodeAntigravity(path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := kinds(blocks); got != "prompt,thinking,tool,response,response,prompt" {
			t.Fatalf("%s kinds = %s", name, got)
		}
		if blocks[1].Text == "" {
			t.Fatalf("%s thinking is empty", name)
		}
		blocks = append(blocks[:1], blocks[2:]...)
		if blocks[0].Text != "Create a file" || blocks[1].Tool.Status != "done" || blocks[1].Tool.Summary != "/w/hi.txt" {
			t.Fatalf("%s blocks = %+v %+v", name, blocks[0], blocks[1].Tool)
		}
		if blocks[2].Text != "DONE" || blocks[3].Phase != "error" || !strings.Contains(blocks[3].Text, "quota") {
			t.Fatalf("%s answers = %+v %+v", name, blocks[2], blocks[3])
		}
		if len(blocks[4].Text) != 9000 {
			t.Fatalf("%s overflow payload = %d bytes", name, len(blocks[4].Text))
		}
		if unknown[99] != 1 || unknown[23] != 0 {
			t.Fatalf("%s unknown = %v", name, unknown)
		}
		if ws := agyWorkspace(path); ws != "/w/project" {
			t.Fatalf("%s workspace = %q", name, ws)
		}
	}
}

func TestParseDialogOptions(t *testing.T) {
	frame := strings.Join([]string{
		" Do you want to proceed?",
		" ❯ 1. Yes",
		"   2. Yes, and don't ask again for this command",
		"   3. No, and tell Claude what to do differently (esc)",
	}, "\n")
	opts := parseDialogOptions(frame)
	if len(opts) != 3 || opts[0].Label != "Yes" || opts[2].N != 3 {
		t.Fatalf("options = %+v", opts)
	}
	if dialogTitle(frame) != "Do you want to proceed?" {
		t.Fatalf("title = %q", dialogTitle(frame))
	}
	if parseDialogOptions("1. only one\nnothing else") != nil {
		t.Fatal("a single option is not a dialog")
	}
	codex := "  › 1. Trust and continue\n    2. Back to Agent Command Center\n\n  enter continue · esc back"
	if !profileFor("codex").Trust.MatchString("Trust this folder? Codex can read") || len(parseDialogOptions(codex)) != 2 {
		t.Fatal("codex trust dialog")
	}
	if !strings.Contains(selectedLine(codex), "Trust") {
		t.Fatalf("selected = %q", selectedLine(codex))
	}
}

func TestWorkingLines(t *testing.T) {
	cases := []struct {
		mode, screen string
		working      bool
	}{
		{"claude", "✻ Brewing… (12s · ↓ 300 tokens · esc to interrupt)", true},
		{"claude", "❯ \n  ⏵⏵ bypass permissions on", false},
		{"codex", "• Working (3s • esc to interrupt)", true},
		{"codex", "› Ask Codex to do anything", false},
		{"antigravity", "⠋  Thinking...", true},
		{"antigravity", ">   Auto mode", false},
		{"antigravity", "⣽  4/9 steps · Reading the schema 18s\n>\nesc to cancel        auto · Gemini · high", true},
		{"antigravity", ">\n? for shortcuts        auto · Gemini · high", false},
	}
	for _, c := range cases {
		if got := profileFor(c.mode).WorkingLine.MatchString(c.screen); got != c.working {
			t.Errorf("%s %q working=%v", c.mode, c.screen, got)
		}
	}
}

func TestArgv(t *testing.T) {
	p := profileFor("claude")
	got := strings.Join(p.Argv("claude", LaunchOptions{SessionID: "id", Model: "opus", Effort: "high", Settings: "{}"}), " ")
	if got != "claude --dangerously-skip-permissions --session-id id --model opus --effort high --settings {}" {
		t.Fatalf("claude = %s", got)
	}
	got = strings.Join(p.Argv("claude", LaunchOptions{SessionID: "id", ResumeID: "conv", ClaudeMode: "auto"}), " ")
	if got != "claude --permission-mode auto --resume conv" {
		t.Fatalf("claude resume = %s", got)
	}
	noDaemonCache.Store("codex", true)
	got = strings.Join(profileFor("codex").Argv("codex", LaunchOptions{Effort: "low", ResumeID: "th"}), " ")
	if got != "codex --no-daemon --config check_for_update_on_startup=false --config model_reasoning_effort=low resume th" {
		t.Fatalf("codex = %s", got)
	}
	got = strings.Join(profileFor("antigravity").Argv("agy", LaunchOptions{BypassApproval: true, ResumeID: "c1"}), " ")
	if got != "agy --dangerously-skip-permissions --conversation c1" {
		t.Fatalf("agy = %s", got)
	}
}

func TestCronSchedules(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	daily := &CronJob{ScheduleType: "daily", DailyTime: "09:30"}
	if got := time.UnixMilli(*nextRun(daily, now)); got.Day() != 3 || got.Hour() != 9 || got.Minute() != 30 {
		t.Fatalf("daily = %v", got)
	}
	weekly := &CronJob{ScheduleType: "weekly", WeeklyTime: "08:00", WeeklyDays: []int{5}}
	if got := time.UnixMilli(*nextRun(weekly, now)); got.Weekday() != time.Friday || got.Hour() != 8 {
		t.Fatalf("weekly = %v", got)
	}
	n := 30
	last := now.Add(-10 * time.Minute).UnixMilli()
	interval := &CronJob{ScheduleType: "interval", IntervalMinutes: &n, LastRunAt: &last}
	if got := time.UnixMilli(*nextRun(interval, now)); !got.Equal(now.Add(20 * time.Minute)) {
		t.Fatalf("interval = %v", got)
	}
	at := now.UnixMilli()
	once := &CronJob{ScheduleType: "once", RunAt: &at, CompletedOnce: true}
	if nextRun(once, now) != nil {
		t.Fatal("a completed once job does not run again")
	}
	bad := &CronJob{Name: "x", AgentType: "shell", WorkingDir: t.TempDir(), PromptText: "echo", ScheduleType: "daily", DailyTime: "25:00"}
	if validateJob(bad) == nil {
		t.Fatal("invalid time accepted")
	}
}

func newTestEngine(t *testing.T) *Engine {
	t.Helper()
	e, err := New(Config{Home: t.TempDir(), Socket: "loom-test-" + randomHex(4), Exe: "/bin/true", HookURL: "unix:///nonexistent"})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOM_AGENTS_NO_SCOPE", "1")
	if err := e.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, s := range e.List() {
			_ = e.Delete(s.ID, true)
		}
		e.Close()
		if e.tmuxBin != "" {
			_, _ = e.tmuxFor("").run(nil, "kill-server")
		}
	})
	return e
}

func call(t *testing.T, h http.Handler, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestHTTPContract(t *testing.T) {
	e := newTestEngine(t)
	h := e.Handler()
	if code, out := call(t, h, "GET", "/api/v1/me", ""); code != 200 || out["success"] != true {
		t.Fatalf("me = %d %v", code, out)
	}
	if code, out := call(t, h, "GET", "/api/v1/sessions/nope", ""); code != 404 || out["errorCode"] != "NOT_FOUND" || out["success"] != false {
		t.Fatalf("missing session = %d %v", code, out)
	}
	if code, out := call(t, h, "POST", "/api/v1/sessions", `{"mode":"nope","workingDir":"/tmp"}`); code != 400 || out["errorCode"] != "INVALID_INPUT" {
		t.Fatalf("bad mode = %d %v", code, out)
	}
	if code, _ := call(t, h, "POST", "/api/v1/sessions", `{"mode":"shell","workingDir":"relative"}`); code != 400 {
		t.Fatalf("relative dir = %d", code)
	}
	code, out := call(t, h, "POST", "/api/v1/sessions", `{"mode":"shell","workingDir":"`+t.TempDir()+`","name":"x"}`)
	if code != 200 {
		t.Fatalf("create = %d %v", code, out)
	}
	id := out["data"].(map[string]any)["session"].(map[string]any)["id"].(string)
	if code, out := call(t, h, "GET", "/api/v1/sessions/"+id+"/wait?until=nonsense", ""); code != 400 {
		t.Fatalf("bad until = %d %v", code, out)
	}
	if code, out := call(t, h, "GET", "/api/v1/sessions/"+id+"/wait?until=stop", ""); code != 400 {
		t.Fatalf("stop on shell = %d %v", code, out)
	}
	code, out = call(t, h, "GET", "/api/v1/sessions/"+id+"/wait?timeout=1000", "")
	w := out["data"].(map[string]any)["wait"].(map[string]any)
	if code != 200 || w["signal"] != "exit" || w["immediate"] != true {
		t.Fatalf("not started = %d %v", code, w)
	}
	if code, out := call(t, h, "PUT", "/api/v1/settings", `{"claudeMode":"auto","x":{"a":1}}`); code != 200 || out["data"].(map[string]any)["claudeMode"] != "auto" {
		t.Fatalf("settings = %d %v", code, out)
	}
	if e.Settings().ClaudeMode != "auto" {
		t.Fatal("setting not applied")
	}
	code, out = call(t, h, "POST", "/api/v1/cron/jobs", `{"name":"j","agentType":"shell","workingDir":"`+t.TempDir()+`","promptMode":"inline_text","promptText":"echo hi","inputMode":"paste","scheduleType":"daily","dailyTime":"03:00","enabled":true,"concurrencyPolicy":"warn_only"}`)
	if code != 200 || out["data"].(map[string]any)["job"].(map[string]any)["nextRunAt"] == nil {
		t.Fatalf("cron = %d %v", code, out)
	}
	if code, out := call(t, h, "GET", "/api/v1/sessions/"+id+"/commands", ""); code != 200 || out["data"] == nil {
		t.Fatalf("commands = %d %v", code, out)
	}
	if code, _ := call(t, h, "DELETE", "/api/v1/sessions/"+id+"?killMux=true", ""); code != 200 {
		t.Fatalf("delete = %d", code)
	}
	if len(e.List()) != 0 {
		t.Fatal("session not deleted")
	}
}

// TestShellSessionInTmux runs a real shell in tmux: start, prompt, output
// wait, capture, restart of the engine, and close.
func TestShellSessionInTmux(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	if testing.Short() {
		t.Skip("short")
	}
	t.Setenv("SHELL", "/bin/sh")
	e := newTestEngine(t)
	h := e.Handler()
	dir := t.TempDir()
	s, err := e.Create(CreateOptions{WorkingDir: dir, Mode: "shell", Name: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.StartSession(s.ID, true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	code, out := call(t, h, "POST", "/api/v1/sessions/"+s.ID+"/input", `{"input":"echo LOOM_$((40+2)) > out.txt; echo LOOM_$((40+2))\r","useMux":true,"clientId":"c","seq":1}`)
	if code != 200 {
		t.Fatalf("input = %d %v", code, out)
	}
	code, out = call(t, h, "GET", "/api/v1/sessions/"+s.ID+"/wait-output?match=LOOM_42&from=buffer&timeout=8000", "")
	if w := out["data"].(map[string]any)["wait"].(map[string]any); code != 200 || w["matched"] != true {
		t.Fatalf("wait-output = %d %v", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "out.txt")); strings.TrimSpace(string(b)) != "LOOM_42" {
		t.Fatalf("command did not run in the session folder: %q", b)
	}
	// A duplicate (clientId, seq) is not typed again.
	_, out = call(t, h, "POST", "/api/v1/sessions/"+s.ID+"/input", `{"input":"echo AGAIN\r","clientId":"c","seq":1,"wait":"exit","waitTimeout":1000}`)
	if d := out["data"].(map[string]any); d["duplicate"] != true {
		t.Fatalf("duplicate = %v", d)
	}
	code, out = call(t, h, "GET", "/api/v1/sessions/"+s.ID+"/terminal?full=1&lines=100", "")
	buf := out["data"].(map[string]any)["terminalBuffer"].(string)
	if code != 200 || !strings.Contains(buf, "LOOM_42") || strings.Contains(buf, "AGAIN") {
		t.Fatalf("capture = %d %q", code, buf)
	}
	// The engine restarts: the pane is still there and is re-attached.
	e.Close()
	e2, err := New(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := e2.Open(); err != nil {
		t.Fatal(err)
	}
	defer e2.Close()
	s2, ok := e2.Session(s.ID)
	if !ok || s2.PID == nil {
		t.Fatalf("session after restart = %+v", s2)
	}
	if err := e2.Delete(s.ID, true); err != nil {
		t.Fatal(err)
	}
	if e2.tmuxFor("").hasSession(s.MuxName) {
		t.Fatal("pane still running after close")
	}
}

func TestStatuslinePlanUsage(t *testing.T) {
	e := newTestEngine(t)
	s, err := e.Create(CreateOptions{WorkingDir: t.TempDir(), Mode: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"session_id":"conv","model":{"display_name":"Opus 5.5"},"version":"2.1.334","cost":{"total_cost_usd":0.5},
	"context_window":{"context_window_size":200000,"current_usage":{"input_tokens":1000,"cache_read_input_tokens":49000}},
	"rate_limits":{"five_hour":{"used_percentage":27,"resets_at":1796250000},"seven_day":{"used_percentage":4,"resets_at":1796800000}}}`
	text, err := e.HandleHook(HookEvent{Event: "statusline", SessionID: s.ID, Payload: []byte(payload)})
	if err != nil || text != "Opus 5.5 · 25%" {
		t.Fatalf("status line = %q %v", text, err)
	}
	got, _ := e.Session(s.ID)
	if got.ClaudeSessionID != "conv" || got.TotalCost != 0.5 || got.DisplayModel.Model != "Opus 5.5" {
		t.Fatalf("session = %+v", got)
	}
	p := e.planUsage()
	if p["fiveHour"].(map[string]any)["usedPercentage"] != 27.0 || p["sevenDay"].(map[string]any)["resetAt"] != int64(1796800000000) {
		t.Fatalf("plan = %v", p)
	}
}

func pbField(num int, v []byte) []byte {
	out := []byte{byte(num<<3 | 2)}
	if num >= 16 {
		out = []byte{byte(num<<3|2) | 0x80, byte(num >> 4)}
	}
	return append(append(out, byte(len(v))), v...)
}

// Antigravity's subagents: the call step names the child conversation, the
// child's message back closes it.
func TestAntigravitySubagentSteps(t *testing.T) {
	id := "84c159d9-6ccf-4e43-9d4d-6af3df92f7a3"
	created := pbField(140, pbField(2, pbField(1, []byte("Created the following subagent:\n{\n  \"conversationId\": \""+id+"\"\n}"))))
	fs, ok := pbParse(created)
	if !ok || agySubagentID(fs) != id {
		t.Fatalf("child id %q", agySubagentID(fs))
	}
	msg := pbField(114, append(pbField(3, []byte("agent_message")), pbField(4, pbField(3, []byte(id)))...))
	fs, ok = pbParse(msg)
	if !ok || agyMessageSender(fs) != id {
		t.Fatalf("sender %q", agyMessageSender(fs))
	}
	other := pbField(114, pbField(3, []byte("user_message")))
	if fs, _ := pbParse(other); agyMessageSender(fs) != "" {
		t.Fatal("only agent messages close a subagent")
	}
}
