package agentengine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// tmux wraps one tmux server, addressed by its socket name (-L). Every agent
// session is one tmux session holding one pane. The server outlives Loom: a
// restart of the web process re-attaches to the panes it finds.
type tmux struct {
	bin    string
	socket string
	// detach runs the command that may start the tmux server outside the
	// caller's process group / service cgroup (systemd-run --user --scope).
	detach func(args []string) []string
	env    []string
}

const tmuxTimeout = 8 * time.Second

var pasteSeq atomic.Int64

func newTmux(bin, socket string, env []string) *tmux {
	t := &tmux{bin: bin, socket: socket, env: env}
	t.detach = detachedLauncher(env)
	return t
}

func (t *tmux) base(args ...string) []string {
	return append([]string{"-L", t.socket}, args...)
}

func (t *tmux) run(ctx context.Context, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, tmuxTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.bin, t.base(args...)...)
	cmd.Env = t.env
	cmd.Dir = os.TempDir()
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), errors.New("tmux: " + msg)
	}
	return out.String(), nil
}

// runChain runs several tmux commands in one invocation, separated by ";".
func (t *tmux) runChain(ctx context.Context, cmds ...[]string) (string, error) {
	var args []string
	for i, c := range cmds {
		if i > 0 {
			args = append(args, ";")
		}
		args = append(args, c...)
	}
	return t.run(ctx, args...)
}

func (t *tmux) hasSession(name string) bool {
	_, err := t.run(context.Background(), "has-session", "-t", "="+name)
	return err == nil
}

// createSession starts a detached session whose single pane runs argv in dir.
// The pane is created idle first, configured (remain-on-exit, status off,
// history, environment), then respawned with the real command, so a command
// that exits instantly still leaves a readable dead pane.
func (t *tmux) createSession(name, dir string, cols, rows, history int, env map[string]string, command string) error {
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 40
	}
	if history <= 0 {
		history = 100000
	}
	tmp := os.TempDir()
	newArgs := t.base("set-option", "-g", "history-limit", strconv.Itoa(history), ";",
		"new-session", "-d", "-s", name, "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows), "-c", tmp, ";",
		"set-option", "-t", name, "history-limit", strconv.Itoa(history))
	argv := t.detach(append([]string{t.bin}, newArgs...))
	ctx, cancel := context.WithTimeout(context.Background(), tmuxTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = t.env
	cmd.Dir = tmp
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("tmux new-session: %s", strings.TrimSpace(string(out)+" "+err.Error()))
	}
	chain := [][]string{
		{"set-option", "-t", name, "remain-on-exit", "on"},
		{"set-option", "-t", name, "status", "off"},
		{"set-option", "-t", name, "prefix", "None"},
		{"set-option", "-t", name, "prefix2", "None"},
		{"set-option", "-t", name, "window-size", "latest"},
		{"set-option", "-t", name, "aggressive-resize", "on"},
		{"set-option", "-t", name, "mouse", "off"},
	}
	for k, v := range env {
		chain = append(chain, []string{"set-environment", "-t", name, k, v})
	}
	if _, err := t.runChain(context.Background(), chain...); err != nil {
		return err
	}
	_, _ = t.run(context.Background(), "set-option", "-sa", "terminal-overrides", ",*:Tc")
	launch := "cd " + shellQuote(dir) + " && " + command
	if _, err := t.run(context.Background(), "respawn-pane", "-k", "-c", tmp, "-t", name, "bash", "-c", launch); err != nil {
		return err
	}
	return nil
}

func (t *tmux) killSession(name string) error {
	_, err := t.run(context.Background(), "kill-session", "-t", "="+name)
	return err
}

// paneInfo reports the pane process and whether it has exited.
type paneInfo struct {
	PID       int
	Dead      bool
	Cols      int
	Rows      int
	Cwd       string
	Command   string
	ExitCode  int
	HistSize  int
	Alternate bool
}

func (t *tmux) pane(name string) (paneInfo, error) {
	out, err := t.run(context.Background(), "display-message", "-p", "-t", "="+name+":",
		"#{pane_pid}\t#{pane_dead}\t#{pane_width}\t#{pane_height}\t#{pane_current_path}\t#{pane_current_command}\t#{pane_dead_status}\t#{history_size}\t#{alternate_on}")
	if err != nil {
		return paneInfo{}, err
	}
	f := strings.Split(strings.TrimRight(out, "\n"), "\t")
	if len(f) < 9 {
		return paneInfo{}, errors.New("tmux: unexpected pane info")
	}
	p := paneInfo{Cwd: f[4], Command: f[5]}
	p.PID, _ = strconv.Atoi(f[0])
	p.Dead = f[1] == "1"
	p.Cols, _ = strconv.Atoi(f[2])
	p.Rows, _ = strconv.Atoi(f[3])
	p.ExitCode, _ = strconv.Atoi(f[6])
	p.HistSize, _ = strconv.Atoi(f[7])
	p.Alternate = f[8] == "1"
	return p, nil
}

// listSessions returns the tmux session names on this socket.
func (t *tmux) listSessions() ([]string, error) {
	out, err := t.run(context.Background(), "list-sessions", "-F", "#{session_name}")
	if err != nil {
		if strings.Contains(err.Error(), "no server running") || strings.Contains(err.Error(), "No such file") || strings.Contains(err.Error(), "error connecting") {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			names = append(names, l)
		}
	}
	return names, nil
}

// captureVisible returns the visible frame as plain text (no escapes).
func (t *tmux) captureText(name string) (string, error) {
	return t.run(context.Background(), "capture-pane", "-p", "-t", "="+name+":")
}

// captureStyled returns the visible frame with its colour escapes, to tell
// which tab of a menu is highlighted.
func (t *tmux) captureStyled(name string) (string, error) {
	return t.run(context.Background(), "capture-pane", "-p", "-e", "-t", "="+name+":")
}

// capture returns a replayable picture of the pane for a fresh xterm.
// full=true includes up to lines rows of scrollback; otherwise only the
// visible frame repainted at absolute positions.
type capture struct {
	Data      string
	Cols      int
	Rows      int
	HistLines int
	Alternate bool
}

func (t *tmux) capture(ctx context.Context, name string, full bool, lines int) (capture, error) {
	target := "=" + name + ":"
	geo := []string{"display-message", "-p", "-t", target, "#{cursor_x} #{cursor_y} #{pane_width} #{pane_height} #{history_size} #{alternate_on}"}
	var cap []string
	if full {
		if lines <= 0 {
			lines = 100000
		}
		cap = []string{"capture-pane", "-p", "-e", "-J", "-S", "-" + strconv.Itoa(lines), "-t", target}
	} else {
		cap = []string{"capture-pane", "-p", "-e", "-t", target}
	}
	out, err := t.runChain(ctx, cap, geo)
	if err != nil {
		return capture{}, err
	}
	body := strings.TrimSuffix(out, "\n")
	cut := strings.LastIndex(body, "\n")
	cursor := body[cut+1:]
	frame := ""
	if cut >= 0 {
		frame = body[:cut]
	}
	var cx, cy, cols, rows, hist, alt int
	if n, _ := fmt.Sscanf(cursor, "%d %d %d %d %d %d", &cx, &cy, &cols, &rows, &hist, &alt); n < 4 {
		return capture{Data: crlf(strings.TrimRight(body, "\n")) + "\x1b[0m"}, nil
	}
	c := capture{Cols: cols, Rows: rows, HistLines: hist, Alternate: alt == 1}
	if full {
		// The frame includes trailing blank rows. Retain them so replay puts
		// the visible pane at the bottom of scrollback, then place the cursor
		// using pane coordinates.
		if strings.TrimSpace(stripANSI(frame)) != "" {
			c.Data = crlf(frame)
		}
		c.Data += fmt.Sprintf("\x1b[0m\x1b[%d;%dH", cy+1, min(cx+1, cols))
		return c, nil
	}
	rowsText := strings.Split(strings.TrimRight(frame, "\n"), "\n")
	var b strings.Builder
	for i := 0; i < len(rowsText) && i < rows; i++ {
		fmt.Fprintf(&b, "\x1b[%d;1H%s\x1b[0m", i+1, rowsText[i])
	}
	if cx >= cols {
		cx = cols - 1
	}
	fmt.Fprintf(&b, "\x1b[%d;%dH", cy+1, cx+1)
	c.Data = b.String()
	return c, nil
}

func crlf(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}

// pasteText types text into the pane as one bracketed paste (when the pane
// asked for bracketed paste). A single character is typed as a key instead,
// so a dialog option selects.
func (t *tmux) pasteText(name, text string) error {
	target := "=" + name + ":"
	if len([]rune(text)) == 1 {
		_, err := t.run(context.Background(), "send-keys", "-t", target, "-l", "--", escapeTrailingSemicolon(text))
		return err
	}
	buf := fmt.Sprintf("loom-submit-%d-%d", os.Getpid(), pasteSeq.Add(1))
	if _, err := t.run(context.Background(), "set-buffer", "-b", buf, "--", escapeTrailingSemicolon(text)); err != nil {
		return err
	}
	if _, err := t.run(context.Background(), "paste-buffer", "-p", "-d", "-b", buf, "-t", target); err != nil {
		_, _ = t.run(context.Background(), "delete-buffer", "-b", buf)
		return err
	}
	return nil
}

// sendKeys sends tmux key names (Enter, Escape, Up, C-c…).
func (t *tmux) sendKeys(name string, keys ...string) error {
	args := append([]string{"send-keys", "-t", "=" + name + ":"}, keys...)
	_, err := t.run(context.Background(), args...)
	return err
}

// sendLiteral writes raw bytes through tmux without key-name parsing.
func (t *tmux) sendLiteral(name, text string) error {
	if text == "" {
		return nil
	}
	_, err := t.run(context.Background(), "send-keys", "-t", "="+name+":", "-l", "--", escapeTrailingSemicolon(text))
	return err
}

func (t *tmux) resize(ctx context.Context, name string, cols, rows int) (int, int, error) {
	target := "=" + name + ":"
	out, err := t.runChain(ctx,
		[]string{"resize-window", "-t", target, "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows)},
		[]string{"display-message", "-p", "-t", target, "#{pane_width} #{pane_height}"},
	)
	if err != nil {
		return 0, 0, err
	}
	if n, _ := fmt.Sscanf(out, "%d %d", &cols, &rows); n != 2 || cols <= 0 || rows <= 0 {
		return 0, 0, errors.New("tmux: unexpected pane dimensions")
	}
	return cols, rows, nil
}

// Refresh the attach client after capturing a pane. Any changes during the
// capture are reflected by a full tmux redraw on the live stream.
func (t *tmux) refreshClient(ctx context.Context, name string, pid int) error {
	format := fmt.Sprintf("#{?#{==:#{client_pid},%d},#{client_name},}", pid)
	out, err := t.run(ctx, "list-clients", "-t", "="+name, "-F", format)
	if err != nil {
		return err
	}
	client := strings.TrimSpace(out)
	if client == "" {
		return errors.New("tmux: attach client unavailable")
	}
	_, err = t.run(ctx, "refresh-client", "-t", client)
	return err
}

func (t *tmux) setEnv(name, key, value string) error {
	_, err := t.run(context.Background(), "set-environment", "-t", "="+name, key, value)
	return err
}

func escapeTrailingSemicolon(s string) string {
	if strings.HasSuffix(s, ";") {
		return s[:len(s)-1] + "\\;"
	}
	return s
}

// shellQuote quotes s for bash -c.
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("@%+=:,./-_", r)) {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shellJoin(argv []string) string {
	q := make([]string, len(argv))
	for i, a := range argv {
		q[i] = shellQuote(a)
	}
	return strings.Join(q, " ")
}
