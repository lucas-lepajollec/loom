package loom

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
)

// Bidirectional MCP synchronization between Loom (mcp.json) and T3 Code
// (~/.t3/userdata/settings.json). Preserves all unrelated settings.json fields
// and never returns secret env/header values to the browser.

const t3SettingsPathKey = "T3_SETTINGS_PATH"

type t3KeyValue struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	Sensitive bool   `json:"sensitive"`
}

// t3KVList parses either T3 Code's array format [{name, value, sensitive}]
// or a plain JSON string map {k: v}.
type t3KVList []t3KeyValue

func (l *t3KVList) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*l = nil
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var arr []t3KeyValue
		if err := json.Unmarshal(data, &arr); err != nil {
			return err
		}
		*l = arr
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	arr := make([]t3KeyValue, 0, len(keys))
	for _, k := range keys {
		arr = append(arr, t3KeyValue{Name: k, Value: m[k], Sensitive: isSensitiveKeyName(k)})
	}
	*l = arr
	return nil
}

func (l t3KVList) toMap() map[string]string {
	if len(l) == 0 {
		return nil
	}
	out := make(map[string]string, len(l))
	for _, item := range l {
		if k := strings.TrimSpace(item.Name); k != "" {
			out[k] = item.Value
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mapToT3KVList(m map[string]string) t3KVList {
	if len(m) == 0 {
		return t3KVList{}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(t3KVList, 0, len(keys))
	for _, k := range keys {
		out = append(out, t3KeyValue{Name: k, Value: m[k], Sensitive: isSensitiveKeyName(k)})
	}
	return out
}

func isSensitiveKeyName(name string) bool {
	u := strings.ToUpper(name)
	for _, tok := range []string{"TOKEN", "KEY", "SECRET", "AUTH", "PASS", "COOKIE", "CREDENTIAL", "PRIVATE"} {
		if strings.Contains(u, tok) {
			return true
		}
	}
	return false
}

type t3MCPTransport struct {
	Type    string   `json:"type"`
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	Env     t3KVList `json:"env,omitempty"`
	URL     string   `json:"url,omitempty"`
	Headers t3KVList `json:"headers,omitempty"`
}

type t3MCPServer struct {
	Enabled   bool           `json:"enabled"`
	Transport t3MCPTransport `json:"transport"`
}

type t3MCPSyncItem struct {
	Name      string `json:"name"`
	Status    string `json:"status"` // in_sync, loom_only, t3_only, diff
	Transport string `json:"transport,omitempty"`
	InLoom    bool   `json:"in_loom"`
	InT3      bool   `json:"in_t3"`
	Enabled   bool   `json:"enabled"`
}

func t3SettingsPath() string {
	if p := strings.TrimSpace(ReadConfig()[t3SettingsPathKey]); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".t3", "userdata", "settings.json")
}

func readT3MCPConfig() (map[string]MCPServerConfig, map[string]json.RawMessage, string, error) {
	path := t3SettingsPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, path, err
	}
	top := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, nil, path, errors.New("invalid T3 Code settings.json")
	}
	servers := map[string]MCPServerConfig{}
	if block, ok := top["mcpServers"]; ok && len(block) > 0 {
		wire := map[string]t3MCPServer{}
		if err := json.Unmarshal(block, &wire); err != nil {
			return nil, nil, path, errors.New("invalid mcpServers block in T3 Code settings.json")
		}
		for name, s := range wire {
			cfg := MCPServerConfig{
				Enabled: s.Enabled,
				Type:    s.Transport.Type,
				Command: strings.TrimSpace(s.Transport.Command),
				Args:    s.Transport.Args,
				Env:     s.Transport.Env.toMap(),
				URL:     strings.TrimSpace(s.Transport.URL),
				Headers: s.Transport.Headers.toMap(),
			}
			servers[name] = cfg
		}
	}
	return servers, top, path, nil
}

func toT3MCPServer(cfg MCPServerConfig) t3MCPServer {
	tr := t3MCPTransport{Type: cfg.Transport()}
	if tr.Type == "http" {
		tr.URL = cfg.URL
		tr.Headers = mapToT3KVList(cfg.Headers)
	} else {
		tr.Type = "stdio"
		tr.Command = cfg.Command
		if cfg.Args != nil {
			tr.Args = cfg.Args
		} else {
			tr.Args = []string{}
		}
		tr.Env = mapToT3KVList(cfg.Env)
	}
	return t3MCPServer{Enabled: cfg.Enabled, Transport: tr}
}

func sameMCPDefinition(a, b MCPServerConfig) bool {
	if a.Enabled != b.Enabled || a.Transport() != b.Transport() || a.Command != b.Command || a.URL != b.URL {
		return false
	}
	if !reflect.DeepEqual(emptySlice(a.Args), emptySlice(b.Args)) {
		return false
	}
	if !reflect.DeepEqual(emptyMap(a.Env), emptyMap(b.Env)) {
		return false
	}
	if !reflect.DeepEqual(emptyMap(a.Headers), emptyMap(b.Headers)) {
		return false
	}
	return true
}

func emptySlice(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

func emptyMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	return m
}

func writeT3MCPConfig(top map[string]json.RawMessage, servers map[string]MCPServerConfig, path string) error {
	wire := map[string]t3MCPServer{}
	for name, cfg := range servers {
		wire[name] = toT3MCPServer(cfg)
	}
	encoded, err := json.Marshal(wire)
	if err != nil {
		return err
	}
	top["mcpServers"] = encoded
	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return err
	}
	return memWriteFileAtomic(path, append(out, '\n'), 0600)
}

func t3SyncSnapshot() map[string]any {
	t3Servers, _, path, err := readT3MCPConfig()
	if err != nil {
		return map[string]any{"ok": true, "detected": false, "path": path, "error": err.Error(), "items": []t3MCPSyncItem{}}
	}
	loomServers, _ := LoadMCPConfig()
	namesMap := map[string]bool{}
	for n := range loomServers {
		if !strings.EqualFold(n, "loom") {
			namesMap[n] = true
		}
	}
	for n := range t3Servers {
		if !strings.EqualFold(n, "loom") {
			namesMap[n] = true
		}
	}
	names := sortedKeys(namesMap)
	items := make([]t3MCPSyncItem, 0, len(names))
	for _, n := range names {
		lc, inLoom := loomServers[n]
		tc, inT3 := t3Servers[n]
		item := t3MCPSyncItem{Name: n, InLoom: inLoom, InT3: inT3}
		switch {
		case inLoom && !inT3:
			item.Status, item.Transport, item.Enabled = "loom_only", lc.Transport(), lc.Enabled
		case !inLoom && inT3:
			item.Status, item.Transport, item.Enabled = "t3_only", tc.Transport(), tc.Enabled
		case sameMCPDefinition(lc, tc):
			item.Status, item.Transport, item.Enabled = "in_sync", lc.Transport(), lc.Enabled
		default:
			item.Status, item.Transport, item.Enabled = "diff", lc.Transport(), lc.Enabled
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return map[string]any{
		"ok":       true,
		"detected": true,
		"path":     path,
		"items":    items,
	}
}

// GET /api/mcp/t3
func handleMCPT3Status(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	sendJSON(w, 200, t3SyncSnapshot())
}

func syncT3MCP(direction string, names []string) (map[string]any, int, error) {
	if direction != "import" && direction != "export" && direction != "both" {
		return nil, 400, errors.New("direction must be import, export, or both")
	}

	imported, exported := []string{}, []string{}
	statusCode, syncErr := func() (int, error) {
		mcpConfigMu.Lock()
		defer mcpConfigMu.Unlock()

		t3Servers, top, path, err := readT3MCPConfig()
		if err != nil {
			return 404, errors.New("T3 Code settings.json not found")
		}
		loomServers, err := loadMCPConfigForWriteLocked()
		if err != nil {
			return 500, err
		}

		filter := map[string]bool{}
		for _, n := range names {
			filter[n] = true
		}
		want := func(name string) bool {
			return len(filter) == 0 || filter[name]
		}

		if direction == "import" || direction == "both" {
			changed := false
			for name, cfg := range t3Servers {
				// Never import Loom's own MCP server into Loom's registry.
				if strings.EqualFold(name, "loom") || !want(name) {
					continue
				}
				if direction == "both" {
					if _, exists := loomServers[name]; exists {
						continue
					}
				}
				loomServers[name] = cfg
				imported = append(imported, name)
				changed = true
			}
			if changed {
				if err := saveMCPConfigLocked(loomServers); err != nil {
					return 500, err
				}
			}
		}

		if direction == "export" || direction == "both" {
			changed := false
			for name, cfg := range loomServers {
				if strings.EqualFold(name, "loom") || !want(name) {
					continue
				}
				if direction == "both" {
					if _, exists := t3Servers[name]; exists {
						continue
					}
				}
				t3Servers[name] = cfg
				exported = append(exported, name)
				changed = true
			}
			if changed {
				if err := writeT3MCPConfig(top, t3Servers, path); err != nil {
					return 500, err
				}
			}
		}
		return 200, nil
	}()
	if syncErr != nil {
		return nil, statusCode, syncErr
	}

	sort.Strings(imported)
	sort.Strings(exported)
	snap := t3SyncSnapshot()
	snap["imported"] = imported
	snap["exported"] = exported
	return snap, 200, nil
}

// POST /api/mcp/t3/sync  { direction: "import" | "export" | "both", names?: []string }
func handleMCPT3Sync(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Direction string   `json:"direction"`
		Names     []string `json:"names"`
	}
	if !workspaceDecode(w, r, &req) {
		return
	}
	snap, code, err := syncT3MCP(req.Direction, req.Names)
	if err != nil {
		sendJSON(w, code, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, snap)
}
