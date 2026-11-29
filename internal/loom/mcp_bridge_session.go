package loom

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// MCP clients start stdio servers with a filtered environment (the official
// SDKs keep only HOME, PATH, USER and a few others), so a bridge launched by
// an agent CLI inside a Codeman session does not see CODEMAN_SESSION_ID even
// though its parent does. Without it, Loom cannot tell which conversation an
// approval or a preview belongs to. On Linux the bridge reads it from its
// nearest ancestor process instead.

var bridgeSessionKeys = []string{"LOOM_SESSION_ID", "CODEMAN_SESSION_ID"}

func bridgeSessionID() string {
	for _, k := range bridgeSessionKeys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	if runtime.GOOS != "linux" {
		return ""
	}
	return ancestorSessionID("/proc", os.Getppid(), 8)
}

// ancestorSessionID walks up at most depth parents and returns the first
// session variable found in their environment. Processes of other users are
// unreadable and simply skipped.
func ancestorSessionID(proc string, pid, depth int) string {
	for i := 0; i < depth && pid > 1; i++ {
		if env, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "environ")); err == nil {
			for _, k := range bridgeSessionKeys {
				if v := environValue(env, k); v != "" {
					return v
				}
			}
		}
		pid = parentPID(proc, pid)
	}
	return ""
}

func environValue(env []byte, key string) string {
	prefix := []byte(key + "=")
	for _, kv := range bytes.Split(env, []byte{0}) {
		if v, ok := bytes.CutPrefix(kv, prefix); ok {
			if s := strings.TrimSpace(string(v)); s != "" && len(s) <= 160 && previewIdentifier.MatchString(s) {
				return s
			}
		}
	}
	return ""
}

// parentPID reads the PPid line of /proc/<pid>/status.
func parentPID(proc string, pid int) int {
	b, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "status"))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "PPid:"); ok {
			n, _ := strconv.Atoi(strings.TrimSpace(v))
			return n
		}
	}
	return 0
}
