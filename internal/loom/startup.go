package loom

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

type startupService struct {
	ID        string `json:"id"`
	Unit      string `json:"unit"`
	User      bool   `json:"user"`
	Installed bool   `json:"installed"`
	Enabled   bool   `json:"enabled"`
	Active    bool   `json:"active"`
}

var startupUnitName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]{0,120}$`)
var startupMu sync.Mutex
var startupCommand = func(ctx context.Context, user, write bool, args ...string) ([]byte, error) {
	command := "systemctl"
	if user {
		args = append([]string{"--user"}, args...)
	}
	if write && !user && os.Geteuid() != 0 {
		args = append([]string{"-n", "systemctl"}, args...)
		command = "sudo"
	}
	return exec.CommandContext(ctx, command, args...).Output()
}

func startupServices(ctx context.Context) []startupService {
	specs := []startupService{{ID: "ui", Unit: uiServiceName()}}
	if isEngineWorker() {
		specs = []startupService{{ID: "node", Unit: "loom-node", User: true}}
	}
	for i := range specs {
		s := &specs[i]
		if !startupUnitName.MatchString(s.Unit) {
			continue
		}
		out, err := startupCommand(ctx, s.User, false, "show", s.Unit, "-p", "LoadState", "--value")
		s.Installed = err == nil && strings.TrimSpace(string(out)) == "loaded"
		if !s.Installed {
			continue
		}
		out, _ = startupCommand(ctx, s.User, false, "is-enabled", s.Unit)
		s.Enabled = strings.TrimSpace(string(out)) == "enabled"
		out, _ = startupCommand(ctx, s.User, false, "is-active", s.Unit)
		s.Active = strings.TrimSpace(string(out)) == "active"
	}
	return specs
}

func handleStartup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	if !isEngineWorker() && !usageVaultAccess(w) {
		return
	}
	if runtime.GOOS != "linux" {
		sendJSON(w, 200, map[string]any{"ok": true, "supported": false, "reason": "startup management currently requires Linux systemd"})
		return
	}
	if r.Method == http.MethodPost {
		startupMu.Lock()
		defer startupMu.Unlock()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	services := startupServices(ctx)
	if r.Method == http.MethodPost {
		var req struct {
			Service string `json:"service"`
			Enabled *bool  `json:"enabled"`
		}
		if !workspaceDecode(w, r, &req) {
			return
		}
		if req.Service != "" && req.Enabled != nil {
			var found *startupService
			for i := range services {
				if services[i].ID == req.Service {
					found = &services[i]
					break
				}
			}
			if found == nil || !found.Installed {
				sendJSON(w, 404, map[string]any{"ok": false, "error": "service not installed"})
				return
			}
			verb := "disable"
			if *req.Enabled {
				verb = "enable"
			}
			if _, err := startupCommand(ctx, found.User, true, verb, found.Unit); err != nil {
				sendJSON(w, 500, map[string]any{"ok": false, "error": "failed to update service startup: " + err.Error()})
				return
			}
			services = startupServices(ctx)
		}
	}
	sendJSON(w, 200, map[string]any{
		"ok":        true,
		"supported": true,
		"services":  services,
	})
}

func handleMachineStartup(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	handleMachineNodeStartup(w, r)
}

func handleMachineNodeStartup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	m, err := workspaceMachine(id)
	if err != nil {
		sendJSON(w, 404, map[string]any{"ok": false, "error": "machine not found"})
		return
	}
	n := savedMachineNode(m)
	if n == nil {
		sendJSON(w, 409, map[string]any{"ok": false, "error": "machine has no linked Loom node"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	req, err := nodeControlRequest(ctx, r.Method, n.URL, "/api/startup", r.Body)
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	req.Header.Set("Authorization", "Bearer "+n.WebKey)
	if ct := r.Header.Get("Content-Type"); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	resp, err := nodeClient.Do(req)
	if err != nil {
		sendJSON(w, 502, map[string]any{"ok": false, "error": "node unreachable"})
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = copyLimited(w, resp.Body, 1<<20)
}
