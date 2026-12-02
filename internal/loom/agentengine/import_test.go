package agentengine

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestImportCodeman(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil || testing.Short() {
		t.Skip("needs tmux")
	}
	t.Setenv("LOOM_AGENTS_NO_SCOPE", "1")
	e := newTestEngine(t)
	socket := "codeman-test-" + randomHex(4)
	fake := newTmux(e.tmuxBin, socket, sessionEnv())
	t.Cleanup(func() { _, _ = fake.run(nil, "kill-server") })
	work := t.TempDir()
	liveID, deadID := "11111111-aaaa-4bbb-8ccc-000000000001", "22222222-aaaa-4bbb-8ccc-000000000002"
	if err := fake.createSession("codeman-11111111", work, 80, 24, 1000, nil, "exec sleep 600"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	state := map[string]any{
		"sessions": map[string]any{
			liveID: map[string]any{"id": liveID, "mode": "claude", "name": "live", "workingDir": work, "createdAt": time.Now().Add(-time.Hour).UnixMilli(), "claudeSessionChain": []string{"conv-a", "conv-b"}, "displayModel": map[string]any{"model": "Opus"}},
			deadID: map[string]any{"id": deadID, "mode": "antigravity", "name": "dead", "workingDir": work},
		},
		"sessionOrder": []string{liveID, deadID},
		"cronJobs":     []map[string]any{{"id": "job-1", "name": "nightly", "agentType": "shell", "workingDir": work, "promptMode": "inline_text", "promptText": "echo", "inputMode": "paste", "scheduleType": "daily", "dailyTime": "03:00", "enabled": true, "concurrencyPolicy": "warn_only"}},
	}
	b, _ := json.Marshal(state)
	os.WriteFile(filepath.Join(dir, "state.json"), b, 0o600)
	os.WriteFile(filepath.Join(dir, "mux-sessions.json"), []byte(`[{"sessionId":"`+liveID+`","muxName":"codeman-11111111"}]`), 0o600)
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"claudeMode":"auto","codexDangerouslyBypassApprovals":true,"runMode":"codex"}`), 0o600)

	rep, err := e.importCodeman(dir, socket)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Sessions != 2 || rep.Live != 1 || rep.Cron != 1 || len(rep.Settings) != 3 {
		t.Fatalf("report = %+v", rep)
	}
	live, _ := e.Session(liveID)
	if live.PID == nil || live.ClaudeSessionID != "conv-b" || live.Adopted != "codeman" || live.DisplayModel == nil {
		t.Fatalf("live = %+v", live)
	}
	if dead, _ := e.Session(deadID); dead.PID != nil || dead.Status != "stopped" {
		t.Fatalf("dead = %+v", dead)
	}
	if s := e.Settings(); s.ClaudeMode != "auto" || !s.CodexBypass || s.RunMode != "codex" {
		t.Fatalf("settings = %+v", s)
	}
	if j, ok := e.cron.get("job-1"); !ok || j.NextRunAt == nil || j.Source != "codeman" {
		t.Fatalf("job = %+v", j)
	}
	// Input reaches the adopted pane.
	rs := e.get(liveID)
	if ok, err := rs.input("hello\r", true); err != nil || !ok {
		t.Fatalf("input to adopted pane: %v %v", ok, err)
	}
	// A second import adds nothing.
	if rep, _ := e.importCodeman(dir, socket); rep.Sessions != 0 || rep.Cron != 0 {
		t.Fatalf("re-import = %+v", rep)
	}
	if len(e.List()) != 2 {
		t.Fatalf("sessions = %d", len(e.List()))
	}
}
