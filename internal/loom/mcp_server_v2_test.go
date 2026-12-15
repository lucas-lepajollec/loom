package loom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type muxBearerTransport struct {
	mux   http.Handler
	token string
}

func (t muxBearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if t.token != "" {
		clone.Header.Set("Authorization", "Bearer "+t.token)
	}
	rec := httptest.NewRecorder()
	t.mux.ServeHTTP(rec, clone)
	return rec.Result(), nil
}

func TestLoomV2MCPServerAuthAndRegistryFlow(t *testing.T) {
	testHome(t)
	// Protect control API with a key so unauthenticated /mcp/loom calls must be rejected.
	if err := storeWebKey("test-control-key-long-enough-123456"); err != nil {
		t.Fatal(err)
	}
	mux := newWebMux(context.Background())

	// 1. Unauthenticated POST /mcp/loom -> 401
	unauth := httptest.NewRequest(http.MethodPost, "/mcp/loom", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	unauth.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, unauth)
	if w.Code != 401 {
		t.Fatalf("expected 401 for unauthenticated /mcp/loom, got %d (%s)", w.Code, w.Body.String())
	}

	// 2. Rotate dedicated MCP token
	tok, err := rotateLoomMCPToken()
	if err != nil || !strings.HasPrefix(tok, "loom-mcp-") {
		t.Fatalf("rotateLoomMCPToken failed: tok=%q err=%v", tok, err)
	}

	// 3. Connect with real MCP Go SDK Streamable HTTP client
	client := mcp.NewClient(&mcp.Implementation{Name: "t3-code-test", Version: "1.0"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:             "http://localhost/mcp/loom",
		HTTPClient:           &http.Client{Transport: muxBearerTransport{mux: mux, token: tok}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("MCP client.Connect failed: %v", err)
	}
	defer session.Close()

	// 4. Verify tools/list includes our v2 tools
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	found := map[string]bool{}
	for _, tool := range listed.Tools {
		found[tool.Name] = true
	}
	for _, want := range []string{"loom_mcp_list", "loom_mcp_upsert", "loom_mcp_get", "loom_mcp_remove", "loom_mcp_sync_t3", "loom_mcp_export_snippet", "loom_machines_list"} {
		if !found[want] {
			t.Fatalf("expected tool %q in ListTools, got %v", want, found)
		}
	}

	// 5. Upsert a server with secret env via loom_mcp_upsert
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "loom_mcp_upsert",
		Arguments: map[string]any{
			"name":    "proxmox",
			"type":    "stdio",
			"command": "uvx",
			"args":    []string{"proxmox-mcp"},
			"env":     map[string]string{"PROXMOX_TOKEN": "super-secret-value"},
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("loom_mcp_upsert failed: err=%v res=%+v", err, res)
	}

	// 6. loom_mcp_list must NEVER leak secret values
	res, err = session.CallTool(t.Context(), &mcp.CallToolParams{Name: "loom_mcp_list"})
	if err != nil || res.IsError {
		t.Fatalf("loom_mcp_list failed: err=%v res=%+v", err, res)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if strings.Contains(text, "super-secret-value") {
		t.Fatalf("loom_mcp_list leaked secret value: %s", text)
	}
	if !strings.Contains(text, "PROXMOX_TOKEN") {
		t.Fatalf("loom_mcp_list missing env key name: %s", text)
	}

	// 7. loom_mcp_get masks secrets by default, reveals only when include_secrets=true
	res, err = session.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "loom_mcp_get",
		Arguments: map[string]any{"name": "proxmox"},
	})
	if err != nil || res.IsError {
		t.Fatalf("loom_mcp_get masked failed: %v", err)
	}
	if strings.Contains(res.Content[0].(*mcp.TextContent).Text, "super-secret-value") {
		t.Fatalf("loom_mcp_get leaked secret without include_secrets=true")
	}

	// 8. loom_mcp_export_snippet for T3 format
	res, err = session.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "loom_mcp_export_snippet",
		Arguments: map[string]any{"client": "t3"},
	})
	if err != nil || res.IsError {
		t.Fatalf("loom_mcp_export_snippet failed: %v", err)
	}
	var snippetOut struct {
		Snippet string `json:"snippet"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &snippetOut); err != nil || !strings.Contains(snippetOut.Snippet, `"sensitive": true`) {
		t.Fatalf("unexpected T3 snippet: %+v err=%v", snippetOut, err)
	}

	// 9. Remove via loom_mcp_remove
	res, err = session.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "loom_mcp_remove",
		Arguments: map[string]any{"name": "proxmox"},
	})
	if err != nil || res.IsError {
		t.Fatalf("loom_mcp_remove failed: %v", err)
	}
	servers, _ := LoadMCPConfig()
	if _, exists := servers["proxmox"]; exists {
		t.Fatal("proxmox server still present after loom_mcp_remove")
	}
}
