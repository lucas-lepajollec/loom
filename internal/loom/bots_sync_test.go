package loom

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const hermesConfigFixture = `model:
  default: gpt-6.2-sol
mcp_servers:
  proxmox:
    command: proxmox-mcp
  loom:
    url: http://192.168.0.210:2510/mcp/loom
    headers:
      Authorization: Bearer shared
    timeout: 600
webapp:
  enabled: true
`

func mcpServers(t *testing.T, raw []byte) map[string]map[string]any {
	t.Helper()
	var c struct {
		MCP   map[string]map[string]any `yaml:"mcp_servers"`
		Model map[string]string         `yaml:"model"`
	}
	if err := yaml.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if c.Model["default"] != "gpt-6.2-sol" {
		t.Fatalf("other settings were lost:\n%s", raw)
	}
	return c.MCP
}

func TestHermesLoomLink(t *testing.T) {
	// The bot's own key replaces the shared one in the same entry.
	out, err := setHermesLoomLink([]byte(hermesConfigFixture), "http://10.0.0.2:2510/mcp/loom", "lm_bot_abc", "")
	if err != nil {
		t.Fatal(err)
	}
	s := mcpServers(t, out)
	if s["loom"]["url"] != "http://10.0.0.2:2510/mcp/loom" || s["loom"]["headers"].(map[string]any)["Authorization"] != "Bearer lm_bot_abc" || s["proxmox"]["command"] != "proxmox-mcp" {
		t.Fatalf("servers = %v", s)
	}
	if !strings.Contains(string(out), "webapp:") {
		t.Fatal("the rest of the file must stay")
	}
	// Unlinking removes only the entry carrying this bot's key.
	gone, _ := setHermesLoomLink(out, "", "", hashWebKey("lm_bot_abc"))
	if _, ok := mcpServers(t, gone)["loom"]; ok {
		t.Fatal("the bot's own entry should be removed")
	}
	kept, _ := setHermesLoomLink([]byte(hermesConfigFixture), "", "", hashWebKey("lm_bot_abc"))
	if _, ok := mcpServers(t, kept)["loom"]; !ok {
		t.Fatal("an entry the person wrote with the shared key must stay")
	}
	// No mcp_servers yet.
	fresh, _ := setHermesLoomLink([]byte("model:\n  default: gpt-6.2-sol\n"), "http://h/mcp/loom", "lm_bot_x", "")
	if mcpServers(t, fresh)["loom"]["url"] != "http://h/mcp/loom" {
		t.Fatalf("fresh = %s", fresh)
	}
}

func TestHermesConnections(t *testing.T) {
	add := map[string]MCPServerConfig{
		"ha": {URL: "http://ha/mcp", Headers: map[string]string{"Authorization": "Bearer t"}},
		"fs": {Command: "npx", Args: []string{"-y", "fs"}, Env: map[string]string{"ROOT": "/"}},
	}
	out, err := setHermesConnections([]byte(hermesConfigFixture), add, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := mcpServers(t, out)
	if s["loom-ha"]["url"] != "http://ha/mcp" || s["loom-fs"]["command"] != "npx" || s["loom"] == nil {
		t.Fatalf("servers = %v", s)
	}
	out, _ = setHermesConnections(out, nil, []string{"ha"})
	s = mcpServers(t, out)
	if s["loom-ha"] != nil || s["loom-fs"] == nil || s["proxmox"] == nil {
		t.Fatalf("after removal = %v", s)
	}
}

func TestBotToolAreas(t *testing.T) {
	for name, want := range map[string]string{
		"brain_write": "brain", "read_skill": "brain", "memory_write": "memory", "remember": "memory",
		"loom_machine_run": "machines", "loom_subagent_spawn": "agents", "loom_board_post": "agents",
		"loom_mcp_call": "connections", "home-assistant__turn_on": "connections", "loom_overview": "",
	} {
		if got, _ := botToolArea(name); got != want {
			t.Errorf("%s: area %q, want %q", name, got, want)
		}
	}
	if _, read := botToolArea("brain_search"); !read {
		t.Error("brain_search only reads")
	}
	if _, read := botToolArea("brain_write"); read {
		t.Error("brain_write writes")
	}
}

func TestBotKeyAndAccess(t *testing.T) {
	testHome(t)
	srv := fakeHermes(t)
	b, err := saveBot(context.Background(), botSaveRequest{Bot: Bot{Kind: "hermes", Name: "Hermes", URL: srv.URL}, Key: "k1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := updateBotSync(b.ID, func(s *botSync) {
		s.TokenHash = hashWebKey("lm_bot_secret")
		s.Access["brain"], s.Access["machines"] = "read", "off"
	}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/mcp/loom", nil)
	r.Header.Set("Authorization", "Bearer lm_bot_secret")
	got, ok := lookupBotBearer(r)
	if !ok || got.ID != b.ID {
		t.Fatal("the bot's key should find the bot")
	}
	r.Header.Set("Authorization", "Bearer lm_bot_other")
	if _, ok := lookupBotBearer(r); ok {
		t.Fatal("another key must not")
	}
	ctx := context.Background()
	if authorizeBotTool(ctx, b, "brain_search", nil) != nil {
		t.Error("reading the brain is allowed")
	}
	if authorizeBotTool(ctx, b, "brain_write", nil) == nil {
		t.Error("writing to a read-only brain must be refused")
	}
	if authorizeBotTool(ctx, b, "loom_machines", nil) == nil {
		t.Error("machines are off")
	}
	if authorizeBotTool(ctx, b, "memory_write", nil) != nil {
		t.Error("memory is full by default")
	}
	// Removing the bot revokes its key.
	if err := deleteBot(b.ID); err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer lm_bot_secret")
	if _, ok := lookupBotBearer(r); ok {
		t.Fatal("a removed bot's key must stop working")
	}
}

func TestBotCopyArchives(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "notes", ".git"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "notes", "a.md"), []byte("# A"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "notes", "b.bin"), []byte{1, 2}, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "notes", ".git", "c.md"), []byte("x"), 0o644)
	data, msg := tarFolder(filepath.Join(dir, "notes"), func(rel string) bool { return strings.HasSuffix(rel, ".md") })
	if msg != "" || len(data) == 0 {
		t.Fatalf("tar: %s", msg)
	}
	skill := filepath.Join(dir, "skills", "revue")
	_ = os.MkdirAll(skill, 0o755)
	_ = os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: revue\n---\n"), 0o644)
	if _, n := tarSkills([]Capability{{Name: "revue", Dir: skill}, {Name: "none"}}); n != 1 {
		t.Fatalf("skills = %d", n)
	}
	plan := botCopyPlan{Brain: []botBrainCopy{{ID: "b"}}, SkillCount: 1, Connections: map[string]MCPServerConfig{"ha": {}}}
	g := botGuide(Bot{Name: "H"}, plan, "/home/x/.hermes")
	if !strings.Contains(g, "/home/x/.hermes/loom/brain/") || !strings.Contains(g, "`loom-ha`") || !strings.HasPrefix(g, "---\nname: loom-offline") {
		t.Fatalf("guide = %s", g)
	}
}

func TestGitFailureMessage(t *testing.T) {
	out := "git@forge: Permission denied (publickey).\r\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights\nand the repository exists.\n"
	if got := gitFailure(out); got != "git@forge: Permission denied (publickey). · Could not read from remote repository." {
		t.Fatalf("got %q", got)
	}
	if gitRemoteLabel("https://user:pw@forge.example/a/b.git") != "forge.example/a/b.git" {
		t.Fatal("a remote label must not show credentials")
	}
}
