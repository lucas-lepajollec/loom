package agentengine

import (
	"context"
	"fmt"
	"regexp"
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
	text   string
	styled string
	info   paneInfo
	ok     bool
}

func (rs *runtimeSession) readPane() paneState {
	rs.mu.Lock()
	name, mode := rs.s.MuxName, rs.s.Mode
	rs.mu.Unlock()
	if name == "" {
		return paneState{}
	}
	t := rs.tmux()
	capture := "-p"
	if mode == "opencode" {
		capture = "-pe"
	}
	out, err := t.runChain(context.Background(),
		[]string{"capture-pane", capture, "-t", "=" + name + ":"},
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
	var styled string
	if mode == "opencode" {
		styled, text = text, anyEscRe.ReplaceAllString(text, "")
	}
	return paneState{text: text, styled: styled, info: p, ok: true}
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
	switch mode {
	case "opencode":
		rs.screenHead = openCodeActiveTab(ps.styled)
	case "pi":
		if piResumedScreen.MatchString(bottom(ps.text, 12)) {
			rs.screenHead = ps.text
		} else {
			rs.screenHead = ""
		}
	}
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
	rs.detectDialog(p, firstNonEmpty(ps.styled, ps.text))
	rs.noteControls(p, firstNonEmpty(ps.styled, ps.text))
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
func head(text string, n int) string {
	lines := strings.SplitN(strings.TrimLeft(text, "\n "), "\n", n+1)
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

var (
	ruleLine     = regexp.MustCompile(`^\s*[─━]{10,}`)
	cursorOption = regexp.MustCompile(`^\s*[>❯›]\s*\d+\.`)
)

// composerBelow reports whether the CLI's input row is drawn in text, the
// screen below a dialog's words. A dialog replaces the composer while it
// waits; an option row under a cursor ("❯ 1. Yes") is not one. CLIs that
// box their composer draw a rule right above it; Codex draws none.
func composerBelow(p *Profile, text string) bool {
	if p.PromptMarker == nil {
		return false
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if !p.PromptMarker.MatchString(l+" ") || cursorOption.MatchString(l) {
			continue
		}
		if p.ID == "codex" || (i > 0 && ruleLine.MatchString(lines[i-1])) {
			return true
		}
	}
	return false
}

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
	if !isWorking && p.ID == "antigravity" {
		// Back at its prompt while its subagents run: the turn goes on.
		rs.mu.Lock()
		path := rs.s.TranscriptPath
		rs.mu.Unlock()
		isWorking = path != "" && agyWaiting(path)
	}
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

// Dialog kinds read off the screen.
var (
	questionScreen = regexp.MustCompile(`(?m)^\s*Question \d+/\d+\b|☐|☒`)
	planScreen     = regexp.MustCompile(`(?i)Implement this plan\?|ready to execute\. Would you like to proceed\?`)
	artifactFooter = regexp.MustCompile(`(\d+) artifacts? · /artifact to review`)
	// Settings screens recognisable on their own (after a Loom restart the
	// / command that opened them is unknown).
	menuScreen = regexp.MustCompile(`(?i)Select model|Switch Model|Select Reasoning Level|Update Model Permissions|Enter to save|to use this session only|\bs session\b|←/→ to adjust`)
	menuLegend = regexp.MustCompile(`(?i)\b(?:esc|enter) to (?:save|confirm|select|cancel|close|exit|go back|submit|continue|apply|change)|↑/↓|←/→|\bNavigate\b`)
)

// detectDialog raises an approval while a CLI dialog is on screen and
// resolves it when the dialog leaves.
func (rs *runtimeSession) detectDialog(p *Profile, text string) {
	if !rs.driveMu.TryLock() {
		return // Loom is typing into the CLI right now
	}
	rs.driveMu.Unlock()
	styled := bottom(text, 40)
	text = anyEscRe.ReplaceAllString(text, "")
	tail := bottom(text, 40)
	found, at := "", 0
	for _, re := range p.Dialogs {
		// The words of a dialog can also sit in the history above the
		// composer (a command's output, a quoted file): only a dialog with
		// no composer below it waits for an answer.
		if loc := re.FindStringIndex(tail); loc != nil && !composerBelow(p, tail[loc[1]:]) {
			found, at = tail, loc[0]
			break
		}
	}
	nativeTitle, nativeSearch := "", (*string)(nil)
	nativeKind := ""
	switch p.ID {
	case "opencode":
		if title, search, _ := openCodeScreenMenu(styled); title != "" {
			nativeTitle, nativeSearch, nativeKind = title, search, "menu"
		}
		if openCodePermission.MatchString(tail) {
			nativeKind = "permission"
		}
	case "pi":
		switch {
		case piProjectTrust.MatchString(tail):
			nativeTitle, nativeKind = "Trust project folder?", "permission"
		case piSelectKeys.MatchString(tail) || piStructuredMenu.MatchString(tail):
			nativeKind = "menu"
			nativeSearch, nativeTitle = piMenuSearch(tail), piMenuTitle(tail)
		}
	}
	if nativeKind != "" {
		found = tail
	}
	rs.mu.Lock()
	prev := rs.dialog
	slash := strings.HasPrefix(rs.lastPrompt, "/") && time.Since(rs.lastPromptAt) < 20*time.Second
	// Any interactive screen a / command opens (a slider, a settings list,
	// tabs) ends with a key legend: it is a menu too.
	if found == "" && (slash || prev != "") && menuLegend.MatchString(bottom(text, 6)) {
		found = tail
	}
	rs.dialog = found
	id := rs.s.ID
	working := rs.working
	if nativeKind != "" {
		rs.dialogKind = nativeKind
	} else if found != "" && prev == "" {
		// A picker the user opened with a / command is a menu: shown in the
		// conversation, never counted as a request blocking the agent.
		rs.dialogKind = "permission"
		switch {
		case slash || menuScreen.MatchString(found):
			rs.dialogKind = "menu"
		case planScreen.MatchString(found):
			rs.dialogKind = "plan"
		case questionScreen.MatchString(found):
			rs.dialogKind = "question"
		}
	}
	kind := rs.dialogKind
	rs.mu.Unlock()
	if found != "" {
		list := p.parseScreenList(styled)
		// Claude, Codex and Antigravity pick an option with its digit or
		// with the arrow keys (checked on each CLI's real dialogs); the
		// others are answered in their terminal.
		answerable := (p.DigitAnswers || p.ScreenAnswers) && (len(list.Options) > 0 || kind == "menu")
		title := firstNonEmpty(nativeTitle, dialogTitle(found))
		if title == "" {
			title = optionsHeading(found)
		}
		if title == "" && !list.Numbered {
			title = menuHeading(found, list.Options)
		}
		it := &Approval{SessionID: id, Kind: kind, Message: title, ToolSummary: dialogSubject(found), Options: list.Options,
			AnswerInTerminal: !answerable, Context: clip(dialogExcerpt(found, at), 4000), Source: "screen", SessionScope: sessionScopeHint.MatchString(found)}
		if kind == "menu" {
			if list.Cursor >= 0 {
				c := list.Cursor
				it.Cursor = &c
			}
			it.Slider = parseSlider(found, p.Efforts)
			it.Search = nativeSearch
			if it.Search == nil {
				it.Search = searchField(found)
			}
			it.More = moreOptions(found)
			if tabLegend.MatchString(found) {
				if styled, err := rs.tmux().captureStyled(rs.snapshot().MuxName); err == nil {
					if head, tabs := parseTabs(styled); tabs != nil {
						it.Tabs = tabs
						if head != "" {
							it.Message = head
						}
					}
				}
			}
		}
		if rs.staleDialog(it) {
			return
		}
		rs.e.enrichScreenRequest(rs, p, it)
		rs.e.approval.raiseScreen(it)
		if prev == "" {
			rs.signal("blocked")
		}
		return
	} else {
		rs.mu.Lock()
		rs.answeredSig, rs.dialogSig = "", ""
		rs.mu.Unlock()
		if prev != "" {
			rs.e.approval.clearScreen(id)
		}
	}
	// Antigravity waits for its plan to be reviewed: "1 artifact · /artifact
	// to review" stays in its footer once the turn ends.
	// A reply typed instead of the card also ends the review.
	if p.ID == "antigravity" {
		if !working && artifactFooter.MatchString(bottom(text, 8)) {
			rs.e.raiseArtifactReview(rs)
		} else if a := rs.e.approval.forSession(id); a != nil && a.Source == "artifact" {
			rs.e.approval.resolve(id, "answered")
		}
	}
}

// dialogExcerpt is the part of the screen a card shows: the dialog and the
// few lines above it (its tool, its command), not the whole screen.
// answeredGrace is how long after an answer a dialog on screen is taken for
// the one just answered, still being cleared: detection retries, so a new
// dialog drawn meanwhile only waits that long.
const answeredGrace = 2 * time.Second

// staleDialog tells whether the dialog on screen is the one Loom just
// answered, which the CLI has not cleared yet. It is then not raised again,
// and nothing is recorded of it, so that the next dialog is read afresh.
func (rs *runtimeSession) staleDialog(it *Approval) bool {
	sig := it.Kind + "\x00" + it.Message + "\x00" + it.ToolSummary + "\x00" + fmt.Sprint(it.Options)
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if time.Since(rs.answeredAt) < answeredGrace || (rs.answeredSig != "" && sig == rs.answeredSig) {
		rs.dialog = ""
		return true
	}
	rs.answeredSig, rs.dialogSig = "", sig
	return false
}

func dialogExcerpt(screen string, at int) string {
	if at <= 0 || at > len(screen) {
		return screen
	}
	start := at
	for n := 0; n < 8 && start > 0; n++ {
		if i := strings.LastIndexByte(screen[:start-1], '\n'); i >= 0 {
			start = i + 1
		} else {
			start = 0
		}
	}
	return strings.TrimLeft(screen[start:], "\n")
}

// optionsHeading returns the line printed above a list's first option
// ("Update Model Permissions").
func optionsHeading(frame string) string {
	lines := strings.Split(frame, "\n")
	for i, line := range lines {
		if !startsOption(strings.Trim(line, "│┃ ")) || !strings.Contains(line, "1.") {
			continue
		}
		// The nearest short line above the list, skipping an explanatory
		// sentence ("Your pick is the default for new sessions.").
		for j := i - 1; j >= 0 && j >= i-4; j-- {
			l := strings.TrimSpace(strings.Trim(lines[j], "│┃ ─"))
			if l != "" && len([]rune(l)) <= 60 && !strings.HasSuffix(l, ".") {
				return clip(l, 160)
			}
		}
		return ""
	}
	return ""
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

// dialogSubject returns what a dialog asks about: the command, file, URL or
// tool printed above the question.
func dialogSubject(frame string) string {
	lines := strings.Split(frame, "\n")
	for i, line := range lines {
		l := strings.TrimSpace(strings.Trim(line, "│┃ "))
		if strings.HasPrefix(l, "Requesting permission for") {
			var out []string
			for _, next := range lines[i+1:] {
				n := strings.TrimSpace(strings.Trim(next, "│┃ "))
				if strings.HasSuffix(n, "?") || startsOption(n) {
					break
				}
				if n != "" {
					out = append(out, n)
				}
			}
			return clip(strings.Join(out, "\n"), 2000)
		}
	}
	// Codex prints the command as "$ cmd" under its question.
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(strings.Trim(lines[i], "│┃ "))
		if strings.HasPrefix(l, "$ ") {
			return clip(strings.TrimPrefix(l, "$ "), 2000)
		}
	}
	return ""
}

func startsOption(l string) bool {
	l = strings.TrimSpace(strings.TrimLeft(l, "❯›> "))
	return len(l) > 3 && l[0] >= '1' && l[0] <= '9' && (l[1] == '.' || l[1] == ')') && l[2] == ' '
}

// optionShortcut matches the key hint some CLIs print after an option: (y), (esc).
var optionShortcut = regexp.MustCompile(`\s+\((?:[a-z]|esc|shift\+tab|tab)\)$`)

// splitOption separates an option's title from the description a CLI prints
// in a second column ("Ask for approval   Read and edit workspace files…").
func splitOption(label string) (string, string) {
	label = optionShortcut.ReplaceAllString(strings.TrimSpace(label), "")
	if i := strings.Index(label, "   "); i > 0 {
		return strings.TrimSpace(label[:i]), strings.TrimSpace(label[i:])
	}
	if i := strings.Index(label, "  "); i > 0 && i < 40 {
		return strings.TrimSpace(label[:i]), strings.TrimSpace(label[i:])
	}
	return label, ""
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

// refreshDialog re-reads the screen right after Loom typed into a dialog,
// so a menu card follows the CLI without waiting for the next tick.
func (rs *runtimeSession) refreshDialog() {
	p := profileFor(rs.snapshot().Mode)
	if p == nil || p.Kind == "shell" {
		return
	}
	time.Sleep(160 * time.Millisecond)
	rs.detectDialog(p, rs.pickerFrame(p))
}
