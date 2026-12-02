package agentengine

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// detachedLauncher returns how to start the tmux server so that it survives a
// restart of the Loom service. Under systemd a service's processes share its
// cgroup and are all stopped with it, so the server is started in its own
// transient user scope when a user manager is reachable. Elsewhere tmux's own
// daemonisation is enough.
func detachedLauncher(env []string) func([]string) []string {
	if runtime.GOOS != "linux" || os.Getenv("LOOM_AGENTS_NO_SCOPE") == "1" {
		return func(a []string) []string { return a }
	}
	run, err := exec.LookPath("systemd-run")
	if err != nil {
		return func(a []string) []string { return a }
	}
	runtimeDir := envValue(env, "XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		return func(a []string) []string { return a }
	}
	if _, err := os.Stat(filepath.Join(runtimeDir, "systemd", "private")); err != nil {
		if _, err := os.Stat(filepath.Join(runtimeDir, "bus")); err != nil {
			return func(a []string) []string { return a }
		}
	}
	return func(a []string) []string {
		unit := "loom-agents-tmux-" + strconv.Itoa(os.Getpid()) + "-" + strconv.FormatInt(pasteSeq.Add(1), 10)
		return append([]string{run, "--user", "--scope", "--quiet", "--collect", "--unit", unit}, a...)
	}
}

func envValue(env []string, key string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(env[i], "="); ok && k == key {
			return v
		}
	}
	return ""
}

// sessionEnv builds the environment tmux and its panes inherit: the current
// environment, with the user runtime directory filled in when the process was
// started by a system service (no login session variables).
func sessionEnv() []string {
	env := os.Environ()
	clean := env[:0:0]
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "TMUX", "TMUX_PANE", "LOOM_SESSION_ID", "CODEMAN_SESSION_ID", "CODEMAN_MUX", "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT":
			continue
		}
		clean = append(clean, kv)
	}
	if envValue(clean, "XDG_RUNTIME_DIR") == "" && runtime.GOOS == "linux" {
		dir := "/run/user/" + strconv.Itoa(os.Getuid())
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			clean = append(clean, "XDG_RUNTIME_DIR="+dir)
			if _, err := os.Stat(filepath.Join(dir, "bus")); err == nil && envValue(clean, "DBUS_SESSION_BUS_ADDRESS") == "" {
				clean = append(clean, "DBUS_SESSION_BUS_ADDRESS=unix:path="+filepath.Join(dir, "bus"))
			}
		}
	}
	if envValue(clean, "TERM") == "" || envValue(clean, "TERM") == "dumb" {
		clean = append(clean, "TERM=xterm-256color")
	}
	if envValue(clean, "COLORTERM") == "" {
		clean = append(clean, "COLORTERM=truecolor")
	}
	if envValue(clean, "LANG") == "" {
		clean = append(clean, "LANG=C.UTF-8")
	}
	return clean
}
