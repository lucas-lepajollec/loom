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
	var out []SlashCommand
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		name := strings.TrimSuffix(filepath.ToSlash(rel), ".md")
		name = strings.ReplaceAll(name, "/", ":")
		desc, args := frontMatter(p)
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
	b, err := readHead(p, 8<<10)
	if err != nil {
		return "", ""
	}
	s := string(b)
	if !strings.HasPrefix(s, "---") {
		for _, l := range strings.Split(s, "\n") {
			if l = strings.TrimSpace(strings.TrimLeft(l, "# ")); l != "" {
				return clip(l, 140), ""
			}
		}
		return "", ""
	}
	end := strings.Index(s[3:], "\n---")
	if end < 0 {
		return "", ""
	}
	var desc, args string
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
		}
	}
	return clip(desc, 160), args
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
	for _, id := range []string{"claude", "codex", "antigravity"} {
		p := profileFor(id)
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
