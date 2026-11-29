package loom

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBridgeFindsTheSessionInItsAncestors(t *testing.T) {
	proc := t.TempDir()
	write := func(pid, ppid, env string) {
		dir := filepath.Join(proc, pid)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "status"), []byte("Name:\tx\nPPid:\t"+ppid+"\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "environ"), []byte(env), 0o644)
	}
	// bridge (100) <- sh (90) <- claude (80, has the session) <- tmux (70)
	write("90", "80", "PATH=/bin\x00HOME=/h\x00")
	write("80", "70", "PATH=/bin\x00CODEMAN_SESSION_ID=92bfa934-34b7-46e7\x00")
	write("70", "1", "CODEMAN_SESSION_ID=outer\x00")
	if got := ancestorSessionID(proc, 90, 8); got != "92bfa934-34b7-46e7" {
		t.Fatalf("nearest ancestor: %q", got)
	}
	if got := ancestorSessionID(proc, 90, 1); got != "" {
		t.Fatalf("depth limit: %q", got)
	}
	write("60", "1", "CODEMAN_SESSION_ID=bad value;rm\x00")
	if got := ancestorSessionID(proc, 60, 8); got != "" {
		t.Fatalf("invalid id accepted: %q", got)
	}
}
