package agentengine

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"
)

// monitorLoop observes every running pane once a second: process exit, the
// CLI's working line, dialogs waiting for an answer, and the conversation
// identity the CLI is on.
func (e *Engine) monitorLoop() {
	defer e.wg.Done()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	n := 0
	for {
		select {
		case <-e.stop:
			return
		case <-tick.C:
		}
		n++
		e.mu.RLock()
		list := make([]*runtimeSession, 0, len(e.sessions))
		for _, rs := range e.sessions {
			list = append(list, rs)
		}
		e.mu.RUnlock()
		for _, rs := range list {
			rs.observe(n)
		}
		if n%5 == 0 {
			e.usage.tick()
		}
	}
}

type paneState struct {
	text string
	info paneInfo
	ok   bool
}

func (rs *runtimeSession) readPane() paneState {
	rs.mu.Lock()
	name := rs.s.MuxName
	rs.mu.Unlock()
	if name == "" {
		return paneState{}
	}
	t := rs.tmux()
	out, err := t.runChain(context.Background(),
		[]string{"capture-pane", "-p", "-t", "=" + name + ":"},
		[]string{"display-message", "-p", "-t", "=" + name + ":", "@@LOOM@@#{pane_pid}\t#{pane_dead}\t#{pane_width}\t#{pane_height}\t#{pane_current_path}\t#{pane_current_command}\t#{pane_dead_status}\t#{history_size}\t#{alternate_on}"})
	if err != nil {
		return paneState{}
	}
	i := strings.LastIndex(out, "@@LOOM@@")
	if i < 0 {
		return paneState{}
	}
	text := out[:i]
	f := strings.Split(strings.TrimRight(out[i+8:], "\n"), "\t")
	if len(f) < 9 {
		return paneState{}
	}
	var p paneInfo
	p.PID, _ = strconv.Atoi(f[0])
	p.Dead = f[1] == "1"
	p.Cols, _ = strconv.Atoi(f[2])
	p.Rows, _ = strconv.Atoi(f[3])
	p.Cwd, p.Command = f[4], f[5]
	p.ExitCode, _ = strconv.Atoi(f[6])
	p.HistSize, _ = strconv.Atoi(f[7])
	p.Alternate = f[8] == "1"
	return paneState{text: text, info: p, ok: true}
}

func (rs *runtimeSession) observe(n int) {
	rs.mu.Lock()
	if rs.closed {
		rs.mu.Unlock()
		return
	}
	running := rs.s.PID != nil
	name := rs.s.MuxName
	mode := rs.s.Mode
	rs.mu.Unlock()
	if !running || name == "" {
		return
	}
	ps := rs.readPane()
	if !ps.ok || ps.info.Dead {
		rs.markExited(ps)
		return
	}
	// Re-attach the stream if the attach client died (tmux restart, Loom
	// restart race).
	rs.mu.Lock()
	needAttach := rs.ptyFile == nil && time.Since(rs.reattach) > 3*time.Second
	if needAttach {
		rs.reattach = time.Now()
	}
	if ps.info.PID > 0 && (rs.s.PID == nil || *rs.s.PID != ps.info.PID) {
		pid := ps.info.PID
		rs.s.PID = &pid
	}
	rs.s.PaneCwd = ps.info.Cwd
	rs.mu.Unlock()
	if needAttach {
		go rs.attach()
	}
	p := profileFor(mode)
	if p == nil || p.Kind == "shell" {
		return
	}
	if p.Trust != nil && rs.autoTrust(p, ps.text) {
		return
	}
	rs.detectWork(p, ps.text)
	rs.detectDialog(p, ps.text)
	if n%3 == 0 {
		rs.e.trackConversation(rs)
	}
}

func (rs *runtimeSession) markExited(ps paneState) {
	rs.mu.Lock()
	if rs.s.PID == nil {
		rs.mu.Unlock()
		return
	}
	rs.s.PID = nil
	rs.s.IsWorking = false
	rs.working = false
	rs.s.Status = "stopped"
	if ps.ok && ps.info.Dead && ps.info.ExitCode != 0 {
		rs.s.LastError = "exited with code " + strconv.Itoa(ps.info.ExitCode)
	}
	id := rs.s.ID
	rs.mu.Unlock()
	rs.detach()
	rs.signal("exit")
	rs.e.approval.dropSession(id)
	rs.e.bus.publish("session:exit", map[string]any{"id": id})
	rs.e.publishUpdate(rs)
}

// bottom returns the last n non-empty rows of a frame.
func bottom(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\n "), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func (rs *runtimeSession) detectWork(p *Profile, text string) {
	if p.WorkingLine == nil {
		return
	}
	tail := bottom(text, 14)
	isWorking := p.WorkingLine.MatchString(tail)
	now := time.Now()
	rs.mu.Lock()
	was := rs.working
	if isWorking {
		rs.workSeen = now
	} else {
		rs.idleSeen = now
	}
	// Idle needs the working line gone for two seconds: spinners pause.
	becameIdle := was && !isWorking && now.Sub(rs.workSeen) >= 2*time.Second
	becameWorking := !was && isWorking
	if becameWorking {
		rs.working = true
		rs.s.IsWorking = true
		rs.s.Status = "busy"
	} else if becameIdle {
		rs.working = false
		rs.s.IsWorking = false
		rs.s.Status = "idle"
	}
	id, mode := rs.s.ID, rs.s.Mode
	hooks := p.Hooks && rs.s.Adopted == ""
	rs.mu.Unlock()
	if becameWorking {
		rs.signal("working")
		rs.e.bus.publish("session:working", map[string]any{"id": id})
		rs.e.markDirty()
	}
	if becameIdle {
		rs.signal("idle")
		rs.e.bus.publish("session:idle", map[string]any{"id": id})
		// CLIs without a stop hook finish their turn when they go idle.
		if !hooks {
			rs.e.bus.publish("session:completion", map[string]any{"sessionId": id, "mode": mode})
		}
		rs.e.markDirty()
	}
}

// detectDialog raises an approval while a CLI dialog is on screen and
// resolves it when the dialog leaves.
func (rs *runtimeSession) detectDialog(p *Profile, text string) {
	tail := bottom(text, 30)
	found := ""
	for _, re := range p.Dialogs {
		if loc := re.FindStringIndex(tail); loc != nil {
			found = tail
			break
		}
	}
	rs.mu.Lock()
	prev := rs.dialog
	rs.dialog = found
	id := rs.s.ID
	rs.mu.Unlock()
	if found != "" {
		options := parseDialogOptions(found)
		kind := "permission"
		if strings.Contains(strings.ToLower(found), "trust") {
			kind = "permission"
		}
		answerable := p.ID == "claude" && len(options) > 0
		rs.e.approval.raiseFromScreen(id, kind, dialogTitle(found), found, options, !answerable)
		if prev == "" {
			rs.signal("blocked")
		}
	} else if prev != "" {
		rs.e.approval.clearScreen(id)
	}
}

func dialogTitle(frame string) string {
	lines := strings.Split(frame, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if strings.HasSuffix(l, "?") && len([]rune(l)) > 6 {
			return strings.Trim(l, "│ ")
		}
	}
	return ""
}

// parseDialogOptions reads the numbered options of a dialog (1. Yes / 2. …).
func parseDialogOptions(frame string) []ApprovalOption {
	var last, run []ApprovalOption
	gap := 0
	commit := func() {
		if len(run) >= 2 && len(run) <= 6 {
			last = run
		}
		run = nil
		gap = 0
	}
	for _, line := range strings.Split(frame, "\n") {
		l := strings.TrimSpace(strings.Trim(line, "│┃ "))
		l = strings.TrimSpace(strings.TrimLeft(l, "❯›>"))
		n := 0
		label := ""
		if len(l) > 3 && l[0] >= '1' && l[0] <= '9' && (l[1] == '.' || l[1] == ')') && l[2] == ' ' {
			n = int(l[0] - '0')
			label = strings.TrimSpace(l[3:])
		}
		switch {
		case n > 0 && n == len(run)+1:
			run = append(run, ApprovalOption{N: n, Label: clip(label, 120)})
			gap = 0
		case n == 1:
			commit()
			run = []ApprovalOption{{N: 1, Label: clip(label, 120)}}
		case len(run) > 0:
			gap++
			if gap > 3 {
				commit()
			}
		}
	}
	commit()
	return last
}

// autoTrust accepts a CLI's workspace-trust dialog for the folder the user
// chose to open the session in, during the first minute and a half after
// launch. Everything else on screen is left to the user.
func (rs *runtimeSession) autoTrust(p *Profile, text string) bool {
	rs.mu.Lock()
	recent := time.Since(rs.startAt) < 90*time.Second
	done := rs.trustOK
	name := rs.s.MuxName
	rs.mu.Unlock()
	if !recent || done || !p.Trust.MatchString(bottom(text, 30)) {
		return false
	}
	t := rs.tmux()
	for i := 0; i < 5; i++ {
		frame, err := t.captureText(name)
		if err != nil {
			return true
		}
		if !p.Trust.MatchString(bottom(frame, 30)) {
			return true
		}
		if sel := selectedLine(frame); strings.Contains(sel, p.TrustYes) {
			_ = t.sendKeys(name, "Enter")
			rs.mu.Lock()
			rs.trustOK = true
			rs.mu.Unlock()
			rs.e.approval.clearScreen(rs.s.ID)
			return true
		}
		_ = t.sendKeys(name, "Down")
		time.Sleep(150 * time.Millisecond)
	}
	return true
}

func selectedLine(frame string) string {
	for _, l := range strings.Split(frame, "\n") {
		t := strings.TrimSpace(strings.Trim(l, "│┃ "))
		if strings.HasPrefix(t, "❯") || strings.HasPrefix(t, "›") || strings.HasPrefix(t, "▶") || strings.HasPrefix(t, "> ") {
			if len(t) > 3 {
				return t
			}
		}
	}
	return ""
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func sortStrings(s []string) { sort.Strings(s) }
