// loom — lightweight homelab & AI-stack companion control hub + Loom Node.
package loom

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Version is the release version. Development-channel builds override it at
// link time (-ldflags "-X …/internal/loom.Version=0.2.10-dev.<UTC timestamp>").
var Version = "0.3.1"

// Main is the real entrypoint called by cmd/loom.
func Main() {
	if len(os.Args) > 1 && os.Args[1] == "system-update" {
		mustExit(cmdSystemUpdate(os.Args[2:]))
		return
	}

	if len(os.Args) > 1 && os.Args[1] == "node" {
		if err := cmdNode(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "[err]", err)
			os.Exit(1)
		}
		return
	}

	haveConsole := setupConsole()
	loadDotEnv()
	cleanupOldBinary()
	adoptUserLoomHome()
	workspaceSessions.installRuntimeShutdown()
	defer workspaceSessions.shutdownRuntimes()

	args := os.Args[1:]
	noArgs := len(args) == 0
	cmd := "help"
	if len(args) > 0 {
		cmd = args[0]
		args = args[1:]
	}
	if noArgs && !haveConsole {
		mustExit(cmdApp(args))
		return
	}
	switch cmd {
	case "app":
		mustExit(cmdApp(args))
	case "web":
		mustExit(cmdWeb(args))
	case "ui":
		mustExit(cmdUI(args))
	case "password":
		mustExit(cmdPassword(args))
	case "set-web-key":
		mustExit(cmdSetWebKey(args))
	case "mcp":
		mustExit(cmdMCP(args))
	case "update":
		mustExit(cmdUpdate(args))
	case "where":
		mustExit(cmdWhere(args))
	case restartArg:
		mustExit(cmdRestartAfterUpdate(args))
	case "install":
		mustExit(cmdInstall(args))
	case "uninstall":
		mustExit(cmdUninstall(args))
	case "version", "-v", "--version":
		fmt.Println("loom", Version)
	case "help", "-h", "--help", "":
		printHelp()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printHelp()
		os.Exit(2)
	}
}

func printHelp() {
	fmt.Printf(`loom %s — homelab & AI-stack companion hub

Usage: loom <command> [args]

Interface (loom-ui):
  web [PORT]                    serve the interface in the foreground (default :2510)
  app                           start the UI, open the browser and tray icon
  ui [start|stop|restart|status]  manage the interface service
  password [--stdin]            set/reset the access password; revokes browser sessions
  set-web-key [key]             protect the control API; omitted = generate, "" = remove
  mcp token|revoke|status       manage the Loom MCP server (/mcp/loom) bearer token

Machine node (Linux / macOS):
  node init|serve|pair|listen|install|update
                                lightweight node for metrics, terminals, files & probes

Installation:
  where                         show binary, database and directory locations
  install | uninstall           install / uninstall
  update [--check]              update from GitHub releases
`, Version)
}

func mustExit(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "[err]", err)
		workspaceSessions.shutdownRuntimes()
		os.Exit(1)
	}
}

// LoomHome resolves the data directory.
// Precedence: $LOOM_HOME → /etc/default/loom → XDG / platform default.
func LoomHome() string {
	if h := os.Getenv("LOOM_HOME"); h != "" {
		return h
	}
	if h := readEtcDefault(); h != "" {
		return h
	}
	return defaultLoomHome()
}

// readEtcDefault parses /etc/default/loom for LOOM_HOME.
func readEtcDefault() string {
	b, err := os.ReadFile("/etc/default/loom")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		s = strings.TrimPrefix(s, "export ")
		if k, v, ok := strings.Cut(s, "="); ok && strings.TrimSpace(k) == "LOOM_HOME" {
			return strings.Trim(strings.TrimSpace(v), "\"'")
		}
	}
	return ""
}

func backendsDir() string  { return filepath.Join(LoomHome(), "backends") }
func binDir() string       { return filepath.Join(LoomHome(), "bin") }
func presetsDir() string   { return filepath.Join(LoomHome(), "presets") }
func memoryDir() string    { return filepath.Join(LoomHome(), "memory") }
func modelsDir() string    { return filepath.Join(LoomHome(), "models") }
func workspaceDir() string { return filepath.Join(LoomHome(), "workspace") }
func scriptsDir() string   { return filepath.Join(LoomHome(), "scripts") }

func serviceName() string {
	if n := os.Getenv("LOOM_SERVICE"); n != "" {
		return n
	}
	return "loom-engine"
}

var colorOn = isTerminal()

func col(code, s string) string {
	if !colorOn {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}
func bold(s string) string    { return col("1", s) }
func cyan(s string) string    { return col("1;36", s) }
func green(s string) string   { return col("32", s) }
func red(s string) string     { return col("31", s) }
func dim(s string) string     { return col("2", s) }
func yellow(s string) string  { return col("33", s) }
func magenta(s string) string { return col("35", s) }

func loadDotEnv() {
	for _, f := range []string{".env.local", ".env"} {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for k, v := range parseEnv(string(b)) {
			if os.Getenv(k) == "" {
				_ = os.Setenv(k, v)
			}
		}
	}
}
