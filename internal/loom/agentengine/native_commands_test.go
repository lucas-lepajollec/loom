package agentengine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeCommandDiscovery(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(home, ".pi", "agent"))
	write := func(root, path, body string) {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(home, ".config/opencode/command/team/check.md", "Fallback")
	write(project, ".opencode/commands/team/check.md", "---\ndescription: Check current files\n---\nCheck $ARGUMENTS\n")
	write(project, "opencode.jsonc", `{
	  // Keep the literal URL while parsing JSONC.
	  "commands": {"report": {"template":"Open https://example.invalid", "description":"Local report",},},
	}`)
	commands := openCodeCommands(project, home)
	if len(commands) != 3 || commands[0].Name != "/report" || commands[0].Mode != "send" ||
		commands[1].Name != "/team/check" || commands[1].Mode != "insert" || commands[1].Source != "project" {
		t.Fatalf("OpenCode discovery: %+v", commands)
	}
	write(project, ".pi/prompts/check.md", "---\ndescription: Check files\n---\nReview $1")
	write(home, ".pi/agent/prompts/report.md", "Local report")
	write(home, ".agents/skills/team/check/SKILL.md", "---\nname: audit-files\ndescription: Audit files\n---\nInspect source")
	got := map[string]string{}
	for _, c := range piCommands(project, home, nil) {
		got[c.Name] = c.Mode
	}
	if got["/check"] != "insert" || got["/report"] != "send" || got["/skill:audit-files"] != "insert" {
		t.Fatalf("Pi discovery: %v", got)
	}
	denied := false
	for _, c := range piCommands(project, home, &denied) {
		if c.Source == "project" {
			t.Fatalf("discovered a project resource after refusing trust: %+v", c)
		}
	}
}
