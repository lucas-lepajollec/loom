package agentengine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Profile describes how one native CLI is launched and observed. Values are
// data, so a CLI update that renames a flag or a marker is a one-line change
// recorded in compatibility.json.
type Profile struct {
	ID         string
	Label      string
	ShortBadge string
	Kind       string // agent | shell
	Binary     string
	Install    string
	// Transcript is where the conversation is read: claude-jsonl, codex-rollout,
	// antigravity-db, opencode-db, pi-jsonl or screen.
	Transcript string
	// Hooks: the CLI reports its lifecycle to Loom (claude).
	Hooks bool
	// WorkingLine matches the visible frame while the CLI is working.
	WorkingLine *regexp.Regexp
	// PromptMarker matches the composer row when the CLI waits for input.
	PromptMarker *regexp.Regexp
	// Resume: exact (by id), latest (continue in folder) or none.
	Resume      string
	ModelFlag   bool
	EffortFlag  bool
	Efforts     []string
	ConfigKey   string // body key of the CLI's own options (codexConfig…)
	ContinueArg []string
	ResumeFlag  string
	EffortArg   string
	// NativePickers names the CLI commands behind Conversation controls.
	NativePickers map[string]nativePicker
	ActiveTools   bool
	Edits         bool
	Interrupt     bool
	InterruptEcho *regexp.Regexp
	ScreenAnswers bool
	CaptureSlash  bool
	// Dialogs read off the screen while the CLI waits for an answer.
	Dialogs []*regexp.Regexp
	// DigitAnswers: typing an option's number picks it in the CLI's dialogs.
	DigitAnswers bool
	// PageKeys: wheel is turned into PageUp/PageDown (full-screen transcript).
	PageKeys bool
	// Trust is the workspace-trust dialog shown on first launch in a folder;
	// TrustYes is the text of the option that accepts it.
	Trust    *regexp.Regexp
	TrustYes string
}

// LaunchOptions are the per-session values a profile renders into argv.
type LaunchOptions struct {
	SessionID      string
	Model          string
	Effort         string
	ResumeID       string
	Continue       bool
	Name           string
	BypassApproval bool
	ClaudeMode     string
	Settings       string // claude --settings JSON
}

var profiles = []*Profile{
	{
		ID: "claude", Label: "Claude Code", ShortBadge: "CC", Kind: "agent", Binary: "claude",
		DigitAnswers: true,
		Install:      "npm install -g @anthropic-ai/claude-code",
		Transcript:   "claude-jsonl",
		Hooks:        true,
		WorkingLine:  regexp.MustCompile(`…\s*\((?:\d+h\s+)?(?:\d+m\s+)?\d+s\b|esc to interrupt`),
		PromptMarker: regexp.MustCompile(`(?m)^\s*❯`),
		Resume:       "exact", ModelFlag: true, EffortFlag: true,
		Efforts:     []string{"low", "medium", "high", "xhigh", "max"},
		ActiveTools: true, Edits: true, Interrupt: true,
		Dialogs: []*regexp.Regexp{
			regexp.MustCompile(`Do you want to (?:proceed|make this edit|create|allow)[^\n]*\?`),
			regexp.MustCompile(`(?i)trust (?:the files in )?this folder`),
			// Pickers opened by a / command: /model, /permissions, /config…
			regexp.MustCompile(`(?m)^\s*(?:❯\s*)?1\.\s+\S.*\n(?:.*\n){0,12}?.*(?:Enter to (?:confirm|save|select|continue)|Esc to (?:cancel|exit|go back))`),
		},
		PageKeys: true,
		Trust:    regexp.MustCompile(`(?i)trust this folder|Do you trust the files`), TrustYes: "Yes",
	},
	{
		ID: "codex", Label: "Codex", ShortBadge: "CX", Kind: "agent", Binary: "codex",
		DigitAnswers: true,
		Install:      "npm install -g @openai/codex",
		Transcript:   "codex-rollout",
		WorkingLine:  regexp.MustCompile(`[Ee]sc to interrupt`),
		PromptMarker: regexp.MustCompile(`(?m)^\s*›`),
		Resume:       "exact", ModelFlag: true, EffortFlag: true, ConfigKey: "codexConfig",
		Efforts:     []string{"low", "medium", "high", "xhigh"},
		ActiveTools: true, Edits: true, Interrupt: true, CaptureSlash: true,
		Dialogs: []*regexp.Regexp{
			// Pickers and questions: the cursor can sit on any option.
			regexp.MustCompile(`(?m)^\s*(?:› )?1\. \S.*\n(?:.*\n){0,14}?.*(?:enter (?:to )?(?:select|confirm|continue|submit|default)|esc (?:to )?(?:cancel|back|skip))`),
			regexp.MustCompile(`(?m)^\s*Question \d+/\d+ \(`),
			regexp.MustCompile(`Would you like to (?:run|make|allow)[^\n]*\?`),
			regexp.MustCompile(`(?i)Do you trust the contents of this directory|Trust this folder\?`),
			regexp.MustCompile(`(?i)allow .* to (?:run|access)`),
		},
		Trust: regexp.MustCompile(`(?i)Trust this folder\?|Do you trust the contents of this directory`), TrustYes: "Trust",
	},
	{
		ID: "antigravity", Label: "Antigravity", ShortBadge: "AG", Kind: "agent", Binary: "agy",
		DigitAnswers: true,
		Install:      "curl -fsSL https://antigravity.google/cli/install.sh | bash",
		Transcript:   "antigravity-db",
		Hooks:        false,
		// The spinner line also carries step counts and long status text;
		// the footer reads "esc to cancel" for the whole turn.
		WorkingLine:  regexp.MustCompile(`(?m)^[⠀-⣿]  [A-Z][A-Za-z ]{2,30}(?:\.\.\.|…)|esc to cancel`),
		PromptMarker: regexp.MustCompile(`(?m)^\s*[>❯›]\s`),
		Resume:       "exact", ModelFlag: true, EffortFlag: true, ConfigKey: "antigravityConfig",
		Efforts:     []string{"low", "medium", "high", "xhigh", "max"},
		ActiveTools: true, Interrupt: true, CaptureSlash: true,
		Dialogs: []*regexp.Regexp{
			regexp.MustCompile(`(?i)Run this command\?|Allow access to this URL\?|Allow calling this tool\?|Allow (?:editing|writing)`),
			// Questions and menus: numbered or a plain list with a cursor.
			regexp.MustCompile(`(?m)^Question \d+/\d+:`),
			regexp.MustCompile(`↑/↓ Navigate`),
			regexp.MustCompile(`(?i)Do you trust (?:the files in )?this (?:folder|workspace)`),
		},
		Trust: regexp.MustCompile(`(?i)Do you trust (?:the files in )?this (?:folder|workspace)|Trust this (?:folder|workspace)`), TrustYes: "Yes",
	},
	{
		ID: "opencode", Label: "OpenCode", ShortBadge: "OC", Kind: "agent", Binary: "opencode",
		Install:      "npm install -g opencode-ai",
		Transcript:   "opencode-db",
		WorkingLine:  regexp.MustCompile(`(?i)esc (?:again to |to )?interrupt|working…|⬝⬝`),
		PromptMarker: regexp.MustCompile(`(?m)^\s*[┃>]`),
		Resume:       "exact", ConfigKey: "openCodeConfig",
		ContinueArg: []string{"--continue"}, ResumeFlag: "--session",
		NativePickers: openCodePickers, ScreenAnswers: true, CaptureSlash: true,
		ActiveTools: true, Edits: true, Interrupt: true,
		InterruptEcho: regexp.MustCompile(`esc again to interrupt`),
	},
	{
		ID: "gemini", Label: "Gemini CLI", ShortBadge: "GE", Kind: "agent", Binary: "gemini",
		Install:      "npm install -g @google/gemini-cli",
		Transcript:   "screen",
		WorkingLine:  regexp.MustCompile(`(?m)^[⠀-⣿] .*\(esc to cancel`),
		PromptMarker: regexp.MustCompile(`(?m)^\s*>\s`),
		Resume:       "none", ModelFlag: true, ConfigKey: "geminiConfig",
	},
	{
		ID: "pi", Label: "Pi", ShortBadge: "PI", Kind: "agent", Binary: "pi",
		Install:     "npm install -g @mariozechner/pi-coding-agent",
		Transcript:  "pi-jsonl",
		WorkingLine: regexp.MustCompile(`(?im)^─+ [⠀-⣿] (?:Working|Retrying)\b|working(?:\.\.\.|…)|esc(?:ape)? to (?:interrupt|abort|cancel)`),
		Resume:      "exact", ModelFlag: true, EffortFlag: true, ConfigKey: "piConfig",
		ContinueArg: []string{"--continue"}, ResumeFlag: "--session", EffortArg: "--thinking",
		Efforts:       []string{"off", "minimal", "low", "medium", "high", "xhigh"},
		NativePickers: piPickers, ScreenAnswers: true,
		ActiveTools: true, Edits: true, Interrupt: true, CaptureSlash: true,
		PromptMarker: piFooterRe,
	},
	{
		ID: "grok", Label: "Grok", ShortBadge: "GK", Kind: "agent", Binary: "grok",
		Transcript: "screen", Resume: "latest", ModelFlag: true, ConfigKey: "grokConfig",
		WorkingLine: regexp.MustCompile(`(?i)esc to interrupt`), ContinueArg: []string{"--continue"},
	},
	{
		ID: "copilot", Label: "GitHub Copilot", ShortBadge: "GH", Kind: "agent", Binary: "copilot",
		Install:    "npm install -g @github/copilot",
		Transcript: "screen", Resume: "latest", ModelFlag: true, ConfigKey: "copilotConfig",
		WorkingLine: regexp.MustCompile(`(?i)esc to (?:interrupt|cancel)`), ContinueArg: []string{"--continue"},
	},
	{
		ID: "deepseek", Label: "DeepSeek", ShortBadge: "DS", Kind: "agent", Binary: "dsh",
		Transcript: "screen", Resume: "latest", ConfigKey: "deepSeekConfig",
		WorkingLine: regexp.MustCompile(`(?i)esc to interrupt`), ContinueArg: []string{"--continue"},
	},
	{
		ID: "omp", Label: "Oh My Pi", ShortBadge: "OM", Kind: "agent", Binary: "omp",
		Transcript: "screen", Resume: "latest", ModelFlag: true, ConfigKey: "ompConfig",
		WorkingLine: regexp.MustCompile(`(?i)working\.\.\.|esc to (?:interrupt|abort)`), ContinueArg: []string{"--continue"},
	},
	{
		ID: "shell", Label: "Shell", ShortBadge: "SH", Kind: "shell", Transcript: "none", Resume: "none",
	},
}

func profileFor(mode string) *Profile {
	for _, p := range profiles {
		if p.ID == mode {
			return p
		}
	}
	return nil
}

// Argv renders the command that runs inside the pane.
func (p *Profile) Argv(bin string, o LaunchOptions) []string {
	argv := []string{bin}
	switch p.ID {
	case "claude":
		switch o.ClaudeMode {
		case "auto":
			argv = append(argv, "--permission-mode", "auto")
		case "default", "normal":
		default:
			argv = append(argv, "--dangerously-skip-permissions")
		}
		if o.ResumeID != "" {
			argv = append(argv, "--resume", o.ResumeID)
		} else {
			argv = append(argv, "--session-id", o.SessionID)
		}
		if o.Model != "" {
			argv = append(argv, "--model", o.Model)
		}
		if o.Effort != "" {
			argv = append(argv, "--effort", o.Effort)
		}
		if o.Settings != "" {
			argv = append(argv, "--settings", o.Settings)
		}
		if o.Name != "" {
			argv = append(argv, "--name", o.Name)
		}
	case "codex":
		if codexNoDaemon(bin) {
			argv = append(argv, "--no-daemon")
		}
		// Updates are Loom's maintenance task, not a dialog blocking a pane.
		argv = append(argv, "--config", "check_for_update_on_startup=false")
		if o.BypassApproval {
			argv = append(argv, "--dangerously-bypass-approvals-and-sandbox")
		}
		if o.Model != "" {
			argv = append(argv, "--model", o.Model)
		}
		if o.Effort != "" {
			argv = append(argv, "--config", "model_reasoning_effort="+o.Effort)
		}
		if o.ResumeID != "" {
			argv = append(argv, "resume", o.ResumeID)
		} else if o.Continue {
			argv = append(argv, "resume", "--last")
		}
	case "antigravity":
		if o.BypassApproval {
			argv = append(argv, "--dangerously-skip-permissions")
		}
		if o.Model != "" {
			argv = append(argv, "--model", o.Model)
		}
		if o.Effort != "" {
			argv = append(argv, "--effort", o.Effort)
		}
		if o.ResumeID != "" {
			argv = append(argv, "--conversation", o.ResumeID)
		} else if o.Continue {
			argv = append(argv, "--continue")
		}
	case "shell":
		return nil
	default:
		if o.Model != "" && p.ModelFlag {
			argv = append(argv, "--model", o.Model)
		}
		if o.Effort != "" && p.EffortArg != "" {
			argv = append(argv, p.EffortArg, o.Effort)
		}
		if o.ResumeID != "" && p.ResumeFlag != "" {
			argv = append(argv, p.ResumeFlag, o.ResumeID)
		} else if o.Continue && len(p.ContinueArg) > 0 {
			argv = append(argv, p.ContinueArg...)
		}
	}
	return argv
}

var noDaemonCache sync.Map

// Codex 0.162 runs tool commands through a shared background daemon started
// with the first client's environment; --no-daemon keeps each pane's own.
func codexNoDaemon(bin string) bool {
	if v, ok := noDaemonCache.Load(bin); ok {
		return v.(bool)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, bin, "--help").CombinedOutput()
	ok := strings.Contains(string(out), "--no-daemon")
	noDaemonCache.Store(bin, ok)
	return ok
}

// lookCLI resolves a CLI binary on PATH plus the usual user install folders,
// which a system service's PATH lacks.
func lookCLI(name string) string {
	if name == "" {
		return ""
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, dir := range []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, ".bun", "bin"),
		filepath.Join(home, "bin"),
		filepath.Join(home, ".cargo", "bin"),
		filepath.Join(home, "go", "bin"),
		filepath.Join(home, ".opencode", "bin"),
		"/usr/local/bin", "/opt/homebrew/bin", "/usr/bin",
	} {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// extendedPath is the PATH given to panes: the service PATH plus user folders.
func extendedPath() string {
	home, _ := os.UserHomeDir()
	parts := []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".npm-global", "bin"), filepath.Join(home, ".bun", "bin"), filepath.Join(home, ".cargo", "bin"), filepath.Join(home, "go", "bin"), "/usr/local/bin", "/opt/homebrew/bin"}
	seen := map[string]bool{}
	var out []string
	for _, p := range append(parts, filepath.SplitList(os.Getenv("PATH"))...) {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, p := range []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		if !seen[p] {
			out = append(out, p)
		}
	}
	return strings.Join(out, string(os.PathListSeparator))
}

type cliVersion struct {
	at      time.Time
	version string
}

var versionCache sync.Map

// versionOf asks the CLI for its version, cached for ten minutes.
func versionOf(p *Profile) string {
	if p.Binary == "" {
		return ""
	}
	if v, ok := versionCache.Load(p.ID); ok && time.Since(v.(cliVersion).at) < 10*time.Minute {
		return v.(cliVersion).version
	}
	bin := lookCLI(p.Binary)
	if bin == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version")
	cmd.Env = append(os.Environ(), "PATH="+extendedPath(), "NO_COLOR=1")
	out, _ := cmd.CombinedOutput()
	v := versionRe.FindString(string(out))
	versionCache.Store(p.ID, cliVersion{at: time.Now(), version: v})
	return v
}

var versionRe = regexp.MustCompile(`\d+\.\d+\.\d+(?:[-.][0-9A-Za-z.]+)?`)
var nativeSessionID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)
