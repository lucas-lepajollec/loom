package loom

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"

	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/capability"
	"github.com/lucas-lepajollec/loom/internal/loom/events"
	"github.com/lucas-lepajollec/loom/internal/loom/notify"
	"github.com/lucas-lepajollec/loom/internal/loom/policy"
	agent "github.com/lucas-lepajollec/loom/internal/loom/runtime"
)

func isolatePhase4b(t *testing.T) *runtimeSessions {
	t.Helper()
	testHome(t)
	old, oldState, oldAudit := workspaceSessions, degradedCapabilities, policyAudit
	m := newRuntimeSessions()
	workspaceSessions = m
	degradedCapabilities = &capability.State{}
	policyAudit = &policy.Audit{Capacity: 512}
	t.Cleanup(func() {
		m.shutdownRuntimes()
		workspaceSessions, degradedCapabilities, policyAudit = old, oldState, oldAudit
	})
	return m
}
func TestPhase4bLegacyConsentRequestRetryAndShutdown(t *testing.T) {
	m := isolatePhase4b(t)
	savePolicyRules(t)
	in := policy.Input{Subject: "data.send_provider", ProviderID: "p", Endpoint: "https://provider.test/v1", Model: "model", Fallback: policy.Confirm}
	err := m.authorizePolicy(t.Context(), in, false)
	var required *policyConsentRequired
	if !errors.As(err, &required) {
		t.Fatal(err)
	}
	if len(m.list()) != 0 {
		t.Fatal("policy task appeared as a discussion")
	}
	if err := m.answerRequest(required.request.SessionID, required.request.RequestID, agent.RequestAnswer{Decision: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-required.request.done:
	case <-time.After(time.Second):
		t.Fatal("consent worker did not settle")
	}
	if err := m.authorizePolicy(t.Context(), in, false); err != nil {
		t.Fatal("answer not consumed by retry", err)
	}
	err = m.authorizePolicy(t.Context(), in, false)
	if !errors.As(err, &required) {
		t.Fatal("grant reused", err)
	}
	if err := m.authorizePolicy(t.Context(), in, true); err != nil {
		t.Fatal(err)
	}
	err = m.authorizePolicy(t.Context(), in, false)
	if !errors.As(err, &required) {
		t.Fatal("explicit consent left a reusable grant", err)
	}
	done := make(chan struct{})
	go func() { m.shutdownRuntimes(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("shutdown left a consent worker waiting")
	}
	select {
	case <-required.request.done:
	default:
		t.Fatal("shutdown returned before the pending consent worker settled")
	}
	err = m.authorizePolicy(t.Context(), in, false)
	if err == nil || errors.As(err, &required) {
		t.Fatal("shutdown allowed a new consent request", err)
	}
}
func TestPhase4bNativePolicyRecheckedOnAnswer(t *testing.T) {
	isolatePhase4b(t)
	savePolicyRules(t, policy.Rule{ID: "confirm", Scope: "global", Subject: "agent.command", Decision: policy.Confirm})
	b := agent.NewRequestBroker("fixture", func(AgentEvent) bool { return true })
	nativePolicyBroker(b, RuntimeSession{RuntimeID: "fixture"})
	request := &agent.AgentRequest{ID: "codex:1", Kind: "approval", ApprovalKind: "command", Method: "native.command", Options: []agent.RequestOption{{ID: "allow_once"}, {ID: "allow_always"}, {ID: "deny"}}}
	wait, err := b.Open(t.Context(), AgentEvent{Type: "request.opened", Request: request})
	if err != nil {
		t.Fatal(err)
	}
	savePolicyRules(t, policy.Rule{ID: "deny", Scope: "global", Subject: "agent.command", Decision: policy.Deny})
	if err := b.Resolve(request.ID, agent.RequestAnswer{Decision: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	answer, err := wait(t.Context())
	if err != nil || answer.Decision != "cancel" {
		t.Fatal(answer, err)
	}
	savePolicyRules(t, policy.Rule{ID: "confirm", Scope: "global", Subject: "agent.command", Decision: policy.Confirm})
	request.ID = "codex:2"
	wait, err = b.Open(t.Context(), AgentEvent{Type: "request.opened", Request: request})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Resolve(request.ID, agent.RequestAnswer{Decision: "allow_always"}); err != nil {
		t.Fatal(err)
	}
	answer, err = wait(t.Context())
	if err != nil || answer.Decision != "allow_once" {
		t.Fatal("persistent grant bypassed central policy", answer, err)
	}
}

func TestPhase4bObservedSpendAndEngineRecovery(t *testing.T) {
	m := isolatePhase4b(t)
	limit, observed := 10.0, 11.0
	savePolicyRules(t, policy.Rule{ID: "cap", Scope: "global", Subject: "spend.provider", Decision: policy.Allow, Conditions: policy.Conditions{ProviderID: "p", MaxCost: &limit}})
	m.keys["p"] = "key"
	identity := providerBalanceIdentity{ID: "p", Endpoint: "https://provider.test/v1", Credential: sha256.Sum256([]byte("key"))}
	m.balances = &providerBalanceCache{items: map[string]providerBalanceEntry{"p": {identity: identity, at: time.Now(), result: ProviderBalance{PeriodUsage: ProviderPeriodUsage{Month: &observed}}}}}
	p := CloudProvider{ID: "p", Endpoint: identity.Endpoint, Model: "model"}
	if err := authorizeProviderTurn(t.Context(), p); err == nil {
		t.Fatal("known monthly cap not enforced")
	}
	m.keys["p"] = "rotated"
	if err := authorizeProviderTurn(t.Context(), p); err != nil {
		t.Fatal("unknown usage treated as known", err)
	}
	oldNode, oldClient := currentEngineNode(), nodeClient
	t.Cleanup(func() { _ = setEngineNode(oldNode); nodeClient = oldClient })
	if err := setEngineNode(&engineNode{Direct: true, URL: "https://engine.test", V1: "https://engine.test/v1", Kind: "llama.cpp"}); err != nil {
		t.Fatal(err)
	}
	online := false
	nodeClient = &http.Client{Transport: phase4Transport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !online {
			w.WriteHeader(503)
			return
		}
		sendJSON(w, 200, map[string]any{"status": "ok"})
	})}}
	if c := doctorEngine(t.Context()); c.Status != "warn" || !capabilityDisabled(currentEngineCapabilityOwner(), "chat") {
		t.Fatal(c)
	}
	for _, descriptor := range runtimeCatalog() {
		if descriptor.ID == "llama.cpp" && hasRuntimeCapability(descriptor, "chat") {
			t.Fatal("engine catalog retained failed feature")
		}
	}
	online = true
	if c := doctorEngine(t.Context()); c.Status != "ok" || capabilityDisabled(currentEngineCapabilityOwner(), "chat") {
		t.Fatal(c)
	}
}
func TestPhase4bNodeDenialBeforeInstall(t *testing.T) {
	isolatePhase4b(t)
	savePolicyRules(t, policy.Rule{ID: "deny-install", Scope: "machine", ScopeID: "local", Subject: "node.install", Decision: policy.Deny})
	called := false
	if err := startLcJob("install", func() { called = true }); err == nil || called {
		t.Fatal("installer started despite denial", err)
	}
	v := &vllmState{job: "install"}
	if err := v.installOrUpdate(false); err == nil || v.job != "" || v.err == "" {
		t.Fatal("vLLM policy denial not settled", err)
	}
	if _, err := os.Stat(vllmDir()); !os.IsNotExist(err) {
		t.Fatal("vLLM touched its install directory before authorization", err)
	}
}
func TestPhase4bMemoryProviderSelectionDenied(t *testing.T) {
	m := isolatePhase4b(t)
	savePolicyRules(t, policy.Rule{ID: "deny-memory", Scope: "global", Subject: "memory.consolidate", Decision: policy.Deny})
	m.keys["p"] = "key"
	if err := putStoreJSON(bkProviders, "p", CloudProvider{ID: "p", Endpoint: "https://provider.test/v1"}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/brain/memory/settings", strings.NewReader(`{"model":{"provider_id":"p","model":"test-model"}}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	(&brainService{}).memorySettingsHTTP(w, r)
	if !strings.Contains(w.Body.String(), "policy denied") || ReadConfig()["brain.consolidation_consent"] != "" {
		t.Fatal("denied destination was saved", w.Body.String())
	}
}

func TestPhase4bEngineConfirmationBindsDestination(t *testing.T) {
	m := isolatePhase4b(t)
	oldNode, oldClient := currentEngineNode(), http.DefaultClient
	t.Cleanup(func() { _ = setEngineNode(oldNode); http.DefaultClient = oldClient })
	original := &engineNode{Direct: true, V1: "https://approved.test", APIKey: "approved-key", Model: "approved-model"}
	if err := setEngineNode(original); err != nil {
		t.Fatal(err)
	}
	savePolicyRules(t, policy.Rule{ID: "confirm-engine", Scope: "global", Subject: "data.send_provider", Decision: policy.Confirm})
	type destination struct{ host, key, model string }
	sent := make(chan destination, 1)
	http.DefaultClient = &http.Client{Transport: phase4Transport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sent <- destination{r.URL.Host, r.Header.Get("Authorization"), body.Model}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	})}}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := runChat(ctx, []Message{{Role: "user", Content: "private discussion"}}, 0.5, Caps{}, func(StreamEvent) bool { return true })
		done <- err
	}()
	var pending RuntimeSession
	for ctx.Err() == nil {
		for id := range allKV(bkRuntimeSessions) {
			s, _ := m.get(id)
			if len(s.PendingRequests) > 0 {
				pending = s
				break
			}
		}
		if pending.ID != "" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if pending.ID == "" {
		t.Fatal("no destination confirmation")
	}
	if err := setEngineNode(&engineNode{Direct: true, V1: "https://different.test", APIKey: "different-key", Model: "different-model"}); err != nil {
		t.Fatal(err)
	}
	if err := m.answerRequest(pending.ID, pending.PendingRequests[0].ID, agent.RequestAnswer{Decision: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := <-sent; got != (destination{"approved.test", "Bearer approved-key", "approved-model"}) {
		t.Fatal("confirmation redirected the transcript or mixed credentials", got)
	}
}
func TestPhase4bNotificationSummaryWaitsForConfirmation(t *testing.T) {
	m := isolatePhase4b(t)
	savePolicyRules(t, policy.Rule{ID: "summary", Scope: "global", Subject: "notification.summary", Decision: policy.Confirm})
	oldClient := notificationClient
	t.Cleanup(func() { notificationClient = oldClient })
	sent := make(chan string, 1)
	notificationClient = &http.Client{Transport: phase4Transport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent <- string(body)
		w.WriteHeader(200)
	})}}
	cfg := notify.Default()
	cfg.Rules.IncludeSummaries = true
	cfg.Ntfy.Enabled, cfg.Ntfy.ServerURL, cfg.Ntfy.Topic = true, "https://notify.test", "topic"
	done := make(chan error, 1)
	go func() {
		done <- m.notifications(nil).deliver(t.Context(), cfg, events.Event{Type: events.TaskCompleted, Status: "completed", Summary: "PRIVATE_SUMMARY"}, "")
	}()
	deadline := time.Now().Add(time.Second)
	var session RuntimeSession
	for time.Now().Before(deadline) {
		for id := range allKV(bkRuntimeSessions) {
			if s, ok := m.get(id); ok && len(s.PendingRequests) > 0 {
				session = s
			}
		}
		if len(session.PendingRequests) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(session.PendingRequests) == 0 {
		t.Fatal("summary did not raise a request")
	}
	select {
	case <-sent:
		t.Fatal("summary sent before confirmation")
	default:
	}
	if err := m.answerRequest(session.ID, session.PendingRequests[0].ID, agent.RequestAnswer{Decision: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("notification did not resume")
	}
	if body := <-sent; !strings.Contains(body, "PRIVATE_SUMMARY") {
		t.Fatal(body)
	}
}
func savePolicyRules(t *testing.T, rules ...policy.Rule) {
	t.Helper()
	if err := putStoreJSON(bkState, policyStateKey, policy.Document{Version: 1, Migrated: true, Rules: rules}); err != nil {
		t.Fatal(err)
	}
}
func TestPhase4bMigrationAndAPI(t *testing.T) {
	m := isolatePhase4b(t)
	s, err := m.create("", "", false)
	if err != nil {
		t.Fatal(err)
	}
	s.RuntimeID, s.ProviderID, s.Endpoint, s.Model, s.Permission = "openai-compatible", "provider", "https://provider.test/v1", "model", "edits"
	if err = putStoreJSON(bkRuntimeSessions, s.ID, s); err != nil {
		t.Fatal(err)
	}
	d, err := policyDocument()
	if err != nil || !d.Migrated {
		t.Fatal(d, err)
	}
	for _, test := range []struct {
		permission, subject string
		want                policy.Decision
	}{{"edits", "agent.file_write", policy.Allow}, {"edits", "agent.command", policy.Confirm}, {"full", "agent.command", policy.Allow}, {"ask", "agent.file_write", policy.Confirm}} {
		in := policy.Input{Subject: test.subject, LegacyPermission: test.permission, Fallback: policy.Confirm}
		if got := policy.Evaluate(d.Rules, in); got.Decision != test.want {
			t.Fatal(test, got)
		}
	}
	in := sessionPolicyInput(s, "data.send_provider", policy.Allow)
	if got := policy.Evaluate(d.Rules, in); got.Decision != policy.Allow {
		t.Fatal(got)
	}
	if got := policy.Evaluate(d.Rules, sessionPolicyInput(s, "data.send_provider", policy.Confirm)); got.Decision != policy.Confirm {
		t.Fatal("migrated route removed fresh selection consent", got)
	}
	in.Endpoint = "https://different.test/v1"
	in.Fallback = policy.Confirm
	if got := policy.Evaluate(d.Rules, in); got.Decision != policy.Confirm {
		t.Fatal(got)
	}
	if err := putStoreJSON(bkRuntimeSessions, "later", RuntimeSession{RuntimeID: "new-agent"}); err != nil {
		t.Fatal(err)
	}
	again, err := policyDocument()
	if err != nil || len(again.Rules) != len(d.Rules) {
		t.Fatal("migration ran twice")
	}
	w := httptest.NewRecorder()
	handlePolicy(w, httptest.NewRequest("GET", "/api/policy", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"version":1`) {
		t.Fatal(w.Body.String())
	}
	w = httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/policy/evaluate", strings.NewReader(`{"subject":"agent.command","command":"PRIVATE_PROMPT"}`))
	req.Header.Set("Content-Type", "application/json")
	handlePolicyEvaluate(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"decision":"confirm"`) {
		t.Fatal(w.Body.String())
	}
	w = httptest.NewRecorder()
	handlePolicyAudit(w, httptest.NewRequest("GET", "/api/policy/audit", nil))
	if strings.Contains(w.Body.String(), "PRIVATE_PROMPT") || !strings.Contains(w.Body.String(), `"dry_run":true`) {
		t.Fatal(w.Body.String())
	}
	if err := putBytes(bkState, policyStateKey, []byte("corrupt")); err != nil {
		t.Fatal(err)
	}
	if evaluatePolicy(policy.Input{Subject: "agent.command", Fallback: policy.Allow}, false).Decision != policy.Deny {
		t.Fatal("corrupt policy failed open")
	}
}

func TestPhase4bStandaloneCanonicalTask(t *testing.T) {
	m := isolatePhase4b(t)
	savePolicyRules(t, policy.Rule{ID: "terminal-confirm", Scope: "machine", ScopeID: "local", Subject: "node.terminal", Decision: policy.Confirm})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- m.authorizePolicy(ctx, policy.Input{Subject: "node.terminal", MachineID: "local", Command: "PRIVATE_COMMAND", Fallback: policy.Allow}, false)
	}()
	var pending RuntimeSession
	for ctx.Err() == nil {
		for id := range allKV(bkRuntimeSessions) {
			s, _ := m.get(id)
			if len(s.PendingRequests) > 0 {
				pending = s
				break
			}
		}
		if pending.ID != "" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if pending.ID == "" {
		t.Fatal("no canonical policy task")
	}
	if err := m.answerRequest(pending.ID, pending.PendingRequests[0].ID, agent.RequestAnswer{Decision: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if task, ok := m.get(pending.ID); !ok || task.Status != "complete" {
		t.Fatal(task)
	}
}

func TestPhase4bBundleBoundaryAndRedaction(t *testing.T) {
	m := isolatePhase4b(t)
	secret := "KNOWN_BUNDLE_SECRET_123"
	m.keys["provider"] = secret
	if err := SetConfigKey("API_KEY", secret); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(LoomHome(), serviceName()+".log"), []byte("PRIVATE_DISCUSSION "+secret+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m.events.Publish(events.Event{Type: events.TaskFailed, Title: "PRIVATE_TITLE", Summary: "PRIVATE_PROMPT"})
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/doctor/bundle", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	handleDoctorBundle(w, req)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatal(w.Code, w.Body.String())
	}
	reader, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range reader.File {
		f, _ := file.Open()
		data, _ := io.ReadAll(f)
		f.Close()
		for _, forbidden := range []string{secret, "PRIVATE_PROMPT", "PRIVATE_DISCUSSION", "PRIVATE_TITLE", "/home/private"} {
			if bytes.Contains(data, []byte(forbidden)) {
				t.Fatalf("%s leaked %s", file.Name, forbidden)
			}
		}
	}
}

func TestPhase4bPendingConfirmationShowsDetailOnlyInMemory(t *testing.T) {
	m := isolatePhase4b(t)
	savePolicyRules(t, policy.Rule{ID: "ask-run", Scope: "global", Subject: "mcp.tool:loom/loom_machine_run", Decision: policy.Confirm})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	detail := gatewayCallDetail("nas", "df -h PRIVATE_PATH", nil)
	go func() {
		done <- m.authorizePolicy(ctx, policy.Input{Subject: "mcp.tool:loom/loom_machine_run", Detail: detail, Fallback: policy.Allow}, false)
	}()
	var pending []pendingPolicyRequest
	for ctx.Err() == nil && len(pending) == 0 {
		pending = m.pendingPolicyRequests()
		time.Sleep(time.Millisecond)
	}
	if len(pending) != 1 || pending[0].Detail != "nas $ df -h PRIVATE_PATH" || pending[0].Subject != "mcp.tool:loom/loom_machine_run" {
		t.Fatal(pending)
	}
	for id, raw := range allKV(bkRuntimeSessions) {
		if strings.Contains(string(raw), "PRIVATE_PATH") {
			t.Fatal("detail stored with", id)
		}
	}
	if err := m.answerRequest(pending[0].SessionID, pending[0].RequestID, agent.RequestAnswer{Decision: "deny"}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil {
		t.Fatal("denied call allowed")
	}
	if left := m.pendingPolicyRequests(); len(left) != 0 {
		t.Fatal(left)
	}
	if got := gatewayCallDetail("", "", json.RawMessage(`{ "cli": "claude" }`)); got != `{"cli":"claude"}` {
		t.Fatal(got)
	}
}

func TestPendingConfirmationNamesTheAgentSession(t *testing.T) {
	m := isolatePhase4b(t)
	savePolicyRules(t, policy.Rule{ID: "ask-run", Scope: "global", Subject: "mcp.tool:loom/loom_machine_run", Decision: policy.Confirm})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		scoped := withSessionScope(ctx, SessionScope{SessionID: "codeman-1", RootID: "codeman-1"})
		done <- m.authorizePolicy(scoped, policy.Input{Subject: "mcp.tool:loom/loom_machine_run", Fallback: policy.Allow}, false)
	}()
	var pending []pendingPolicyRequest
	for ctx.Err() == nil && len(pending) == 0 {
		pending = m.pendingPolicyRequests()
		time.Sleep(time.Millisecond)
	}
	if len(pending) != 1 || pending[0].AgentSession != "codeman-1" {
		t.Fatal(pending)
	}
	if err := m.answerRequest(pending[0].SessionID, pending[0].RequestID, agent.RequestAnswer{Decision: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestMachineRunRefusesLongCommandBeforeApproval(t *testing.T) {
	m := isolatePhase4b(t)
	savePolicyRules(t, policy.Rule{ID: "ask-run", Scope: "global", Subject: "mcp.tool:loom/loom_machine_run", Decision: policy.Confirm})
	raw, _ := json.Marshal(map[string]string{"command": strings.Repeat("x", maxTerminalCommand+1)})
	err := authorizeGatewayTool(context.Background(), "loom_machine_run", "mcp.tool:loom/loom_machine_run", raw)
	if err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatal(err)
	}
	if pending := m.pendingPolicyRequests(); len(pending) != 0 {
		t.Fatal(pending)
	}
}
