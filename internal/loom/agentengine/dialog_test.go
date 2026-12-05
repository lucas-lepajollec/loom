package agentengine

import (
	"strings"
	"testing"
	"time"
)

// Frames copied from the real CLIs (Antigravity 1.5.22, Codex 0.172.0).
const agyRunFrame = `● Ran 2 commands (ls -la ×2) (ctrl+o to expand)

Command
────────────────────────────────────────

Requesting permission for:
   ls -la

Run this command?
> 1. Yes, run command
  2. Yes, and always allow in this conversation for commands that start with 'ls'
  3. Yes, and always allow for commands that start with 'ls' (Persist to settings.json)
  4. No, cancel

  ↑/↓ Navigate · tab Amend · ctrl+g edit/expand command
esc to cancel                                         Gemini 4 Neon · medium`

const codexPermFrame = `  Update Model Permissions
› 1. Ask for approval  Read and edit workspace files and run commands, with approval required for internet access or
                       edits outside the workspace
  2. Approve for me    Only ask for actions detected as potentially unsafe
  3. Full Access       Use with caution: Codex can edit files outside this workspace and access the internet without
                       approval
  4. Read Only         Read workspace files, with approval required for edits or internet access
  enter select · esc back`

const codexExecFrame = `  Would you like to run the following command?

  $ git push origin main

› 1. Yes, proceed (y)
  2. Yes, and don't ask again for this command (p)
  3. No, and tell Codex what to do differently (esc)

  Press enter to confirm or esc to cancel`

func TestScreenDialogs(t *testing.T) {
	opts := parseDialogOptions(agyRunFrame)
	if len(opts) != 4 || opts[0].Label != "Yes, run command" || opts[3].Label != "No, cancel" || opts[0].Hint != "" {
		t.Fatalf("antigravity options: %+v", opts)
	}
	if got := dialogSubject(agyRunFrame); got != "ls -la" {
		t.Fatalf("antigravity subject %q", got)
	}
	if got := dialogTitle(agyRunFrame); got != "Run this command?" {
		t.Fatalf("antigravity title %q", got)
	}
	opts = parseDialogOptions(codexPermFrame)
	if len(opts) != 4 || opts[0].Label != "Ask for approval" || opts[1].Hint != "Only ask for actions detected as potentially unsafe" {
		t.Fatalf("codex options: %+v", opts)
	}
	if opts[2].Hint != "Use with caution: Codex can edit files outside this workspace and access the internet without approval" {
		t.Fatalf("wrapped hint %q", opts[2].Hint)
	}
	if opts[3].Hint != "Read workspace files, with approval required for edits or internet access" {
		t.Fatalf("footer leaked into hint %q", opts[3].Hint)
	}
	opts = parseDialogOptions(codexExecFrame)
	if len(opts) != 3 || opts[0].Label != "Yes, proceed" || opts[2].Label != "No, and tell Codex what to do differently" {
		t.Fatalf("codex exec options: %+v", opts)
	}
	if got := dialogSubject(codexExecFrame); got != "git push origin main" {
		t.Fatalf("codex subject %q", got)
	}
	for _, id := range []string{"claude", "codex", "antigravity"} {
		if !profileFor(id).DigitAnswers {
			t.Fatalf("%s should take digit answers", id)
		}
	}
}

func TestOptionsHeading(t *testing.T) {
	if got := optionsHeading(codexPermFrame); got != "Update Model Permissions" {
		t.Fatalf("heading %q", got)
	}
}

const claudeModelFrame = `❯ /model
────────────────────────────────────────
  Select model
  Your pick is the default for new sessions. For other models, use --model.
    1.  Default (recommended)  Opus 5.5 · Best for everyday, complex tasks
  ❯ 2.  Opus 5.5 ✔             For complex work and everyday tasks
    3.  Sonnet 5.5             Most efficient for simpler tasks
    4.  Fable 5.2              For your toughest challenges
    5.  Haiku 5.5              Fastest for quick answers
    ▸   More models
  ◐ Medium effort (default) ←/→ to adjust
  s to use this session only · Enter to save · Esc to cancel`

func TestClaudePicker(t *testing.T) {
	p := profileFor("claude")
	found := false
	for _, re := range p.Dialogs {
		found = found || re.MatchString(claudeModelFrame)
	}
	if !found {
		t.Fatal("claude /model picker not detected")
	}
	opts := parseDialogOptions(claudeModelFrame)
	if len(opts) != 5 || opts[0].Label != "Default (recommended)" || opts[0].Hint != "Opus 5.5 · Best for everyday, complex tasks" || opts[1].Label != "Opus 5.5 ✔" {
		t.Fatalf("claude options %+v", opts)
	}
	if got := optionsHeading(claudeModelFrame); got != "Select model" {
		t.Fatalf("heading %q", got)
	}
	// A numbered list in an answer is not a dialog.
	answer := "Steps:\n1. Build\n2. Test\n3. Ship\n\n❯ \n? for shortcuts"
	for _, re := range p.Dialogs {
		if re.MatchString(answer) {
			t.Fatal("answer list taken for a dialog")
		}
	}
}

// Words of a dialog printed by a tool above the composer are history: only
// a dialog that replaced the composer waits for an answer.
func TestDialogWordsInHistory(t *testing.T) {
	rule := strings.Repeat("─", 60)
	cases := []struct {
		cli, frame string
		want       bool
	}{
		{"claude", "● Bash(grep profiles.go)\n  ⎿  Dialogs: Do you want to (?:proceed|allow)?\n     Trust this folder\n\n" + rule + "\n❯ \n" + rule + "\n  ⏵⏵ bypass permissions on", false},
		{"claude", " Bash command\n   ls -la\n Do you want to proceed?\n ❯ 1. Yes\n   2. Yes, and don't ask again\n   3. No (esc)\n", true},
		{"antigravity", "  Output: Run this command? matched in a file\n\n" + rule + "\n>\n" + rule + "\n? for shortcuts      auto · Gemini", false},
		{"antigravity", agyRunFrame, true},
		{"codex", "• Ran grep\n  └ Would you like to run the following command?\n\n› Ask Codex to do anything\n  ? for shortcuts", false},
		{"codex", codexExecFrame, true},
	}
	for i, c := range cases {
		p := profileFor(c.cli)
		got := false
		for _, re := range p.Dialogs {
			if loc := re.FindStringIndex(c.frame); loc != nil && !composerBelow(p, c.frame[loc[1]:]) {
				got = true
			}
		}
		if got != c.want {
			t.Fatalf("case %d (%s): dialog=%v, want %v", i, c.cli, got, c.want)
		}
	}
}

// A dialog first caught mid-draw has no options yet; once they appear the
// card must be answerable from Loom instead of staying terminal-only.
func TestDialogCaughtMidDrawBecomesAnswerable(t *testing.T) {
	e := newTestEngine(t)
	e.approval.raiseScreen(&Approval{SessionID: "s1", Kind: "permission", Message: "Allow calling this tool?", Source: "screen", AnswerInTerminal: true})
	e.approval.raiseScreen(&Approval{SessionID: "s1", Kind: "permission", Message: "Allow calling this tool?", Source: "screen",
		Options: []ApprovalOption{{N: 1, Label: "Yes, allow tool call"}, {N: 2, Label: "No, deny tool call"}}})
	it := e.approval.forSession("s1")
	if it == nil || it.AnswerInTerminal || len(it.Options) != 2 {
		t.Fatalf("approval = %+v", it)
	}
}

func TestDialogExcerptShowsTheDialog(t *testing.T) {
	head := strings.Repeat("prompt line\n", 30)
	screen := head + "MCP\n\nloom/loom_machine_run\n\nAllow calling this tool?\n> 1. Yes\n  2. No\n"
	got := dialogExcerpt(screen, strings.Index(screen, "Allow calling"))
	if strings.Count(got, "prompt line") > 4 || !strings.Contains(got, "loom/loom_machine_run") || !strings.HasSuffix(got, "2. No\n") {
		t.Fatalf("excerpt = %q", got)
	}
}

// A CLI takes a moment to clear a dialog Loom answered: the dialog still on
// screen must not come back as a new request (a second card, or one to
// answer in the terminal), while the next dialog must.
func TestAnsweredDialogIsNotRaisedAgain(t *testing.T) {
	e := newTestEngine(t)
	rs := newRuntimeSession(e, &Session{ID: "fixture", Status: "busy", Mode: "antigravity"})
	e.sessions["fixture"] = rs
	p := profileFor("antigravity")
	rs.detectDialog(p, agyRunFrame)
	if e.approval.forSession("fixture") == nil {
		t.Fatal("the dialog should be raised")
	}
	e.approval.answered("fixture")
	rs.detectDialog(p, agyRunFrame)
	if a := e.approval.forSession("fixture"); a != nil {
		t.Fatalf("the answered dialog came back: %+v", a)
	}
	// Past the grace period, the same dialog still on screen stays answered.
	rs.mu.Lock()
	rs.answeredAt = time.Now().Add(-time.Minute)
	rs.mu.Unlock()
	rs.detectDialog(p, agyRunFrame)
	if a := e.approval.forSession("fixture"); a != nil {
		t.Fatalf("the answered dialog came back later: %+v", a)
	}
	// Another dialog is a new request.
	rs.detectDialog(p, agyQuestion)
	if a := e.approval.forSession("fixture"); a == nil || a.Kind != "question" {
		t.Fatalf("the next dialog should be raised: %+v", a)
	}
	// Once the screen has no dialog, the same one asked again is new.
	e.approval.answered("fixture")
	rs.mu.Lock()
	rs.answeredAt = time.Time{}
	rs.mu.Unlock()
	rs.detectDialog(p, "────\n> \n────\n")
	rs.detectDialog(p, agyRunFrame)
	if e.approval.forSession("fixture") == nil {
		t.Fatal("a dialog asked again after leaving the screen should be raised")
	}
}
