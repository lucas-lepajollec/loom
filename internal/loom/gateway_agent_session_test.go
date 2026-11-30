package loom

import (
	"context"
	"net/http"
	"strings"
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
	savePolicyRules(t,
		policy.Rule{ID: "ask-run", Scope: "global", Subject: "mcp.tool:loom/loom_machine_run", Decision: policy.Confirm},
		policy.Rule{ID: "ask-terminal", Scope: "machine", ScopeID: "fixture-nas", Subject: "node.terminal", Decision: policy.Confirm},
	)
	if err := putStoreJSON(bkState, remoteMachinesState, []RemoteMachine{{ID: "fixture-nas", Name: "Fixture NAS", Host: "192.0.2.8", User: "tester"}}); err != nil {
		t.Fatal(err)
	}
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
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_, _ = session.CallTool(ctx, &mcp.CallToolParams{Name: "loom_machine_run", Arguments: map[string]any{"machine": "fixture-nas", "command": "true", "dir": "/fixture"}})
	}()
	for _, step := range []struct{ subject, detail, decision string }{
		{"mcp.tool:loom/loom_machine_run", "fixture-nas $ true", "allow_once"},
		{"node.terminal", "Fixture NAS · /fixture\ntrue", "deny"},
	} {
		for {
			if ctx.Err() != nil {
				t.Fatalf("no approval for %s", step.subject)
			}
			pending := m.pendingPolicyRequests()
			if len(pending) != 1 || pending[0].Subject != step.subject {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			item := pending[0]
			if item.AgentSession != "codeman-session-42" || item.InDiscussion || !strings.Contains(item.Detail, step.detail) {
				t.Fatalf("wrong request source: %+v", item)
			}
			if err := m.answerRequest(item.SessionID, item.RequestID, agent.RequestAnswer{Decision: step.decision}); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	<-finished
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
