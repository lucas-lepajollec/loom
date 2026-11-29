package loom

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/policy"
	agent "github.com/lucas-lepajollec/loom/internal/loom/runtime"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type sessionHeaderTransport struct {
	inner http.RoundTripper
	id    string
}

func (s sessionHeaderTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Loom-Session-Id", s.id)
	return s.inner.RoundTrip(r)
}

// End to end through the HTTP gateway, as `loom mcp-bridge` calls it: the
// approval asked by a tool call names the Codeman session of the agent.
func TestGatewayApprovalNamesTheBridgeSession(t *testing.T) {
	m := isolatePhase4b(t)
	gatewayTestHome(t)
	savePolicyRules(t, policy.Rule{ID: "ask-run", Scope: "global", Subject: "mcp.tool:loom/loom_machine_run", Decision: policy.Confirm})
	token, err := rotateGatewayToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := storeWebKey("control-only"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerBrainRoutes(mux, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "bridge"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: "http://localhost/mcp/loom",
		HTTPClient: &http.Client{Transport: sessionHeaderTransport{brainMuxTransport{mux, token}, "codeman-session-42"}}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	go func() {
		_, _ = session.CallTool(ctx, &mcp.CallToolParams{Name: "loom_machine_run", Arguments: map[string]any{"command": "true"}})
	}()
	var pending []pendingPolicyRequest
	for ctx.Err() == nil && len(pending) == 0 {
		pending = m.pendingPolicyRequests()
		time.Sleep(5 * time.Millisecond)
	}
	if len(pending) != 1 || pending[0].AgentSession != "codeman-session-42" {
		t.Fatalf("pending: %+v", pending)
	}
	_ = m.answerRequest(pending[0].SessionID, pending[0].RequestID, agent.RequestAnswer{Decision: "deny"})
}

// A tool handler reached through the gateway sees the bridge's session too.
func TestGatewayToolsSeeTheBridgeSession(t *testing.T) {
	isolatePhase4b(t)
	gatewayTestHome(t)
	token, err := rotateGatewayToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := storeWebKey("control-only"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerBrainRoutes(mux, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "bridge"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: "http://localhost/mcp/loom",
		HTTPClient: &http.Client{Transport: sessionHeaderTransport{brainMuxTransport{mux, token}, "codeman-session-42"}}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "loom_preview_open", Arguments: map[string]any{"kind": "file", "path": "docs/plan.md"}})
	if err != nil || res.IsError {
		t.Fatalf("preview without an explicit session: %v %+v", err, res)
	}
	if got := sessionPreviews.list("codeman-session-42"); len(got) != 1 {
		t.Fatalf("previews: %+v", got)
	}
}
