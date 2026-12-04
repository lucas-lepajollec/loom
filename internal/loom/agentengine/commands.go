package agentengine

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SlashCommand is one entry of the composer's / menu.
type SlashCommand struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Group       string `json:"group"` // builtin | custom | skill | loom
	Args        string `json:"args,omitempty"`
	Source      string `json:"source,omitempty"`
	// Mode: send runs it at once; insert puts it in the composer to complete.
	Mode string `json:"mode"`
}

type builtin struct{ name, desc, args string }

// Built-in commands each CLI documents. One whose argument is required
// (<path>, a|b) is inserted in the composer to complete; one with nothing
// or an optional [argument] runs at once, as Enter does in the CLI.
var builtins = map[string][]builtin{
	"claude": {
		{"/help", "Show help and available commands", ""}, {"/clear", "Start a new conversation", ""},
		{"/compact", "Summarise the conversation to free context", "[instructions]"}, {"/model", "Choose the model", "[model]"},
		{"/effort", "Set reasoning effort", "[low|medium|high|xhigh|max]"}, {"/context", "Show context usage", ""},
		{"/usage", "Show plan usage limits", ""}, {"/cost", "Show token usage and cost", ""},
		{"/resume", "Resume an earlier conversation", ""}, {"/rewind", "Rewind the conversation or code", ""},
		{"/memory", "Edit CLAUDE.md memory files", ""}, {"/init", "Create a CLAUDE.md for this project", ""},
		{"/review", "Review a pull request", ""}, {"/security-review", "Security review of pending changes", ""},
		{"/permissions", "View or change tool permissions", ""}, {"/hooks", "Manage hooks", ""},
		{"/mcp", "Manage MCP servers", ""}, {"/agents", "Manage subagents", ""}, {"/plugin", "Manage plugins", ""},
		{"/add-dir", "Add a working directory", "<path>"}, {"/todos", "Show the task list", ""},
		{"/export", "Export the conversation", ""}, {"/status", "Show version, model and account", ""},
		{"/config", "Open settings", ""}, {"/doctor", "Check the installation", ""}, {"/bashes", "List background shells", ""},
		{"/output-style", "Change the output style", ""}, {"/statusline", "Configure the status line", ""},
		{"/release-notes", "Show release notes", ""}, {"/login", "Sign in", ""}, {"/logout", "Sign out", ""},
		{"/exit", "Quit Claude Code", ""},
	},
	"codex": {
		{"/model", "Choose the model and reasoning effort", ""}, {"/permissions", "Choose what Codex may do without asking", ""},
		{"/review", "Review the current changes", ""}, {"/new", "Start a new conversation", ""}, {"/resume", "Resume a saved conversation", ""},
		{"/fork", "Fork the conversation", ""}, {"/compact", "Summarise the conversation to free context", ""},
		{"/diff", "Show the git diff", ""}, {"/mention", "Mention a file", "<path>"}, {"/status", "Show session configuration and usage", ""},
		{"/init", "Create an AGENTS.md", ""}, {"/mcp", "List MCP tools", ""}, {"/plan", "Plan before acting", ""},
		{"/agent", "Switch the active agent thread", ""}, {"/feedback", "Send feedback", ""}, {"/logout", "Sign out", ""},
		{"/quit", "Quit Codex", ""},
	},
	"antigravity": {
		{"/help", "Show help", ""}, {"/model", "Choose the model", ""}, {"/effort", "Set reasoning effort", "[low|medium|high|xhigh|max]"},
		{"/mode", "Switch agent mode", "accept-edits|auto|plan"}, {"/clear", "Start a new conversation", ""},
		{"/compact", "Summarise the conversation", ""}, {"/resume", "Resume a conversation", ""}, {"/agents", "Choose an agent", ""},
		{"/skills", "List skills", ""}, {"/plugin", "Manage plugins", ""}, {"/hooks", "Show hooks", ""},
		{"/permissions", "View permission rules", ""}, {"/mcp", "Manage MCP servers", ""}, {"/config", "Open settings", ""},
		{"/btw", "Ask a side question", "<question>"}, {"/usage", "Show quota usage", ""}, {"/changelog", "Show release notes", ""},
		{"/exit", "Quit Antigravity", ""},
	},
	"opencode": {
		{"/agents", "Choose an agent", ""}, {"/auth", "Connect an integration", ""}, {"/automation", "Manage project automations", "[action]"},
		{"/btw", "Ask a side question", "<question>"}, {"/cd", "Change working directory", "[path]"}, {"/clear", "Start a new session", ""},
		{"/compact", "Compact the conversation", ""}, {"/connect", "Connect an integration", ""}, {"/continue", "Switch sessions", ""},
		{"/copy", "Copy the last assistant message", ""}, {"/debug", "Show debug information", ""}, {"/diff", "Open the diff viewer", ""},
		{"/editor", "Open the editor", ""}, {"/effort", "Choose a model variant", ""}, {"/exit", "Quit OpenCode", ""},
		{"/export", "Export the session", ""}, {"/fork", "Fork the session", ""}, {"/goal", "Set or manage an objective", "<objective|pause|resume|clear>"},
		{"/help", "Show help", ""}, {"/highlights", "Show release highlights", ""}, {"/init", "Set up AGENTS.md", ""},
		{"/login", "Connect an integration", ""}, {"/mcps", "Manage MCP servers", ""}, {"/models", "Choose a model", ""},
		{"/new", "Start a new session", ""}, {"/open", "Open a session or project", ""}, {"/pair", "Pair a device", ""},
		{"/plugins", "Manage plugins", ""}, {"/project", "Open a session or project", ""}, {"/projects", "Open a session or project", ""},
		{"/q", "Quit OpenCode", ""}, {"/quit", "Quit OpenCode", ""}, {"/reload", "Reload configuration", ""},
		{"/redo", "Restore an undone message", ""}, {"/rename", "Rename the session", ""}, {"/resume", "Switch sessions", ""}, {"/review", "Review changes", "[commit|branch|pr]"},
		{"/sessions", "Switch sessions", ""}, {"/settings", "Open settings", ""}, {"/skills", "Show skills", ""},
		{"/stats", "Show usage statistics", ""}, {"/status", "Show status", ""}, {"/terminal", "Open a terminal", ""},
		{"/themes", "Choose a theme", ""}, {"/thinking", "Choose a model variant", ""}, {"/timeline", "Jump to a message", ""},
		{"/undo", "Undo the previous message", ""}, {"/update", "Update OpenCode", ""}, {"/usage", "Show usage", ""},
		{"/variants", "Choose a model variant", ""}, {"/web", "Pair a device", ""}, {"/worktrees", "Manage worktrees", ""},
	},
	"pi": {
		{"/settings", "Open settings", ""}, {"/model", "Choose a model", "[provider/model]"}, {"/tree", "Navigate the session tree", ""},
		{"/thinking", "Choose a thinking level", "[level]"}, {"/scoped-models", "Configure model cycling", ""},
		{"/export", "Export the session", "[path]"}, {"/import", "Import a saved session", "<path>"},
		{"/share", "Share the session", ""}, {"/bug", "Prepare a bug report", "[description]"},
		{"/copy", "Copy the last assistant message", ""}, {"/name", "Show or set the session name", "[name]"},
		{"/session", "Show session information and usage", ""}, {"/changelog", "Show release notes", ""},
		{"/hotkeys", "Show keyboard shortcuts", ""}, {"/fork", "Fork from a previous message", ""},
		{"/clone", "Duplicate the session", ""}, {"/trust", "Set project trust", ""},
		{"/login", "Set up provider authentication", "[provider]"}, {"/logout", "Remove provider authentication", ""},
		{"/new", "Start a new session", ""}, {"/compact", "Compact the conversation", "[instructions]"},
		{"/resume", "Switch sessions", ""}, {"/reload", "Reload configuration and resources", ""}, {"/quit", "Quit Pi", ""},
		{"/mcp", "Manage MCP servers", ""}, {"/llama", "Manage the llama.cpp router", ""},
	},
}

// SlashCommands lists the commands of a session's CLI: built-ins, the
// user's and project's custom commands, and skills.
func (e *Engine) SlashCommands(id string) (map[string]any, error) {
	s, ok := e.Session(id)
	if !ok {
		return nil, errNotFound
	}
	home, _ := os.UserHomeDir()
	var out []SlashCommand
	for _, b := range builtins[s.Mode] {
		mode := "insert"
		if b.args == "" || strings.HasPrefix(b.args, "[") {
			mode = "send"
		}
		out = append(out, SlashCommand{Name: b.name, Description: b.desc, Args: b.args, Group: "builtin", Mode: mode})
	}
	switch s.Mode {
	case "claude":
		out = append(out, markdownCommands(filepath.Join(s.WorkingDir, ".claude", "commands"), "project")...)
		out = append(out, markdownCommands(filepath.Join(home, ".claude", "commands"), "user")...)
		out = append(out, skillCommands(filepath.Join(s.WorkingDir, ".claude", "skills"), "project")...)
		out = append(out, skillCommands(filepath.Join(home, ".claude", "skills"), "user")...)
	case "codex":
		for _, c := range markdownCommands(filepath.Join(codexHome(), "prompts"), "user") {
			c.Name = "/prompts:" + strings.TrimPrefix(c.Name, "/")
			out = append(out, c)
		}
		for _, c := range skillCommands(filepath.Join(codexHome(), "skills"), "user") {
			c.Name = "$" + strings.TrimPrefix(c.Name, "/")
			out = append(out, c)
		}
	case "antigravity":
		out = append(out, markdownCommands(filepath.Join(s.WorkingDir, ".agents", "workflows"), "project")...)
		out = append(out, markdownCommands(filepath.Join(home, ".gemini", "config", "workflows"), "user")...)
		out = append(out, skillCommands(filepath.Join(s.WorkingDir, ".agents", "skills"), "project")...)
		out = append(out, skillCommands(filepath.Join(home, ".gemini", "config", "skills"), "user")...)
	case "opencode":
		out = append(openCodeCommands(s.WorkingDir, home), out...)
	case "pi":
		rs := e.get(id)
		var trust *bool
		if rs != nil {
			rs.mu.Lock()
			trust = rs.piProjectTrusted
			rs.mu.Unlock()
		}
		out = append(out, piCommands(s.WorkingDir, home, trust)...)
	}
	seen := map[string]bool{}
	uniq := out[:0]
	for _, c := range out {
		if !seen[c.Name] {
			seen[c.Name] = true
			uniq = append(uniq, c)
		}
	}
	if uniq == nil {
		uniq = []SlashCommand{}
	}
	return map[string]any{"mode": s.Mode, "commands": uniq}, nil
}

func markdownCommands(dir, source string) []SlashCommand {
	return markdownCommandsIn(dir, source, ":", true)
}

func markdownCommandsIn(dir, source, separator string, nested bool) []SlashCommand {
	var out []SlashCommand
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != dir && !nested {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".md") {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		name := strings.TrimSuffix(filepath.ToSlash(rel), ".md")
		name = strings.ReplaceAll(name, "/", separator)
		desc, args := frontMatter(p)
		if separator == "/" && args == "" {
			if raw, err := readHead(p, 8<<10); err == nil && openCodeArgument.Match(raw) {
				args = "[arguments]"
			}
		}
		mode := "send"
		if args != "" {
			mode = "insert"
		}
		out = append(out, SlashCommand{Name: "/" + name, Description: desc, Args: args, Group: "custom", Source: source, Mode: mode})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func skillCommands(dir, source string) []SlashCommand {
	var out []SlashCommand
	ents, _ := os.ReadDir(dir)
	for _, en := range ents {
		p := filepath.Join(dir, en.Name(), "SKILL.md")
		if _, err := os.Stat(p); err != nil {
			continue
		}
		desc, _ := frontMatter(p)
		out = append(out, SlashCommand{Name: "/" + en.Name(), Description: desc, Group: "skill", Source: source, Mode: "insert"})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// frontMatter reads description and argument-hint from a Markdown header.
func frontMatter(p string) (string, string) {
	desc, args, _ := commandMetadata(p)
	return desc, args
}

func commandMetadata(p string) (desc, args, name string) {
	b, err := readHead(p, 8<<10)
	if err != nil {
		return "", "", ""
	}
	s := string(b)
	if !strings.HasPrefix(s, "---") {
		for _, l := range strings.Split(s, "\n") {
			if l = strings.TrimSpace(strings.TrimLeft(l, "# ")); l != "" {
				return clip(l, 140), "", ""
			}
		}
		return "", "", ""
	}
	end := strings.Index(s[3:], "\n---")
	if end < 0 {
		return "", "", ""
	}
	for _, l := range strings.Split(s[3:3+end], "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch strings.TrimSpace(k) {
		case "description":
			desc = v
		case "argument-hint":
			args = v
		case "name":
			name = v
		}
	}
	return clip(desc, 160), args, name
}

//go:embed compatibility.json
var compatibilityJSON []byte

// Compatibility compares the installed CLIs with the versions this build of
// Loom was verified against.
func (e *Engine) Compatibility() map[string]any {
	var base struct {
		Verified map[string]struct {
			Version  string `json:"version"`
			Verified string `json:"verified"`
		} `json:"verified"`
	}
	_ = json.Unmarshal(compatibilityJSON, &base)
	var out []map[string]any
	for _, p := range profiles {
		id := p.ID
		if _, ok := base.Verified[id]; !ok {
			continue
		}
		installed := versionOf(p)
		v := base.Verified[id]
		state := "verified"
		switch {
		case installed == "":
			state = "missing"
		case v.Version == "":
			state = "unverified"
		case compareVersions(installed, v.Version) > 0:
			state = "newer"
		case compareVersions(installed, v.Version) < 0:
			state = "older"
		}
		out = append(out, map[string]any{"cli": id, "installed": installed, "verified": v.Version, "verifiedOn": v.Verified, "state": state})
	}
	return map[string]any{"clis": out}
}

func compareVersions(a, b string) int {
	pa, pb := strings.FieldsFunc(a, func(r rune) bool { return r == '.' || r == '-' }), strings.FieldsFunc(b, func(r rune) bool { return r == '.' || r == '-' })
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = atoiSafe(pa[i])
		}
		if i < len(pb) {
			y = atoiSafe(pb[i])
		}
		if x != y {
			if x > y {
				return 1
			}
			return -1
		}
	}
	return 0
}

func atoiSafe(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}
