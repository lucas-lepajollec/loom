package loom

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/events"
	"github.com/lucas-lepajollec/loom/internal/loom/policy"
	agent "github.com/lucas-lepajollec/loom/internal/loom/runtime"
)

func newRuntimeSessions() *runtimeSessions {
	return &runtimeSessions{
		keys:          map[string]string{},
		balances:      newProviderBalanceCache(&http.Client{Timeout: providerBalanceTimeout}),
		requests:      map[string]*agent.RequestBroker{},
		pendingPolicy: map[string]*policyPendingItem{},
		events:        events.New(256),
	}
}

func (m *runtimeSessions) disconnect(id string) error {
	if err := rememberProviderKey(id, "", false); err != nil {
		return err
	}
	m.setKey(id, "")
	return nil
}

func setEngineNode(n *engineNode) error {
	engineNodeMu.Lock()
	defer engineNodeMu.Unlock()
	if n == nil {
		engineNodeCache, engineNodeRead = nil, true
		return putBytes(bkState, engineNodeState, nil)
	}
	sealed, err := sealEngineNode(n)
	if err != nil {
		return err
	}
	if err := putStoreJSON(bkState, engineNodeState, sealed); err != nil {
		return err
	}
	engineNodeCache, engineNodeRead = n, true
	return nil
}

type discussionTransport func(*http.Request) (*http.Response, error)

func (f discussionTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func pairTestNode(t *testing.T) (*http.ServeMux, string) {
	t.Helper()
	testHome(t)
	if err := initEngineWorker(); err != nil {
		t.Fatal(err)
	}
	token, err := readNodeToken()
	if err != nil {
		t.Fatal(err)
	}
	return newEngineWorkerMux(token), token
}

func pairTestRequest(code, id, name, remote string, force bool) *http.Request {
	req := nodePairRequest{Code: code, Force: force}
	req.Main.ID, req.Main.Name, req.Main.Version = id, name, "fixture"
	body, _ := json.Marshal(req)
	r := httptest.NewRequest("POST", "/api/node/pair", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	r.RemoteAddr = remote
	return r
}

func pairTestExchange(mux http.Handler, code, id, remote string, force bool) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, pairTestRequest(code, id, "Main "+id, remote, force))
	return w
}

func pairTestCode(t *testing.T, first bool, now time.Time) string {
	t.Helper()
	code, err := issueNodePairCode(first, now)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func testHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("LOOM_HOME", dir)
	return dir
}

func isolatePhase4b(t *testing.T) *runtimeSessions {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("LOOM_HOME", dir)
	workspaceSessions = newRuntimeSessions()
	return workspaceSessions
}

func savePolicyRules(t *testing.T, rules ...policy.Rule) {
	t.Helper()
	d := policy.Document{Version: 1, Migrated: true, Rules: rules}
	if err := putStoreJSON(bkState, policyStateKey, d); err != nil {
		t.Fatal(err)
	}
}

func TestV2SSHParserAndFingerprints(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config")
	content := `
# Homelab hosts
Host lucas-tour tour
  HostName 192.168.0.50
  User lucas
  Port 2222
  IdentityFile ~/.ssh/id_ed25519_homelab

Host *
  ServerAliveInterval 60
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	entries := parseSSHConfigFile(cfgPath)
	if len(entries) != 2 {
		t.Fatalf("expected 2 non-wildcard entries, got %d: %+v", len(entries), entries)
	}
	if entries[0].Alias != "lucas-tour" || entries[0].HostName != "192.168.0.50" || entries[0].User != "lucas" || entries[0].Port != "2222" || entries[0].IdentityKey != "id_ed25519_homelab" {
		t.Fatalf("unexpected entry: %+v", entries[0])
	}
	// Valid base64 public key line
	meta, ok := sshKeyFingerprint("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMockPublicKeyBytesForTestingOnly12345== lucas@dev-vm")
	if !ok || meta.Type != "ssh-ed25519" || meta.Comment != "lucas@dev-vm" || meta.Fingerprint == "" {
		t.Fatalf("unexpected key meta: %+v ok=%v", meta, ok)
	}
}

func TestV2T3MCPSyncPreservesOtherSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOOM_HOME", filepath.Join(dir, "loom"))
	t3Path := filepath.Join(dir, "t3-settings.json")
	if err := SetConfigKey(t3SettingsPathKey, t3Path); err != nil {
		t.Fatal(err)
	}
	initial := map[string]any{
		"environmentName": "dev-vm",
		"mcpServers": map[string]any{
			"context7": map[string]any{
				"enabled": true,
				"transport": map[string]any{
					"type":    "stdio",
					"command": "npx",
					"args":    []string{"-y", "@upstash/context7-mcp"},
					"env": []map[string]any{
						{"name": "API_TOKEN", "value": "dummy-val", "sensitive": true},
					},
				},
			},
		},
	}
	raw, _ := json.MarshalIndent(initial, "", "  ")
	if err := os.WriteFile(t3Path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// Import from T3 into Loom
	servers, top, path, err := readT3MCPConfig()
	if err != nil || len(servers) != 1 || servers["context7"].Command != "npx" {
		t.Fatalf("readT3MCPConfig failed: %+v err=%v", servers, err)
	}
	// Add a Loom-only server and write back to T3
	servers["proxmox"] = MCPServerConfig{Enabled: true, Type: "http", URL: "https://pve.home.arpa/mcp"}
	if err := writeT3MCPConfig(top, servers, path); err != nil {
		t.Fatal(err)
	}
	// Verify environmentName was preserved and both MCP servers are present
	reloaded, err := os.ReadFile(t3Path)
	if err != nil {
		t.Fatal(err)
	}
	var check map[string]any
	if err := json.Unmarshal(reloaded, &check); err != nil {
		t.Fatal(err)
	}
	if check["environmentName"] != "dev-vm" {
		t.Fatalf("unrelated key lost: %+v", check)
	}
	mcps := check["mcpServers"].(map[string]any)
	if len(mcps) != 2 {
		t.Fatalf("expected 2 servers in T3 settings, got %d", len(mcps))
	}
	// Regression: syncT3MCP must not deadlock when calling t3SyncSnapshot after unlocking mcpConfigMu.
	snap, code, err := syncT3MCP("import", nil)
	if err != nil || code != 200 || snap["detected"] != true {
		t.Fatalf("syncT3MCP import failed: code=%d err=%v snap=%+v", code, err, snap)
	}
}

func TestV2LocalModelScanGrouping(t *testing.T) {
	dir := t.TempDir()
	big := make([]byte, 11<<20) // > 10 MiB threshold
	if err := os.WriteFile(filepath.Join(dir, "Qwen3-32B-Q4_K_M-00001-of-00002.gguf"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Qwen3-32B-Q4_K_M-00002-of-00002.gguf"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tiny.gguf"), []byte("too small"), 0o644); err != nil {
		t.Fatal(err)
	}
	models := scanLocalModels([]string{dir})
	if len(models) != 1 {
		t.Fatalf("expected 1 grouped model, got %+v", models)
	}
	if models[0].Name != "Qwen3-32B-Q4_K_M.gguf" || models[0].Shards != 2 || models[0].Quant != "Q4_K_M" || models[0].Size != int64(22<<20) {
		t.Fatalf("unexpected model scan: %+v", models[0])
	}
}
