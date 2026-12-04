package agentengine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

func piAgentDir(home string) string {
	return firstNonEmpty(os.Getenv("PI_CODING_AGENT_DIR"), filepath.Join(home, ".pi", "agent"))
}

func piCommands(dir, home string, trust *bool) []SlashCommand {
	agentDir := piAgentDir(home)
	project := filepath.Join(dir, ".pi")
	var globalSettings, projectSettings struct {
		EnableSkills *bool  `json:"enableSkillCommands"`
		Trust        string `json:"defaultProjectTrust"`
	}
	readCLIConfig(filepath.Join(agentDir, "settings.json"), &globalSettings)
	if trust == nil {
		var saved map[string]*bool
		readCLIConfig(filepath.Join(agentDir, "trust.json"), &saved)
		root := dir
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			root = real
		}
		for ; root != ""; root = parentDir(root) {
			if trust = saved[root]; trust != nil {
				break
			}
		}
	}
	projectEnabled := (trust != nil && *trust) || (trust == nil && globalSettings.Trust != "never")
	skills := globalSettings.EnableSkills
	if projectEnabled {
		readCLIConfig(filepath.Join(project, "settings.json"), &projectSettings)
		if projectSettings.EnableSkills != nil {
			skills = projectSettings.EnableSkills
		}
	}
	var out []SlashCommand
	if projectEnabled {
		out = append(out, markdownCommandsIn(filepath.Join(project, "prompts"), "project", "/", false)...)
	}
	out = append(out, markdownCommandsIn(filepath.Join(agentDir, "prompts"), "user", "/", false)...)
	if skills != nil && !*skills {
		return out
	}
	if projectEnabled {
		out = append(out, piSkillCommands(filepath.Join(project, "skills"), "project")...)
		for root := dir; root != ""; root = parentDir(root) {
			if filepath.Clean(root) != filepath.Clean(home) {
				out = append(out, piSkillCommands(filepath.Join(root, ".agents", "skills"), "project")...)
			}
		}
	}
	out = append(out, piSkillCommands(filepath.Join(agentDir, "skills"), "user")...)
	return append(out, piSkillCommands(filepath.Join(home, ".agents", "skills"), "user")...)
}

func readCLIConfig(path string, value any) {
	if data, err := readHead(path, 256<<10); err == nil {
		_ = json.Unmarshal(data, value)
	}
}

func piSkillCommands(dir, source string) []SlashCommand {
	var out []SlashCommand
	_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path != dir && entry.IsDir() && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if entry.IsDir() {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if info, err := os.Stat(filepath.Join(path, "SKILL.md")); err == nil && info.Mode().IsRegular() {
				path = filepath.Join(path, "SKILL.md")
			}
		}
		if filepath.Base(path) != "SKILL.md" && (filepath.Dir(path) != dir || filepath.Ext(path) != ".md") {
			return nil
		}
		desc, _, name := commandMetadata(path)
		if name == "" {
			name = strings.TrimSuffix(filepath.Base(path), ".md")
			if name == "SKILL" {
				name = filepath.Base(filepath.Dir(path))
			}
		}
		out = append(out, SlashCommand{Name: "/skill:" + name, Description: desc, Group: "skill", Source: source, Mode: "insert"})
		return nil
	})
	return out
}

func parentDir(dir string) string {
	parent := filepath.Dir(dir)
	if parent == dir || parent == "." {
		return ""
	}
	return parent
}

func openCodeCommands(dir, home string) []SlashCommand {
	var out []SlashCommand
	// Read nearest sources first so the shared command deduplicator keeps
	// the same command a project would use in OpenCode.
	add := func(root, source string) {
		for _, name := range []string{"opencode.jsonc", "opencode.json", "config.json"} {
			out = append(out, openCodeConfigCommands(filepath.Join(root, name), source)...)
		}
		for _, name := range []string{"commands", "command"} {
			out = append(out, markdownCommandsIn(filepath.Join(root, name), source, "/", true)...)
		}
	}
	if path := os.Getenv("OPENCODE_CONFIG"); path != "" {
		out = append(out, openCodeConfigCommands(path, "user")...)
	}
	if path := os.Getenv("OPENCODE_CONFIG_DIR"); path != "" {
		add(path, "user")
	}
	for root := dir; root != ""; root = parentDir(root) {
		add(filepath.Join(root, ".opencode"), "project")
		for _, name := range []string{"opencode.jsonc", "opencode.json"} {
			out = append(out, openCodeConfigCommands(filepath.Join(root, name), "project")...)
		}
		if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
			break
		}
	}
	xdg := firstNonEmpty(os.Getenv("XDG_CONFIG_HOME"), filepath.Join(home, ".config"))
	add(filepath.Join(xdg, "opencode"), "user")
	slices.SortStableFunc(out, func(a, b SlashCommand) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Match strings before comments so a literal URL or slash command survives.
var jsoncToken = regexp.MustCompile(`"([^"\\]|\\.)*"|//[^\r\n]*|(?s:/\*.*?\*/)`)
var jsoncTrailing = regexp.MustCompile(`"([^"\\]|\\.)*"|,\s*[}\]]`)
var openCodeArgument = regexp.MustCompile(`\$ARGUMENTS\b|\$[1-9][0-9]*`)

func openCodeConfigCommands(path, source string) []SlashCommand {
	raw, err := readHead(path, 1<<20)
	if err != nil {
		return nil
	}
	raw = jsoncToken.ReplaceAllFunc(raw, func(token []byte) []byte {
		if token[0] == '/' {
			return []byte(" ")
		}
		return token
	})
	raw = jsoncTrailing.ReplaceAllFunc(raw, func(token []byte) []byte {
		if token[0] == ',' {
			return token[1:]
		}
		return token
	})
	type command struct {
		Template    *string `json:"template"`
		Description string  `json:"description"`
	}
	var config struct {
		Commands map[string]command `json:"commands"`
		Legacy   map[string]command `json:"command"`
	}
	if json.Unmarshal(raw, &config) != nil {
		return nil
	}
	var out []SlashCommand
	for _, commands := range []map[string]command{config.Commands, config.Legacy} {
		for name, c := range commands {
			if c.Template == nil || name == "" || strings.ContainsAny(name, " \t\r\n") {
				continue
			}
			entry := SlashCommand{Name: "/" + name, Description: clip(c.Description, 140), Group: "custom", Source: source, Mode: "send"}
			if openCodeArgument.MatchString(*c.Template) {
				entry.Args, entry.Mode = "[arguments]", "insert"
			}
			out = append(out, entry)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
