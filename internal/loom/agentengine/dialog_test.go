package agentengine

import "testing"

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
