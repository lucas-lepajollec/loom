package agentengine

import (
	"regexp"
	"sort"
	"strings"
	"time"
)

// captureCommand records what a / command printed on screen, for CLIs that
// keep no trace of it in their transcript. The output
// is the text that appeared above the composer once the CLI is back at its
// prompt. A command that starts a turn is left to the transcript.
func (rs *runtimeSession) captureCommand(cmd, before string) {
	s := rs.snapshot()
	p := profileFor(s.Mode)
	if p == nil || !p.CaptureSlash {
		return
	}
	at := time.Now()
	time.Sleep(1200 * time.Millisecond)
	after := ""
	menu := false
	for time.Since(at) < 90*time.Second {
		f := rs.frame()
		rs.mu.Lock()
		dialog, working := rs.dialog != "", rs.working
		rs.mu.Unlock()
		if working {
			return
		}
		menu = menu || dialog
		if !dialog && rs.driveMu.TryLock() {
			rs.driveMu.Unlock()
			if p.PromptMarker.MatchString(bottom(f, 8)) {
				after = f
				break
			}
		}
		time.Sleep(700 * time.Millisecond)
	}
	out := clip(screenAddition(before, after, cmd), 6000)
	// A menu left without a choice leaves nothing worth a line in the thread.
	if menu && (out == "" || cancelledCommand.MatchString(out)) {
		return
	}
	b := Block{Kind: "command", Label: "Command", Role: "user", Text: cmd, Timestamp: at.UTC().Format(time.RFC3339Nano),
		Tool: &ToolBlock{Name: strings.Fields(cmd)[0], Input: strings.TrimSpace(strings.TrimPrefix(cmd, strings.Fields(cmd)[0])), Output: out, Status: "done", StartMs: at.UnixMilli()}}
	rs.mu.Lock()
	if rs.s.ResumeSessionID != s.ResumeSessionID {
		rs.mu.Unlock()
		return // The command switched conversations.
	}
	rs.commands = append(rs.commands, b)
	if len(rs.commands) > 60 {
		rs.commands = rs.commands[len(rs.commands)-60:]
	}
	id := rs.s.ID
	rs.mu.Unlock()
	rs.e.bus.publish("transcript:complete", map[string]any{"sessionId": id})
}

// cancelledCommand is what a CLI prints when its menu is closed unchanged.
var cancelledCommand = regexp.MustCompile(`(?i)^(?:⎿\s*)?(?:Cancelled|Exited /\S+ command|Dismissed|.{0,40} dialog dismissed|Kept model as .*)$`)

// screenAddition returns the lines of after that were not on screen before,
// above the composer and without the echo of the command itself.
func screenAddition(before, after, cmd string) string {
	if after == "" {
		return ""
	}
	lines := strings.Split(strings.TrimRight(after, "\n "), "\n")
	// Cut the composer and footer: from the last rule above the bottom.
	end := len(lines)
	for i := len(lines) - 1; i >= 0 && i >= len(lines)-10; i-- {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "────") {
			end = i
		}
	}
	lines = lines[:end]
	seen := map[string]int{}
	for _, l := range strings.Split(before, "\n") {
		seen[strings.TrimRight(l, " ")]++
	}
	var out []string
	for _, l := range lines {
		k := strings.TrimRight(l, " ")
		if seen[k] > 0 {
			seen[k]--
			continue
		}
		t := strings.TrimSpace(k)
		if t == "" && len(out) == 0 {
			continue
		}
		if strings.Contains(t, cmd) && len(t) <= len(cmd)+4 {
			continue // the command echoed in history (> /usage)
		}
		if strings.HasPrefix(t, "────") {
			continue
		}
		out = append(out, k)
	}
	return strings.TrimSpace(dedent(strings.Join(out, "\n")))
}

// dedent removes the indentation every line shares.
func dedent(s string) string {
	lines := strings.Split(s, "\n")
	min := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " "))
		if min < 0 || n < min {
			min = n
		}
	}
	if min <= 0 {
		return s
	}
	for i, l := range lines {
		if len(l) >= min {
			lines[i] = l[min:]
		}
	}
	return strings.Join(lines, "\n")
}

// withCommands merges the screen-captured commands into a conversation, in
// time order.
func withCommands(blocks []Block, cmds []Block) []Block {
	if len(cmds) == 0 {
		return blocks
	}
	out := append(append([]Block(nil), blocks...), cmds...)
	sort.SliceStable(out, func(i, j int) bool {
		ti, tj := parseTime(out[i].Timestamp), parseTime(out[j].Timestamp)
		if ti == 0 || tj == 0 {
			return false
		}
		return ti < tj
	})
	turn := 0
	for i := range out {
		if out[i].Kind == "command" && out[i].Turn == 0 {
			out[i].Turn = turn
		}
		turn = out[i].Turn
	}
	return out
}
