package loom

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/web"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Loom v2 MCP server (/mcp/loom): lightweight, stateless Streamable HTTP MCP
// hub for cross-agent MCP registry sync (T3 Code, Claude Code, Codex, Hermes,
// OpenCode...) plus read-only homelab/AI-stack observability. Zero upstream
// MCP prewarming or chat/agentengine runtime overhead.

const (
	loomMCPStateKey = "mcp_gateway" // preserves token compatibility with existing loom.db
)

type loomMCPServerState struct {
	TokenHash  string `json:"token_hash,omitempty"`
	LastClient string `json:"last_client,omitempty"`
	LastUsed   int64  `json:"last_used,omitempty"`
	UpdatedAt  int64  `json:"updated_at,omitempty"`
}

var loomMCPStateMu sync.Mutex

func loadLoomMCPState() (loomMCPServerState, error) {
	var s loomMCPServerState
	b, err := getBytesErr(bkState, loomMCPStateKey)
	if err != nil || len(b) == 0 {
		return s, err
	}
	_ = json.Unmarshal(b, &s)
	return s, nil
}

func saveLoomMCPState(s loomMCPServerState) error {
	return putStoreJSON(bkState, loomMCPStateKey, s)
}

func noteLoomMCPUse(client string) {
	loomMCPStateMu.Lock()
	defer loomMCPStateMu.Unlock()
	s, err := loadLoomMCPState()
	if err != nil {
		return
	}
	now := time.Now().UnixMilli()
	if client != "" {
		s.LastClient = client
	}
	// Avoid writing bbolt on every rapid tool call; update at most every 30s unless client changed.
	if now-s.LastUsed < 30_000 && client == "" {
		return
	}
	s.LastUsed = now
	_ = saveLoomMCPState(s)
}

func rotateLoomMCPToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := "loom-mcp-" + hex.EncodeToString(buf)
	loomMCPStateMu.Lock()
	defer loomMCPStateMu.Unlock()
	s, err := loadLoomMCPState()
	if err != nil {
		return "", err
	}
	s.TokenHash = hashWebKey(token)
	s.UpdatedAt = time.Now().UnixMilli()
	if err := saveLoomMCPState(s); err != nil {
		return "", err
	}
	return token, nil
}

func revokeLoomMCPToken() error {
	loomMCPStateMu.Lock()
	defer loomMCPStateMu.Unlock()
	s, err := loadLoomMCPState()
	if err != nil {
		return err
	}
	s.TokenHash = ""
	s.LastClient = ""
	s.LastUsed = 0
	s.UpdatedAt = time.Now().UnixMilli()
	return saveLoomMCPState(s)
}

func loomMCPEndpointURL() string {
	host := webBound.host
	if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" {
		host = "127.0.0.1"
	}
	port := webBound.port
	if port == 0 {
		port = defaultWebPort
	}
	return "http://" + net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(port)) + "/mcp/loom"
}

func requireLoomMCPAuth(next http.HandlerFunc) http.HandlerFunc {
	fallback := requireWebAuth(next)
	return func(w http.ResponseWriter, r *http.Request) {
		state, err := loadLoomMCPState()
		if err != nil {
			sendJSON(w, 503, map[string]any{"ok": false, "error": "authentication store unavailable"})
			return
		}
		if state.TokenHash != "" && checkBearer(r, state.TokenHash) {
			next(w, r)
			return
		}
		fallback(w, r)
	}
}

func registerLoomMCPServer(mux *http.ServeMux) {
	srv := buildLoomV2MCPServer()
	transport := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
	})
	authed := requireLoomMCPAuth(web.ProtectOrigin(transport).ServeHTTP)
	mux.HandleFunc("/mcp/loom", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		authed(w, r)
	})
}

var loomMCPToolNames = []string{
	"loom_mcp_list",
	"loom_mcp_get",
	"loom_mcp_upsert",
	"loom_mcp_remove",
	"loom_mcp_sync_t3",
	"loom_mcp_export_snippet",
	"loom_machines_list",
	"loom_machines_ssh",
	"loom_local_ai_status",
	"loom_agents_inventory",
	"loom_quotas_status",
	"loom_terminals_list",
}

// GET/POST /api/mcp/server — status, rotate token, revoke token.
func handleMCPServerSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s, err := loadLoomMCPState()
		if err != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{
			"ok":          true,
			"url":         loomMCPEndpointURL(),
			"configured":  s.TokenHash != "",
			"last_client": s.LastClient,
			"last_used":   s.LastUsed,
			"updated_at":  s.UpdatedAt,
			"tools":       loomMCPToolNames,
		})
	case http.MethodPost:
		var req struct {
			Action string `json:"action"` // rotate | revoke
		}
		if !workspaceDecode(w, r, &req) {
			return
		}
		switch req.Action {
		case "rotate", "create", "generate":
			tok, err := rotateLoomMCPToken()
			if err != nil {
				sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			sendJSON(w, 200, map[string]any{
				"ok":         true,
				"url":        loomMCPEndpointURL(),
				"configured": true,
				"token":      tok,
				"tools":      loomMCPToolNames,
			})
		case "revoke":
			if err := revokeLoomMCPToken(); err != nil {
				sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			sendJSON(w, 200, map[string]any{
				"ok":         true,
				"url":        loomMCPEndpointURL(),
				"configured": false,
				"tools":      loomMCPToolNames,
			})
		default:
			sendJSON(w, 400, map[string]any{"ok": false, "error": "action must be rotate or revoke"})
		}
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// CLI: loom mcp token [--raw] | loom mcp revoke | loom mcp status
func cmdMCP(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: loom mcp token [--raw] | revoke | status")
	}
	switch args[0] {
	case "token", "rotate":
		rawOnly := len(args) > 1 && args[1] == "--raw"
		tok, err := rotateLoomMCPToken()
		if err != nil {
			return err
		}
		if rawOnly {
			fmt.Println(tok)
			return nil
		}
		fmt.Printf("Loom MCP endpoint : %s\n", loomMCPEndpointURL())
		fmt.Printf("Bearer token      : %s\n", tok)
		fmt.Println("(Shown once — stored as SHA-256 hash in loom.db.)")
		return nil
	case "revoke":
		if err := revokeLoomMCPToken(); err != nil {
			return err
		}
		fmt.Println("Loom MCP token revoked.")
		return nil
	case "status":
		s, err := loadLoomMCPState()
		if err != nil {
			return err
		}
		fmt.Printf("Endpoint   : %s\n", loomMCPEndpointURL())
		fmt.Printf("Configured : %v\n", s.TokenHash != "")
		if s.LastClient != "" {
			fmt.Printf("Last client: %s\n", s.LastClient)
		}
		return nil
	default:
		return fmt.Errorf("unknown mcp subcommand: %s (expected token, revoke, or status)", args[0])
	}
}

// --- MCP Tool definitions ---

const loomMCPInstructions = `Loom v2 MCP server — cross-agent MCP registry & homelab observer.
Use loom_mcp_* tools to keep Loom's portable MCP catalog in sync whenever you add, update, or copy an MCP server (from T3 Code, Claude Code, Codex, Hermes, OpenCode, etc.), or to export client-ready config snippets.
Use loom_machines_*, loom_local_ai_status, loom_agents_inventory, loom_quotas_status, and loom_terminals_list for read-only homelab & AI-stack visibility.`

func buildLoomV2MCPServer() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "loom",
		Version: Version,
	}, &mcp.ServerOptions{
		Instructions: loomMCPInstructions,
	})

	srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			client := ""
			if p, ok := req.GetParams().(*mcp.InitializeParams); ok && p != nil && p.ClientInfo != nil {
				client = p.ClientInfo.Name
			} else if ss, ok := req.GetSession().(*mcp.ServerSession); ok && ss != nil {
				if p := ss.InitializeParams(); p != nil && p.ClientInfo != nil {
					client = p.ClientInfo.Name
				}
			}
			noteLoomMCPUse(client)
			return next(ctx, method, req)
		}
	})

	registerMCPRegistryTools(srv)
	registerMCPHomelabTools(srv)
	return srv
}

func mcpJSONResult(v any) (*mcp.CallToolResult, any, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(b)}},
	}, nil, nil
}

func maskMapValues(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k := range m {
		out[k] = "***"
	}
	return out
}

func mapKeysSorted(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func registerMCPRegistryTools(srv *mcp.Server) {
	// 1. loom_mcp_list
	type listIn struct{}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "loom_mcp_list",
		Description: "List all MCP servers registered in Loom's portable catalog (mcp.json). Secret env/header values are never returned, only key names.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ listIn) (*mcp.CallToolResult, any, error) {
		servers, err := LoadMCPConfig()
		if err != nil {
			return nil, nil, err
		}
		names := make([]string, 0, len(servers))
		for n := range servers {
			names = append(names, n)
		}
		sort.Strings(names)
		items := make([]map[string]any, 0, len(names))
		for _, n := range names {
			c := servers[n]
			item := map[string]any{
				"name":      n,
				"transport": c.Transport(),
				"enabled":   c.Enabled,
			}
			if c.Transport() == "http" {
				item["url"] = c.URL
				if ks := mapKeysSorted(c.Headers); len(ks) > 0 {
					item["header_keys"] = ks
				}
			} else {
				item["command"] = c.Command
				if len(c.Args) > 0 {
					item["args"] = c.Args
				}
				if ks := mapKeysSorted(c.Env); len(ks) > 0 {
					item["env_keys"] = ks
				}
			}
			if c.Description != "" {
				item["description"] = c.Description
			}
			items = append(items, item)
		}
		return mcpJSONResult(map[string]any{"count": len(items), "servers": items})
	})

	// 2. loom_mcp_get
	type getIn struct {
		Name           string `json:"name" jsonschema:"Name of the MCP server in Loom"`
		IncludeSecrets bool   `json:"include_secrets,omitempty" jsonschema:"Set true only when copying the server definition to another agent client that requires actual env/header values (default false masks values)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "loom_mcp_get",
		Description: "Read one MCP server definition from Loom's catalog (masked by default; set include_secrets=true only when copying credentials into another agent client).",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in getIn) (*mcp.CallToolResult, any, error) {
		name := strings.TrimSpace(in.Name)
		if name == "" {
			return nil, nil, errors.New("name is required")
		}
		servers, err := LoadMCPConfig()
		if err != nil {
			return nil, nil, err
		}
		c, ok := servers[name]
		if !ok {
			return nil, nil, fmt.Errorf("MCP server %q not found in Loom", name)
		}
		env := c.Env
		headers := c.Headers
		if !in.IncludeSecrets {
			env = maskMapValues(env)
			headers = maskMapValues(headers)
		}
		return mcpJSONResult(map[string]any{
			"name":        name,
			"transport":   c.Transport(),
			"enabled":     c.Enabled,
			"command":     c.Command,
			"args":        c.Args,
			"env":         env,
			"url":         c.URL,
			"headers":     headers,
			"description": c.Description,
		})
	})

	// 3. loom_mcp_upsert
	type upsertIn struct {
		Name        string            `json:"name" jsonschema:"Unique MCP server name (cannot be 'loom')"`
		Type        string            `json:"type,omitempty" jsonschema:"Transport type: stdio or http (inferred from url/command if omitted)"`
		Command     string            `json:"command,omitempty" jsonschema:"Executable command for stdio MCP servers"`
		Args        []string          `json:"args,omitempty" jsonschema:"Arguments for stdio MCP servers"`
		Env         map[string]string `json:"env,omitempty" jsonschema:"Environment variables for stdio MCP servers (merges/preserves existing keys if omitted on update)"`
		URL         string            `json:"url,omitempty" jsonschema:"Endpoint URL for http MCP servers"`
		Headers     map[string]string `json:"headers,omitempty" jsonschema:"HTTP headers for http MCP servers (preserves existing keys if omitted on update)"`
		Enabled     *bool             `json:"enabled,omitempty" jsonschema:"Whether the server is enabled (default true)"`
		Description string            `json:"description,omitempty" jsonschema:"Short description of the MCP server"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "loom_mcp_upsert",
		Description: "Create or update an MCP server in Loom's portable catalog (mcp.json). Use this whenever creating or updating an MCP in T3 Code or another agent so Loom stays synchronized.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in upsertIn) (*mcp.CallToolResult, any, error) {
		name := strings.TrimSpace(in.Name)
		if name == "" {
			return nil, nil, errors.New("name is required")
		}
		if strings.EqualFold(name, "loom") {
			return nil, nil, errors.New("cannot register 'loom' inside Loom's own MCP catalog")
		}
		enabled := true
		if in.Enabled != nil {
			enabled = *in.Enabled
		}
		tType := strings.TrimSpace(strings.ToLower(in.Type))
		if tType == "" {
			if strings.TrimSpace(in.URL) != "" {
				tType = "http"
			} else {
				tType = "stdio"
			}
		}
		cfg := MCPServerConfig{
			Enabled:     enabled,
			Type:        tType,
			Command:     strings.TrimSpace(in.Command),
			Args:        in.Args,
			Env:         in.Env,
			URL:         strings.TrimSpace(in.URL),
			Headers:     in.Headers,
			Description: strings.TrimSpace(in.Description),
		}
		// Preserve existing env/headers when updating metadata without resending secrets.
		if existing, err := LoadMCPConfig(); err == nil {
			if prev, ok := existing[name]; ok {
				if len(cfg.Env) == 0 && len(prev.Env) > 0 && tType == "stdio" {
					cfg.Env = prev.Env
				}
				if len(cfg.Headers) == 0 && len(prev.Headers) > 0 && tType == "http" {
					cfg.Headers = prev.Headers
				}
			}
		}
		if err := SetMCPServer(name, cfg); err != nil {
			return nil, nil, err
		}
		return mcpJSONResult(map[string]any{
			"ok":        true,
			"name":      name,
			"transport": cfg.Transport(),
			"enabled":   cfg.Enabled,
		})
	})

	// 4. loom_mcp_remove
	type removeIn struct {
		Name string `json:"name" jsonschema:"Name of the MCP server to remove from Loom"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "loom_mcp_remove",
		Description: "Remove an MCP server from Loom's portable catalog (mcp.json).",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in removeIn) (*mcp.CallToolResult, any, error) {
		name := strings.TrimSpace(in.Name)
		if name == "" {
			return nil, nil, errors.New("name is required")
		}
		if err := DeleteMCPServer(name); err != nil {
			return nil, nil, err
		}
		return mcpJSONResult(map[string]any{"ok": true, "removed": name})
	})

	// 5. loom_mcp_sync_t3
	type syncT3In struct {
		Direction string   `json:"direction,omitempty" jsonschema:"status (default, read-only diff), import (T3 -> Loom), export (Loom -> T3), or both (merge missing)"`
		Names     []string `json:"names,omitempty" jsonschema:"Optional list of MCP server names to limit sync"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "loom_mcp_sync_t3",
		Description: "Inspect or synchronize MCP servers between Loom (mcp.json) and T3 Code (~/.t3/userdata/settings.json). Prefer direction='import' after modifying MCPs in T3 Code.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in syncT3In) (*mcp.CallToolResult, any, error) {
		dir := strings.TrimSpace(strings.ToLower(in.Direction))
		if dir == "" || dir == "status" {
			return mcpJSONResult(t3SyncSnapshot())
		}
		snap, _, err := syncT3MCP(dir, in.Names)
		if err != nil {
			return nil, nil, err
		}
		return mcpJSONResult(snap)
	})

	// 6. loom_mcp_export_snippet
	type exportIn struct {
		Client         string   `json:"client" jsonschema:"Target client format: t3, claude, codex, hermes, or mcp_json"`
		Names          []string `json:"names,omitempty" jsonschema:"Optional server names to include (all enabled servers if omitted)"`
		IncludeSecrets bool     `json:"include_secrets,omitempty" jsonschema:"Include real env/header values instead of placeholders (default false)"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "loom_mcp_export_snippet",
		Description: "Generate a ready-to-copy MCP configuration snippet for another agent client (t3, claude, codex, hermes, or generic mcp_json) from Loom's catalog.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in exportIn) (*mcp.CallToolResult, any, error) {
		client := strings.TrimSpace(strings.ToLower(in.Client))
		if client == "" {
			client = "mcp_json"
		}
		servers, err := LoadMCPConfig()
		if err != nil {
			return nil, nil, err
		}
		filter := map[string]bool{}
		for _, n := range in.Names {
			filter[strings.TrimSpace(n)] = true
		}
		selected := map[string]MCPServerConfig{}
		for n, c := range servers {
			if len(filter) > 0 && !filter[n] {
				continue
			}
			if len(filter) == 0 && !c.Enabled {
				continue
			}
			cp := c
			if !in.IncludeSecrets {
				cp.Env = maskMapValues(c.Env)
				cp.Headers = maskMapValues(c.Headers)
			}
			selected[n] = cp
		}
		snippet, err := formatMCPSnippet(client, selected)
		if err != nil {
			return nil, nil, err
		}
		return mcpJSONResult(map[string]any{
			"client":  client,
			"count":   len(selected),
			"snippet": snippet,
		})
	})
}

func formatMCPSnippet(client string, servers map[string]MCPServerConfig) (string, error) {
	names := make([]string, 0, len(servers))
	for n := range servers {
		names = append(names, n)
	}
	sort.Strings(names)

	switch client {
	case "t3":
		out := map[string]t3MCPServer{}
		for _, n := range names {
			out[n] = toT3MCPServer(servers[n])
		}
		b, err := json.MarshalIndent(map[string]any{"mcpServers": out}, "", "  ")
		return string(b), err
	case "codex":
		var sb strings.Builder
		for _, n := range names {
			c := servers[n]
			fmt.Fprintf(&sb, "[mcp_servers.%q]\n", n)
			if c.Transport() == "http" {
				fmt.Fprintf(&sb, "url = %q\n", c.URL)
			} else {
				fmt.Fprintf(&sb, "command = %q\n", c.Command)
				if len(c.Args) > 0 {
					argsJSON, _ := json.Marshal(c.Args)
					fmt.Fprintf(&sb, "args = %s\n", string(argsJSON))
				}
			}
			sb.WriteByte('\n')
		}
		return strings.TrimSpace(sb.String()), nil
	case "hermes":
		var sb strings.Builder
		sb.WriteString("mcp_servers:\n")
		for _, n := range names {
			c := servers[n]
			fmt.Fprintf(&sb, "  %s:\n", n)
			if c.Transport() == "http" {
				fmt.Fprintf(&sb, "    url: %q\n", c.URL)
			} else {
				fmt.Fprintf(&sb, "    command: %q\n", c.Command)
				if len(c.Args) > 0 {
					argsJSON, _ := json.Marshal(c.Args)
					fmt.Fprintf(&sb, "    args: %s\n", string(argsJSON))
				}
			}
		}
		return strings.TrimSpace(sb.String()), nil
	case "claude", "mcp_json":
		out := map[string]any{}
		for _, n := range names {
			c := servers[n]
			if c.Transport() == "http" {
				entry := map[string]any{"type": "http", "url": c.URL}
				if len(c.Headers) > 0 {
					entry["headers"] = c.Headers
				}
				out[n] = entry
			} else {
				entry := map[string]any{"command": c.Command, "args": c.Args}
				if len(c.Env) > 0 {
					entry["env"] = c.Env
				}
				out[n] = entry
			}
		}
		b, err := json.MarshalIndent(map[string]any{"mcpServers": out}, "", "  ")
		return string(b), err
	default:
		return "", fmt.Errorf("unsupported client %q (expected t3, claude, codex, hermes, or mcp_json)", client)
	}
}

func registerMCPHomelabTools(srv *mcp.Server) {
	type emptyIn struct{}

	// 7. loom_machines_list
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "loom_machines_list",
		Description: "List this host and all paired Loom Nodes (hostnames, IPs, OS, modules, version).",
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, any, error) {
		host, _ := os.Hostname()
		remotes := loadRemoteMachines()
		out := make([]map[string]any, 0, 1+len(remotes))
		out = append(out, map[string]any{
			"id":       "local",
			"name":     host,
			"hostname": host,
			"local":    true,
			"version":  Version,
		})
		for _, m := range remotes {
			out = append(out, map[string]any{
				"id":       m.ID,
				"name":     m.Name,
				"hostname": m.Hostname,
				"host":     m.Host,
				"os":       m.OS,
				"modules":  m.Modules,
			})
		}
		return mcpJSONResult(map[string]any{"machines": out})
	})

	// 8. loom_machines_ssh
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "loom_machines_ssh",
		Description: "Inspect cross-machine SSH topology across local host and paired Loom Nodes (public metadata only: ~/.ssh/config aliases and SHA256 public key fingerprints; never private keys).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, any, error) {
		return mcpJSONResult(map[string]any{"machines": collectSSHReports(ctx)})
	})

	// 9. loom_local_ai_status
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "loom_local_ai_status",
		Description: "Read-only observer of Local AI across local host and paired Loom Nodes: Unsloth Studio status/version/URL, detected engines, GPU/VRAM, and models on disk.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, any, error) {
		machines, cfg := collectLocalAISnapshots(ctx)
		return mcpJSONResult(map[string]any{"machines": machines, "config": cfg})
	})

	// 10. loom_agents_inventory
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "loom_agents_inventory",
		Description: "Read-only inventory of installed AI coding agent CLIs (claude, codex, agy, t3, hermes, opencode, gemini) and update status across local host and paired Loom Nodes.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, any, error) {
		return mcpJSONResult(map[string]any{"machines": collectAgentsInventory(ctx)})
	})

	// 11. loom_quotas_status
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "loom_quotas_status",
		Description: "Read native CLI subscription quotas (Claude Code, Codex, Antigravity) cached/observed by Loom.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, any, error) {
		accounts, refreshing := quotaAccountsSnapshot(ctx, quotaAccountsMaxAge, false)
		return mcpJSONResult(map[string]any{"accounts": accounts, "refreshing": refreshing})
	})

	// 12. loom_terminals_list
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "loom_terminals_list",
		Description: "List active local and remote terminal sessions currently open in Loom.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, any, error) {
		terminals.Lock()
		list := make([]TerminalInfo, 0, len(terminals.byID))
		for _, t := range terminals.byID {
			list = append(list, t.snapshot())
		}
		terminals.Unlock()
		sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt < list[j].CreatedAt })
		return mcpJSONResult(map[string]any{"terminals": list})
	})
}
