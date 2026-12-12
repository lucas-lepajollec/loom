package loom

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/web"
)

func isEngineWorker() bool { return os.Getenv("LOOM_UI_SERVICE") == "loom-node" }

const defaultNodeListen = "127.0.0.1:2511"

// cmdNode manages the lightweight Loom Node daemon (metrics, terminals, files,
// authorized exec, local AI / agent / SSH probes, pairing, and self-update).
func cmdNode(args []string) error {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return errors.New("loom node currently supports Linux and macOS")
	}
	if os.Geteuid() == 0 {
		return errors.New("run loom node as your user, without sudo")
	}
	if len(args) == 0 {
		return errors.New("usage: loom node init|serve|pair|listen|install|update|capabilities [--home DIR] [--listen lan|HOST:PORT|local]")
	}
	action := args[0]
	if action == "capabilities" && len(args) == 1 {
		fmt.Println("engine-node-v1")
		return nil
	}
	if action == "listen" {
		if len(args) < 2 || strings.HasPrefix(args[1], "-") {
			return errors.New("usage: loom node listen lan|ADDR:PORT|:PORT|local [--home DIR]")
		}
		args = append([]string{action, "--listen", args[1]}, args[2:]...)
	}
	flags := flag.NewFlagSet("loom node", flag.ContinueOnError)
	home := flags.String("home", defaultLoomHome()+"-node", "separate node data root")
	listen := flags.String("listen", defaultNodeListen, "node control listener")
	jsonOutput := flags.Bool("json", false, "print pairing details as JSON")
	ifUnpaired := flags.Bool("if-unpaired", false, "issue a code only when unpaired")
	check := flags.Bool("check", false, "check node update without installing")
	noObserve := flags.Bool("no-observe", false, "disable node observe module (init only)")
	noTerminal := flags.Bool("no-terminal", false, "disable node terminal module (init only)")
	// Deprecated compatibility flags accepted silently during init.
	_ = flags.String("bin", "", "deprecated")
	_ = flags.String("models", "", "deprecated")
	_ = flags.Bool("no-voice", false, "deprecated")
	_ = flags.Bool("no-harness", false, "deprecated")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected node arguments")
	}
	if action != "init" && action != "serve" && action != "pair" && action != "install" && action != "listen" && action != "update" {
		return errors.New("unknown node action")
	}
	if action != "update" && *check {
		return errors.New("--check applies only to node update")
	}
	if action != "init" && (*noObserve || *noTerminal) {
		return errors.New("--no-observe and --no-terminal apply only to node init")
	}
	abs, err := filepath.Abs(*home)
	if err != nil {
		return err
	}
	if abs == filepath.Clean(defaultLoomHome()) || abs == filepath.Clean(readEtcDefault()) {
		return errors.New("node data must be separate from the main Loom installation")
	}
	if err := os.Setenv("LOOM_HOME", abs); err != nil {
		return err
	}
	_ = os.Setenv("LOOM_UI_SERVICE", "loom-node")

	explicitListen, explicitObserve, explicitTerminal := false, false, false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "no-terminal" {
			explicitTerminal = true
		}
		if f.Name == "no-observe" {
			explicitObserve = true
		}
		if f.Name == "listen" {
			explicitListen = true
		}
	})
	if !explicitListen {
		if saved := getStr(bkState, "node_listener"); saved != "" {
			*listen = saved
		}
	}
	if action != "listen" || !strings.HasPrefix(*listen, ":") {
		resolved, err := resolveNodeListener(*listen)
		if err != nil {
			return err
		}
		*listen = resolved
	}
	if action != "pair" && (*jsonOutput || *ifUnpaired) {
		return errors.New("--json and --if-unpaired apply only to node pair")
	}
	switch action {
	case "init":
		if err := initEngineWorker(); err != nil {
			return err
		}
		if explicitTerminal {
			if err := putBool(bkState, nodeTerminalDisabledKey, *noTerminal); err != nil {
				return err
			}
		}
		if explicitObserve {
			return putBool(bkState, nodeObserveDisabledKey, *noObserve)
		}
		return nil
	case "install":
		return installEngineWorker(abs, *listen)
	case "listen":
		return changeNodeListener(abs, *listen)
	case "pair":
		return printNodePairDetails(*listen, *ifUnpaired, *jsonOutput)
	case "update":
		if *check {
			return cmdUpdate([]string{"--check"})
		}
		return cmdUpdate(nil)
	default:
		return serveEngineWorker(*listen)
	}
}

func nodeTokenPath() string { return filepath.Join(LoomHome(), "node.token") }

func readNodeToken() (string, error) {
	st, err := os.Lstat(nodeTokenPath())
	if err != nil {
		return "", fmt.Errorf("node credential unavailable: run loom node init: %w", err)
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
		return "", errors.New("node credential must be a regular file with mode 0600")
	}
	b, err := os.ReadFile(nodeTokenPath())
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(b))
	decoded, err := hex.DecodeString(token)
	if err != nil || len(decoded) != 32 {
		return "", errors.New("invalid node credential")
	}
	return token, nil
}

func newNodeToken() (string, error) {
	var b [32]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}

func initEngineWorker() error {
	if err := os.MkdirAll(LoomHome(), 0700); err != nil {
		return err
	}
	marker := filepath.Join(LoomHome(), "node.mode")
	if _, err := os.Stat(marker); os.IsNotExist(err) {
		if err := os.WriteFile(marker, []byte("engine-node-v1\n"), 0600); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(nodeTokenPath()); os.IsNotExist(err) {
		token, err := newNodeToken()
		if err != nil {
			return err
		}
		f, err := os.OpenFile(nodeTokenPath(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = io.WriteString(f, token+"\n")
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if _, err := readNodeToken(); err != nil {
		return err
	}
	fmt.Printf("Loom node initialized in %s. Machine credential: %s (keep private).\n", LoomHome(), nodeTokenPath())
	return nil
}

func nodeAuth(hash string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if hash == "" || !checkBearer(r, hash) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="loom-node"`)
			sendJSON(w, 401, map[string]any{"ok": false, "error": "node credential required"})
			return
		}
		if r.Header.Get("Origin") != "" {
			sendJSON(w, 403, map[string]any{"ok": false, "error": "node accepts machine requests only"})
			return
		}
		next(w, r)
	}
}

func newEngineWorkerMux(token string) *http.ServeMux {
	return newEngineWorkerMuxModules(token, newNodeTerminalServer(defaultNodeTerminalLimit))
}

func newEngineWorkerMuxModules(token string, terminal *nodeTerminalServer) *http.ServeMux {
	mux := http.NewServeMux()
	hash := ""
	if token != "" {
		hash = hashWebKey(token)
	}
	api := func(path string, h http.HandlerFunc) {
		if controlActionRequiresPost(path) {
			next := h
			h = func(w http.ResponseWriter, r *http.Request) {
				if workspaceMethod(w, r, http.MethodPost) {
					next(w, r)
				}
			}
		}
		mux.HandleFunc(path, nodeAuth(hash, controlRequests(path, h)))
	}
	api("/api/node/terminal/ws", terminal.ws)
	api(nodeExecPath, nodeFilesGate(handleNodeExec))
	api("/api/node/modules", handleNodeModules)
	for path, h := range map[string]http.HandlerFunc{
		"/api/files/root":  handleFilesRoot,
		"/api/files/tree":  handleFilesTree,
		"/api/files/list":  handleFilesList,
		"/api/files/read":  handleFilesRead,
		"/api/files/raw":   handleFilesRaw,
		"/api/files/write": handleFilesWrite,
		"/api/files/op":    handleFilesOp,
	} {
		api(path, nodeFilesGate(h))
	}
	api("/api/node/observe", handleNodeObserve)
	api("/api/node/inventory", handleNodeInventory)
	api("/api/node/local-ai", handleNodeLocalAI)
	api("/api/node/agents", handleNodeAgents)
	api("/api/node/ssh", handleNodeSSH)
	api("/api/node/folders", nodeFilesGate(handleNodeFolders))
	api("/api/node/workspace", nodeFilesGate(handleNodeWorkspace))
	api("/api/ping", handlePing)
	api("/api/update", handleUpdateCheck)
	api("/api/update/apply", handleUpdateApply)
	api("/api/startup", handleStartup)
	api("/api/node/info", func(w http.ResponseWriter, r *http.Request) {
		if !workspaceMethod(w, r, http.MethodGet) {
			return
		}
		node, err := describeNode()
		if err != nil {
			sendJSON(w, 503, map[string]any{"ok": false, "error": "node identity unavailable"})
			return
		}
		sendJSON(w, 200, map[string]any{
			"ok":           true,
			"id":           node.ID,
			"name":         node.Name,
			"hostname":     node.Name,
			"version":      Version,
			"role":         node.Role,
			"modules":      node.Modules,
			"handshake":    node.Handshake,
			"capabilities": []string{"observe", "terminal", "files", "exec", "probes", "node-updates", "startup"},
		})
	})
	mux.HandleFunc("/api/node/pair", controlRequests("/api/node/pair", handleNodePair))
	return mux
}

func localLoopbackHost(host string) bool {
	return host == "localhost" || (net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback())
}

func serveEngineWorker(addr string) error {
	token, err := readNodeToken()
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	code, err := issueNodePairCode(true, time.Now())
	if err != nil {
		return err
	}
	printNodePairCode(code)
	discovery, err := startNodeDiscovery(ln.Addr().String())
	if err != nil {
		fmt.Printf("[loom node] LAN discovery unavailable: %v\n", err)
	}
	if discovery != nil {
		defer discovery.Close()
	}
	host, port, _ := net.SplitHostPort(addr)
	webBound.host, webBound.port = host, func() int { n, _ := strconv.Atoi(port); return n }()
	tuneDefaultHTTPTransport()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	terminal := newNodeTerminalServer(defaultNodeTerminalLimit)
	defer terminal.stop()

	srv := &http.Server{
		BaseContext:       func(net.Listener) context.Context { return ctx },
		Handler:           web.WithCompression(newEngineWorkerMuxModules(token, terminal)),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	go func() {
		<-ctx.Done()
		terminal.stop()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	fmt.Printf("[loom node] %s (modules: %s)\n", addr, strings.Join(nodeModules(), ", "))
	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func nodeFilesGate(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !nodeTerminalEnabled() {
			sendJSON(w, 409, map[string]any{"ok": false, "error": "files are turned off on this machine"})
			return
		}
		h(w, r)
	}
}
