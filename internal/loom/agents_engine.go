package loom

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/agentengine"
)

// Loom's own agent engine runs the native CLIs in tmux and serves the same
// session API the Agents interface already uses. The gateway routes
// /api/codeman/* to it when it is the selected backend; an external Codeman
// server stays available as the alternative during the transition.

const (
	agentsBackendLoom    = "loom"
	agentsBackendCodeman = "codeman"
	nativeAgentsURL      = "http://loom-agents.internal"
)

var (
	agentEngineMu  sync.Mutex
	agentEngine    *agentengine.Engine
	agentEngineErr error
	agentsBackendM sync.Mutex
)

func agentEngineDir() string { return filepath.Join(LoomHome(), "agent-engine") }

// agentEngineSocket is the engine's private socket: in its data folder, or
// in a private runtime folder when that path is too long for a unix socket.
func agentEngineSocket() string {
	p := filepath.Join(agentEngineDir(), "engine.sock")
	if len(p) < 100 {
		return p
	}
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" {
		base = filepath.Join(os.TempDir(), "loom-"+strconv.Itoa(os.Getuid()))
	}
	dir := filepath.Join(base, "loom-agents")
	_ = os.MkdirAll(dir, 0o700)
	_ = os.Chmod(dir, 0o700)
	sum := sha256.Sum256([]byte(filepath.Clean(LoomHome())))
	return filepath.Join(dir, hex.EncodeToString(sum[:6])+".sock")
}

func agentsBackendPath() string { return filepath.Join(LoomHome(), "agents.json") }

var agentsBackendCache struct {
	home    string
	backend string
	explicit bool
}

// agentsBackend is the session backend in use: Loom's engine, or an external
// Codeman an existing installation was connected to.
func agentsBackend() string {
	agentsBackendM.Lock()
	defer agentsBackendM.Unlock()
	if runtime.GOOS == "windows" {
		return agentsBackendCodeman
	}
	home := LoomHome()
	if agentsBackendCache.explicit && agentsBackendCache.home == home {
		return agentsBackendCache.backend
	}
	b, err := os.ReadFile(agentsBackendPath())
	if err == nil {
		var cfg struct {
			Backend string `json:"backend"`
		}
		if json.Unmarshal(b, &cfg) == nil && (cfg.Backend == agentsBackendLoom || cfg.Backend == agentsBackendCodeman) {
			agentsBackendCache.home = home
			agentsBackendCache.backend = cfg.Backend
			agentsBackendCache.explicit = true
			return cfg.Backend
		}
	}
	// An installation already connected to Codeman keeps it until the person
	// switches; a new one starts on Loom's engine.
	if _, err := os.Stat(codemanConfigPath()); err == nil {
		return agentsBackendCodeman
	}
	return agentsBackendLoom
}

func setAgentsBackend(backend string) error {
	if backend != agentsBackendLoom && backend != agentsBackendCodeman {
		return errors.New("unknown backend")
	}
	agentsBackendM.Lock()
	defer agentsBackendM.Unlock()
	b, _ := json.MarshalIndent(map[string]any{"backend": backend, "changed_at": time.Now().UTC().Format(time.RFC3339)}, "", "  ")
	if err := os.MkdirAll(LoomHome(), 0o700); err != nil {
		return err
	}
	if err := memWriteFileAtomic(agentsBackendPath(), b, 0o600); err != nil {
		return err
	}
	agentsBackendCache.home = LoomHome()
	agentsBackendCache.backend = backend
	agentsBackendCache.explicit = true
	return nil
}

func nativeAgents() bool { return agentsBackend() == agentsBackendLoom }

// activeCodemanConfig is the session API Loom's own code calls: the engine
// when it is selected, else the saved Codeman connection (nil when none).
func activeCodemanConfig() *codemanConfig {
	if nativeAgents() {
		return &codemanConfig{URL: nativeAgentsURL, Username: "loom"}
	}
	return savedCodemanConfig()
}

// nativeAgentsClient reaches the engine on its private unix socket.
var nativeAgentsClient = &http.Client{
	Transport: &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", agentEngineSocket())
		},
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 11 * time.Minute,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// startAgentEngine opens the engine and serves it on its unix socket for the
// life of ctx. Hooks from the panes (`loom agent-hook`) post to the same socket.
func startAgentEngine(ctx context.Context) {
	if runtime.GOOS == "windows" {
		return
	}
	agentEngineMu.Lock()
	if agentEngine != nil {
		agentEngineMu.Unlock()
		return
	}
	exe, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	e, err := agentengine.New(agentengine.Config{
		Home:    agentEngineDir(),
		Socket:  agentTmuxSocket(),
		Exe:     exe,
		HookURL: "unix://" + agentEngineSocket(),
		Version: Version,
		ExtraEnv: func(sessionID string) map[string]string {
			return map[string]string{"LOOM_HOME": LoomHome()}
		},
		Logf: func(format string, args ...any) { fmt.Printf("[loom web] "+format+"\n", args...) },
	})
	if err != nil {
		agentEngineErr = err
		agentEngineMu.Unlock()
		fmt.Printf("[loom web] agent engine unavailable: %v\n", err)
		return
	}
	if err := e.Open(); err != nil {
		agentEngineErr = err
		agentEngineMu.Unlock()
		return
	}
	sock := agentEngineSocket()
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		agentEngineErr = err
		agentEngineMu.Unlock()
		e.Close()
		fmt.Printf("[loom web] agent engine socket: %v\n", err)
		return
	}
	_ = os.Chmod(sock, 0o600)
	agentEngine = e
	agentEngineMu.Unlock()
	srv := &http.Server{Handler: e.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
		e.Close()
		_ = os.Remove(sock)
	}()
}

// agentTmuxSocket names the tmux server of this Loom home, so a test
// instance never shares panes with the installation's own.
func agentTmuxSocket() string {
	sum := sha256.Sum256([]byte(filepath.Clean(LoomHome())))
	return "loom-agents-" + hex.EncodeToString(sum[:4])
}

func currentAgentEngine() *agentengine.Engine {
	agentEngineMu.Lock()
	defer agentEngineMu.Unlock()
	return agentEngine
}

// handleAgentsBackend reads or switches the session backend.
func handleAgentsBackend(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		out := map[string]any{"ok": true, "backend": agentsBackend(), "native_available": currentAgentEngine() != nil && currentAgentEngine().Available()}
		if agentEngineErr != nil {
			out["native_error"] = agentEngineErr.Error()
		}
		_, err := os.Stat(codemanConfigPath())
		out["codeman_configured"] = err == nil
		out["codeman_state"] = codemanStateAvailable()
		sendJSON(w, 200, out)
	case http.MethodPost:
		var req struct {
			Backend string `json:"backend"`
			Import  bool   `json:"import"`
		}
		if !workspaceDecode(w, r, &req) {
			return
		}
		if req.Backend == agentsBackendLoom {
			e := currentAgentEngine()
			if e == nil || !e.Available() {
				sendJSON(w, 409, map[string]any{"ok": false, "error": "Loom's agent engine needs tmux on this machine"})
				return
			}
		}
		var report *agentengine.ImportReport
		if req.Backend == agentsBackendLoom && req.Import {
			rep, err := currentAgentEngine().ImportCodeman(codemanStateDir())
			if err != nil {
				sendJSON(w, 500, map[string]any{"ok": false, "error": "import: " + err.Error()})
				return
			}
			report = &rep
		}
		if err := setAgentsBackend(req.Backend); err != nil {
			sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		out := map[string]any{"ok": true, "backend": req.Backend}
		if report != nil {
			out["import"] = report
		}
		sendJSON(w, 200, out)
	default:
		w.Header().Set("Allow", "GET, POST")
		sendJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
	}
}

// handleAgentsImport imports Codeman's sessions, schedules and defaults into
// Loom's engine without switching.
func handleAgentsImport(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	e := currentAgentEngine()
	if e == nil {
		sendJSON(w, 409, map[string]any{"ok": false, "error": "Loom's agent engine is not running"})
		return
	}
	rep, err := e.ImportCodeman(codemanStateDir())
	if err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "import": rep})
}

func codemanStateDir() string {
	if d := strings.TrimSpace(os.Getenv("CODEMAN_DATA_DIR")); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codeman")
}

func codemanStateAvailable() bool {
	_, err := os.Stat(filepath.Join(codemanStateDir(), "state.json"))
	return err == nil
}
