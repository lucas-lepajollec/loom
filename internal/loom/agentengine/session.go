package agentengine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/creack/pty"
)

// runtimeSession holds a session's live state: its tmux attach client (a PTY
// whose bytes go to every terminal view), input bookkeeping and detection.
type runtimeSession struct {
	e  *Engine
	mu sync.Mutex
	s  *Session

	ptyFile  *os.File
	cmd      *exec.Cmd
	subs     map[*terminalSubscription]struct{}
	attachMu sync.Mutex

	stream     *textRing
	seqs       map[string]int64
	closed     bool
	cols, rows int
	desktop    map[any]time.Time

	changed  chan struct{}
	signals  []signalEvent
	working  bool
	workSeen time.Time
	idleSeen time.Time
	dialog   string
	// dialogKind: "menu" when the dialog on screen opened right after a
	// / command sent from Loom, "permission" otherwise.
	dialogKind string
	// dialogSig names the dialog last read off the screen; answeredSig the
	// one on screen when Loom answered it, at answeredAt. A CLI takes a
	// moment to clear a dialog once answered: until it does, that dialog is
	// not a new request.
	dialogSig   string
	answeredSig string
	answeredAt  time.Time
	// driveMu is held while Loom types into a dialog or a picker; screen
	// detection pauses meanwhile.
	driveMu sync.Mutex
	// controlsAt: when the footer was last read into Session.Controls.
	controlsAt time.Time
	// commands: / commands sent from Loom to a CLI that does not write them
	// in its transcript, with what they printed.
	commands []Block
	startAt  time.Time
	// screenHead identifies a conversation opened from the CLI: the active
	// OpenCode tab title, or Pi's visible transcript after a resume.
	screenHead       string
	trustOK          bool
	piProjectTrusted *bool // A trust choice accepted by Pi for this run.
	reattach         time.Time
	// The last prompt Loom typed into the pane: it identifies the CLI's
	// conversation file when several panes share a folder.
	lastPrompt   string
	lastPromptAt time.Time
}

type signalEvent struct {
	name string
	at   time.Time
}

func newRuntimeSession(e *Engine, s *Session) *runtimeSession {
	return &runtimeSession{
		e: e, s: s, subs: make(map[*terminalSubscription]struct{}), stream: newTextRing(256 << 10),
		seqs: map[string]int64{}, cols: 120, rows: 40, desktop: map[any]time.Time{},
		changed: make(chan struct{}),
	}
}

func (rs *runtimeSession) snapshot() Session {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return *rs.s
}

func (rs *runtimeSession) tmux() *tmux { return rs.e.tmuxFor(rs.s.Socket) }

// wake releases every waiter so it re-checks its condition.
func (rs *runtimeSession) wake() {
	rs.mu.Lock()
	close(rs.changed)
	rs.changed = make(chan struct{})
	rs.mu.Unlock()
}

// signal records a lifecycle signal (idle, working, stop, blocked, exit).
func (rs *runtimeSession) signal(name string) {
	rs.mu.Lock()
	rs.signals = append(rs.signals, signalEvent{name: name, at: time.Now()})
	if len(rs.signals) > 64 {
		rs.signals = rs.signals[len(rs.signals)-64:]
	}
	rs.mu.Unlock()
	rs.wake()
}

// ---------- terminal stream ----------

// attach starts the PTY attach client that streams the pane's output.
func (rs *runtimeSession) attach() {
	rs.attachMu.Lock()
	defer rs.attachMu.Unlock()
	rs.mu.Lock()
	if rs.ptyFile != nil || rs.closed || rs.s.MuxName == "" {
		rs.mu.Unlock()
		return
	}
	name := rs.s.MuxName
	t := rs.tmux()
	rs.mu.Unlock()
	select {
	case <-rs.e.stop:
		return
	default:
	}
	p, err := t.pane(name)
	if err != nil || p.Dead || p.Cols <= 0 || p.Rows <= 0 || p.Cols > math.MaxUint16 || p.Rows > math.MaxUint16 {
		return
	}
	cmd := exec.Command(t.bin, t.base("attach-session", "-t", "="+name)...)
	env := append([]string(nil), t.env...)
	env = append(env, "TERM=xterm-256color")
	cmd.Env = env
	cmd.Dir = os.TempDir()
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(p.Cols), Rows: uint16(p.Rows)})
	if err != nil {
		rs.e.logf("attach %s: %v", name, err)
		return
	}
	rs.mu.Lock()
	rs.ptyFile, rs.cmd = f, cmd
	rs.cols, rs.rows = p.Cols, p.Rows
	rs.mu.Unlock()
	go rs.readLoop(f, cmd)
}

func (rs *runtimeSession) readLoop(f *os.File, cmd *exec.Cmd) {
	buf := make([]byte, 32<<10)
	var carry []byte
	for {
		n, err := f.Read(buf)
		if n > 0 {
			chunk := append(carry, buf[:n]...)
			// Keep an incomplete UTF-8 sequence for the next read.
			cut := len(chunk)
			for i := 1; i <= 3 && i <= len(chunk); i++ {
				c := chunk[len(chunk)-i]
				if utf8.RuneStart(c) {
					if !utf8.FullRune(chunk[len(chunk)-i:]) {
						cut = len(chunk) - i
					}
					break
				}
			}
			out := append([]byte(nil), chunk[:cut]...)
			carry = append(carry[:0], chunk[cut:]...)
			rs.broadcast(f, out)
			rs.stream.write(stripANSI(string(out)))
			rs.mu.Lock()
			rs.s.LastActivityAt = time.Now().UnixMilli()
			rs.mu.Unlock()
		}
		if err != nil {
			break
		}
	}
	_ = cmd.Wait()
	rs.mu.Lock()
	if rs.ptyFile == f {
		rs.ptyFile, rs.cmd = nil, nil
		rs.invalidateTerminalStreams()
	}
	rs.mu.Unlock()
	f.Close()
}

func (rs *runtimeSession) detach() {
	rs.attachMu.Lock()
	defer rs.attachMu.Unlock()
	rs.mu.Lock()
	f, cmd := rs.ptyFile, rs.cmd
	rs.ptyFile, rs.cmd = nil, nil
	rs.invalidateTerminalStreams()
	rs.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if f != nil {
		f.Close()
	}
}

type terminalSubscription struct {
	out  chan []byte
	done chan struct{}
}

func (rs *runtimeSession) broadcast(f *os.File, b []byte) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.ptyFile != f {
		return
	}
	for sub := range rs.subs {
		select {
		case sub.out <- b:
		default:
			// A gap invalidates the entire stream, including queued bytes.
			close(sub.done)
			delete(rs.subs, sub)
		}
	}
}

// invalidateTerminalStreams requires rs.mu.
func (rs *runtimeSession) invalidateTerminalStreams() {
	for sub := range rs.subs {
		close(sub.done)
		delete(rs.subs, sub)
	}
}

func (rs *runtimeSession) subscribe() *terminalSubscription {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	sub := &terminalSubscription{out: make(chan []byte, 64), done: make(chan struct{})}
	rs.subs[sub] = struct{}{}
	return sub
}

func (rs *runtimeSession) unsubscribe(sub *terminalSubscription) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if _, ok := rs.subs[sub]; ok {
		close(sub.done)
		delete(rs.subs, sub)
	}
}

// writeRaw writes bytes to the pane through the attach client, exactly as a
// keyboard would.
func (rs *runtimeSession) writeRaw(d string) bool {
	rs.mu.Lock()
	f := rs.ptyFile
	rs.mu.Unlock()
	if f == nil {
		rs.attach()
		rs.mu.Lock()
		f = rs.ptyFile
		rs.mu.Unlock()
	}
	if f == nil {
		if rs.s.MuxName != "" {
			return rs.tmux().sendLiteral(rs.s.MuxName, d) == nil
		}
		return false
	}
	_, err := io.WriteString(f, d)
	return err == nil
}

// resize sets the pane size. A desktop view's size wins over phones while
// it is connected, unless the phone forces it.
func (rs *runtimeSession) resize(ctx context.Context, cols, rows int, viewport string, claim any, force bool) (int, int, error) {
	// Serialize geometry changes from multiple viewers and coordinate with PTY
	// attach/detach so a size cannot land on a superseded client.
	rs.attachMu.Lock()
	defer rs.attachMu.Unlock()
	rs.mu.Lock()
	now := time.Now()
	if viewport == "desktop" && claim != nil {
		rs.desktop[claim] = now
	}
	for k, at := range rs.desktop {
		if now.Sub(at) > 10*time.Minute {
			delete(rs.desktop, k)
		}
	}
	c, r := rs.cols, rs.rows
	f, name, t := rs.ptyFile, rs.s.MuxName, rs.tmux()
	blocked := viewport != "desktop" && viewport != "" && len(rs.desktop) > 0 && !force
	if blocked || (cols == c && rows == r) || name == "" {
		rs.mu.Unlock()
		return c, r, nil
	}
	rs.invalidateTerminalStreams()
	rs.mu.Unlock()
	cols, rows, err := t.resize(ctx, name, cols, rows)
	if err != nil {
		return c, r, err
	}
	if f != nil {
		err = pty.Setsize(f, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	}
	rs.mu.Lock()
	rs.cols, rs.rows = cols, rows
	rs.mu.Unlock()
	return cols, rows, err
}

func (rs *runtimeSession) releaseDesktop(claim any) {
	rs.mu.Lock()
	delete(rs.desktop, claim)
	rs.mu.Unlock()
}

// ---------- input ----------

// shouldApply implements at-most-once delivery for (clientId, seq).
func (rs *runtimeSession) shouldApply(cid string, seq int64) bool {
	if cid == "" || seq <= 0 {
		return true
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if seq <= rs.seqs[cid] {
		return false
	}
	rs.seqs[cid] = seq
	if len(rs.seqs) > 256 {
		for k := range rs.seqs {
			delete(rs.seqs, k)
			break
		}
	}
	return true
}

var plainPromptRe = regexp.MustCompile(`^[^\x00-\x08\x0b-\x1f\x7f]+\r$`)

// input delivers what the API received. A prompt (text ending in one \r) is
// pasted then submitted with a separate Enter, re-pressed while the text is
// still on the composer. Other input is written raw.
func (rs *runtimeSession) input(text string, useMux bool) (bool, error) {
	rs.mu.Lock()
	name, pid := rs.s.MuxName, rs.s.PID
	profile := profileFor(rs.s.Mode)
	working := rs.working && rs.dialog == ""
	rs.mu.Unlock()
	if name == "" || pid == nil {
		return false, nil
	}
	t := rs.tmux()
	if useMux && text == "\x1b" && working && profile != nil && profile.InterruptEcho != nil {
		if err := t.sendKeys(name, "Escape"); err != nil {
			return false, err
		}
		if _, ok := rs.waitFrame(500*time.Millisecond, func(f string) bool { return profile.InterruptEcho.MatchString(bottom(f, 6)) }); ok {
			return t.sendKeys(name, "Escape") == nil, nil
		}
		return true, nil
	}
	isPrompt := strings.HasSuffix(text, "\r") && strings.Count(text, "\r") == 1 && len(text) > 1
	multi := strings.Contains(text, "\n")
	if isPrompt && (plainPromptRe.MatchString(text) || (useMux && multi)) {
		body := strings.TrimSuffix(text, "\r")
		body = strings.Trim(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
		if strings.HasPrefix(body, "/") && !strings.Contains(body, "\n") {
			if before, err := t.captureText(name); err == nil {
				go rs.captureCommand(body, before)
			}
		}
		if err := t.pasteText(name, body); err != nil {
			return false, err
		}
		time.Sleep(enterDelay(body))
		if err := t.sendKeys(name, "Enter"); err != nil {
			return false, err
		}
		now := time.Now().UnixMilli()
		rs.mu.Lock()
		rs.s.LastSubmitAt = now
		rs.s.LastPromptAt = now
		rs.lastPrompt, rs.lastPromptAt = body, time.Now()
		rs.mu.Unlock()
		go rs.verifySubmit(body)
		rs.e.markDirty()
		return true, nil
	}
	if useMux && multi && !strings.HasSuffix(text, "\r") {
		return t.pasteText(name, strings.ReplaceAll(text, "\r\n", "\n")) == nil, nil
	}
	if text == "\r" {
		return t.sendKeys(name, "Enter") == nil, nil
	}
	return rs.writeRaw(text), nil
}

func enterDelay(body string) time.Duration {
	d := 60*time.Millisecond + time.Duration(len(body)/400)*20*time.Millisecond
	if d > 400*time.Millisecond {
		d = 400 * time.Millisecond
	}
	return d
}

// verifySubmit presses Enter again when the prompt is still sitting on the
// composer (a CLI busy repainting can take the first Enter as a newline).
func (rs *runtimeSession) verifySubmit(body string) {
	probe := lastLine(body)
	if len([]rune(probe)) > 40 {
		probe = string([]rune(probe)[:40])
	}
	probe = strings.TrimSpace(probe)
	if probe == "" {
		return
	}
	for i := 0; i < 3; i++ {
		time.Sleep(700 * time.Millisecond)
		rs.mu.Lock()
		name, p := rs.s.MuxName, profileFor(rs.s.Mode)
		rs.mu.Unlock()
		text, err := rs.tmux().captureText(name)
		if err != nil {
			return
		}
		if p != nil && p.WorkingLine != nil && p.WorkingLine.MatchString(text) {
			return
		}
		if !composerHolds(text, probe, p) {
			return
		}
		_ = rs.tmux().sendKeys(name, "Enter")
	}
}

func composerHolds(screen, probe string, p *Profile) bool {
	lines := strings.Split(strings.TrimRight(screen, "\n "), "\n")
	start := len(lines) - 8
	if start < 0 {
		start = 0
	}
	for _, l := range lines[start:] {
		t := strings.TrimSpace(l)
		if strings.Contains(t, probe) && (strings.HasPrefix(t, "❯") || strings.HasPrefix(t, ">") || strings.HasPrefix(t, "›") || strings.HasPrefix(t, "│") || strings.HasPrefix(t, "┃")) {
			return true
		}
	}
	return false
}

func lastLine(s string) string {
	s = strings.TrimRight(s, "\n")
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return s[i+1:]
	}
	return s
}

// ---------- launch ----------

// start runs the session's CLI in its pane (POST /interactive and /shell).
func (rs *runtimeSession) start(asShell bool) error {
	e := rs.e
	if !e.Available() {
		return errors.New("tmux is not installed on this machine")
	}
	rs.mu.Lock()
	s := rs.s
	if s.Adopted != "" && s.Socket != e.cfg.Socket {
		t := rs.tmux()
		if t.hasSession(s.MuxName) {
			if p, err := t.pane(s.MuxName); err == nil && !p.Dead {
				rs.mu.Unlock()
				rs.attach()
				rs.refreshPID()
				return nil
			}
			_ = t.killSession(s.MuxName)
		}
		// An imported session that has ended restarts in Loom's own tmux,
		// resuming the same conversation.
		rs.mu.Unlock()
		rs.detach()
		rs.mu.Lock()
		s.Socket, s.MuxName, s.Adopted = e.cfg.Socket, "loom-"+s.ID[:8], ""
		s.Launch.ResumeID = resumeIDOf(s)
		if s.Mode == "claude" && s.Launch.ResumeID == s.ID {
			if claudeTranscript(s.WorkingDir, s.ID) == "" {
				s.Launch.ResumeID = ""
			}
		}
	}
	mode := s.Mode
	if asShell {
		mode = "shell"
	}
	p := profileFor(mode)
	if p == nil {
		rs.mu.Unlock()
		return fmt.Errorf("unknown CLI %q", mode)
	}
	t := rs.tmux()
	if s.MuxName != "" && t.hasSession(s.MuxName) {
		if pi, err := t.pane(s.MuxName); err == nil && !pi.Dead {
			rs.mu.Unlock()
			rs.attach()
			rs.refreshPID()
			return nil
		}
	}
	opts := s.Launch
	rs.piProjectTrusted = nil
	opts.SessionID = s.ID
	if s.Mode == "claude" && !asShell {
		// Restarting a used Claude session resumes its conversation; a
		// session id that already has a transcript cannot be reused.
		cand := s.ClaudeSessionID
		if cand == "" {
			cand = s.ID
		}
		if opts.ResumeID == "" && claudeTranscript(s.WorkingDir, cand) != "" {
			opts.ResumeID = cand
		}
		if opts.ResumeID == "" && claudeTranscript(s.WorkingDir, s.ID) != "" {
			opts.ResumeID = s.ID
		}
	}
	if opts.ResumeID == "" && s.Mode != "claude" && s.ResumeSessionID != "" {
		opts.ResumeID = s.ResumeSessionID
	}
	dir, name := s.WorkingDir, s.MuxName
	rs.mu.Unlock()

	settings := e.Settings()
	opts.ClaudeMode = settings.ClaudeMode
	rs.mu.Lock()
	rs.s.Launch.ClaudeMode = opts.ClaudeMode // the modes Shift+Tab can reach
	rs.mu.Unlock()
	def := func(k string) string { v, _ := settings.Raw[k].(string); return strings.TrimSpace(v) }
	modelKey := map[string][2]string{
		"claude": {"claudeModel", "thinkingEffort"}, "codex": {"codexModel", "codexReasoningEffort"}, "antigravity": {"antigravityModel", "antigravityEffort"},
	}[mode]
	if opts.Model == "" && modelKey[0] != "" {
		opts.Model = def(modelKey[0])
	}
	if opts.Effort == "" && modelKey[1] != "" {
		opts.Effort = def(modelKey[1])
	}
	switch mode {
	case "codex":
		opts.BypassApproval = settings.CodexBypass
	case "antigravity":
		opts.BypassApproval = settings.AntigravityBypass
	}
	if mode == "claude" {
		opts.Settings = e.claudeSettingsJSON()
	}
	env := map[string]string{
		"LOOM_SESSION_ID":     s.ID,
		"LOOM_AGENT":          "1",
		"LOOM_AGENT_MUX":      name,
		"LOOM_AGENT_HOOK_URL": e.cfg.HookURL,
		"LOOM_AGENT_HOOK_KEY": e.HookKeyPath(),
		"PATH":                extendedPath(),
		"COLORTERM":           "truecolor",
		"CODEMAN_SESSION_ID":  "",
		"CODEMAN_MUX":         "",
		"DISABLE_AUTOUPDATER": "",
	}
	if e.cfg.ExtraEnv != nil {
		for k, v := range e.cfg.ExtraEnv(s.ID) {
			env[k] = v
		}
	}
	var command string
	if mode == "shell" {
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/bash"
		}
		command = "exec " + shellQuote(shell) + " -l"
	} else {
		bin := lookCLI(p.Binary)
		if bin == "" {
			return fmt.Errorf("%s is not installed (%s)", p.Label, p.Install)
		}
		argv := p.Argv(bin, opts)
		command = exports(env) + " && unset CLAUDECODE CODEMAN_SESSION_ID CODEMAN_MUX && exec " + shellJoin(argv)
	}
	if mode == "shell" {
		command = exports(env) + " && unset CODEMAN_SESSION_ID CODEMAN_MUX && " + command
	}
	rs.mu.Lock()
	cols, rows := rs.cols, rs.rows
	rs.mu.Unlock()
	if t.hasSession(name) {
		launch := "cd " + shellQuote(dir) + " && " + command
		if _, err := t.run(nil, "respawn-pane", "-k", "-t", "="+name+":", "bash", "-c", launch); err != nil {
			return err
		}
	} else if err := t.createSession(name, dir, cols, rows, 100000, env, command); err != nil {
		return err
	}
	rs.mu.Lock()
	rs.startAt = time.Now()
	rs.trustOK = false
	rs.s.Status = "idle"
	rs.s.IsWorking = false
	rs.s.LastError = ""
	rs.s.CLIVersion = versionOf(p)
	rs.s.CreatedAt = minNonZero(rs.s.CreatedAt, time.Now().UnixMilli())
	rs.working = false
	rs.mu.Unlock()
	rs.detach()
	rs.attach()
	rs.refreshPID()
	e.publishUpdate(rs)
	e.bus.publish("session:interactive", map[string]any{"id": s.ID})
	return nil
}

func minNonZero(a, b int64) int64 {
	if a == 0 || b < a {
		return b
	}
	return a
}

func exports(env map[string]string) string {
	var parts []string
	for k, v := range env {
		if v == "" {
			continue
		}
		parts = append(parts, "export "+k+"="+shellQuote(v))
	}
	if len(parts) == 0 {
		return "true"
	}
	sortStrings(parts)
	return strings.Join(parts, " && ")
}

func (rs *runtimeSession) refreshPID() {
	rs.mu.Lock()
	name := rs.s.MuxName
	rs.mu.Unlock()
	for i := 0; i < 20; i++ {
		if p, err := rs.tmux().pane(name); err == nil && p.PID > 0 && !p.Dead {
			pid := p.PID
			rs.mu.Lock()
			rs.s.PID = &pid
			rs.s.PaneCwd = p.Cwd
			rs.mu.Unlock()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// claudeTranscriptPath finds the JSONL of the session's current conversation.
func claudeProjectsDir() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "projects")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "projects")
}
