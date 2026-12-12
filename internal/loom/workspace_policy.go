package loom

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/events"
	"github.com/lucas-lepajollec/loom/internal/loom/policy"
	agent "github.com/lucas-lepajollec/loom/internal/loom/runtime"
)

const policyStateKey = "capability_policy_v1"

var policySettingsMu sync.Mutex
var policyAudit = &policy.Audit{Capacity: 512}

type policyPendingItem struct {
	SessionID       string
	Request         agent.AgentRequest
	Detail          string
	TerminalRequest string
	CreatedAt       int64
}

func policyDocument() (policy.Document, error) {
	policySettingsMu.Lock()
	defer policySettingsMu.Unlock()
	if !usageVaultAccessStream() {
		return policy.Document{}, errors.New("policy unavailable while vault is locked")
	}
	var d policy.Document
	if raw, ok := getStoreBytes(bkState, policyStateKey); ok && len(raw) > 0 {
		if err := json.Unmarshal(raw, &d); err != nil {
			return d, errors.New("invalid stored policy")
		}
		return d, policy.Validate(d)
	}
	d = policy.Document{Version: 1, Migrated: true, Rules: []policy.Rule{}}
	return d, putStoreJSON(bkState, policyStateKey, d)
}

func evaluatePolicy(in policy.Input, dry bool) policy.Result {
	d, err := policyDocument()
	r := policy.Result{Decision: policy.Deny, Reason: "policy_unavailable"}
	if err == nil {
		r = policy.Evaluate(d.Rules, in)
	}
	policyAudit.Record(in, r, dry)
	return r
}

func (m *runtimeSessions) confirmPolicy(ctx context.Context, in policy.Input, opened ...func(sessionID, requestID string)) error {
	return m.authorizePolicy(ctx, in, false, opened...)
}

func (m *runtimeSessions) authorizePolicy(ctx context.Context, in policy.Input, consent bool, opened ...func(sessionID, requestID string)) error {
	r := evaluatePolicy(in, false)
	if r.Decision == policy.Allow {
		return nil
	}
	if r.Decision == policy.Deny {
		return errors.New("capability denied by policy")
	}
	if consent {
		policyAudit.Record(in, policy.Result{Decision: policy.Allow, Reason: "explicit_consent"}, false)
		return nil
	}
	id := "policy:" + newSessionID()
	req := &agent.AgentRequest{
		ID:           "policy:" + newSessionID(),
		Kind:         "approval",
		Method:       "policy.confirm",
		ApprovalKind: "tool",
		Message:      in.Subject,
		Options:      []agent.RequestOption{{ID: "allow_once", Label: "Allow once"}, {ID: "deny", Label: "Deny"}},
	}
	req.Payload = agent.JSON(struct {
		Subject   string `json:"subject"`
		MachineID string `json:"machine_id,omitempty"`
	}{in.Subject, in.MachineID})

	b := agent.NewRequestBroker(id, func(AgentEvent) bool { return true })
	m.interactionMu.Lock()
	if m.requests == nil {
		m.requests = map[string]*agent.RequestBroker{}
	}
	m.requests[id] = b
	if m.pendingPolicy == nil {
		m.pendingPolicy = map[string]*policyPendingItem{}
	}
	m.pendingPolicy[id] = &policyPendingItem{
		SessionID: id,
		Request:   *req,
		Detail:    in.Detail,
		CreatedAt: time.Now().UnixMilli(),
	}
	m.interactionMu.Unlock()

	m.emitEvent(events.Event{
		Type:         events.TaskWaiting,
		At:           time.Now().UnixMilli(),
		DiscussionID: id,
		RequestID:    req.ID,
		Title:        "Loom",
		Status:       in.Subject,
		Summary:      in.Detail,
	})

	defer func() {
		b.Cancel()
		m.interactionMu.Lock()
		delete(m.requests, id)
		delete(m.pendingPolicy, id)
		m.interactionMu.Unlock()
	}()

	wait, err := b.Open(ctx, AgentEvent{Type: "request.opened", Runtime: "policy", Request: req, Raw: agent.JSON(map[string]string{"subject": in.Subject})})
	if err != nil {
		return err
	}
	if len(opened) > 0 {
		opened[0](id, req.ID)
	}
	a, err := wait(ctx)
	if err != nil {
		return err
	}
	decision := policy.Deny
	if a.Decision == "allow_once" && ctx.Err() == nil && usageVaultAccessStream() {
		decision = policy.Allow
	}
	policyAudit.Record(in, policy.Result{Decision: decision, Reason: "interaction_answer"}, false)
	if decision != policy.Allow {
		return errors.New("policy approval declined or cancelled")
	}
	if evaluatePolicy(in, false).Decision == policy.Deny {
		return errors.New("policy changed: capability denied")
	}
	return nil
}

func handlePolicy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !usageVaultAccess(w) {
		return
	}
	if r.Method == http.MethodGet {
		d, err := policyDocument()
		if err != nil {
			sendJSON(w, 503, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		sendJSON(w, 200, d)
		return
	}
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var d policy.Document
	if !workspaceDecode(w, r, &d) {
		return
	}
	if err := policy.Validate(d); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	d.Migrated = true
	policySettingsMu.Lock()
	err := putStoreJSON(bkState, policyStateKey, d)
	policySettingsMu.Unlock()
	if err != nil {
		sendJSON(w, 503, map[string]any{"ok": false, "error": "policy not saved"})
		return
	}
	sendJSON(w, 200, d)
}

func handlePolicyEvaluate(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) || !usageVaultAccess(w) {
		return
	}
	var req struct {
		policy.Input
	}
	if !workspaceDecode(w, r, &req) {
		return
	}
	in := req.Input
	if !policy.ValidSubject(in.Subject) || strings.Contains(in.Subject, "*") || len(in.Command) > 4096 || len(in.Path) > 4096 || len(in.Operation) > 80 {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "invalid policy input"})
		return
	}
	if in.Fallback == "" {
		in.Fallback = policy.Confirm
	}
	sendJSON(w, 200, evaluatePolicy(in, true))
}

func handlePolicyAudit(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) || !usageVaultAccess(w) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	sendJSON(w, 200, map[string]any{"ok": true, "entries": policyAudit.Snapshot()})
}

func allowControlAction(w http.ResponseWriter, r *http.Request, path string, linked *engineNode) bool {
	in := policy.Input{Subject: "control.action", Operation: path, Fallback: policy.Allow}
	if linked != nil {
		in.MachineID = linked.NodeID
	}
	if evaluatePolicy(in, false).Decision == policy.Deny {
		sendJSON(w, 403, map[string]any{"ok": false, "error": "action denied by policy"})
		return false
	}
	return true
}

type pendingPolicyRequest struct {
	SessionID       string `json:"session_id"`
	RequestID       string `json:"request_id"`
	Subject         string `json:"subject"`
	Detail          string `json:"detail,omitempty"`
	CreatedAt       int64  `json:"created_at"`
	TerminalRequest string `json:"terminal_request_id,omitempty"`
}

func (m *runtimeSessions) pendingPolicyRequests() []pendingPolicyRequest {
	m.interactionMu.Lock()
	defer m.interactionMu.Unlock()
	out := []pendingPolicyRequest{}
	for _, item := range m.pendingPolicy {
		out = append(out, pendingPolicyRequest{
			SessionID:       item.SessionID,
			RequestID:       item.Request.ID,
			Subject:         item.Request.Message,
			Detail:          item.Detail,
			CreatedAt:       item.CreatedAt,
			TerminalRequest: item.TerminalRequest,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].RequestID < out[j].RequestID
	})
	return out
}

func (m *runtimeSessions) pendingRequestByID(sessionID, requestID string) (agent.AgentRequest, bool) {
	m.interactionMu.Lock()
	defer m.interactionMu.Unlock()
	item := m.pendingPolicy[sessionID]
	if item == nil || item.Request.ID != requestID {
		return agent.AgentRequest{}, false
	}
	return item.Request, true
}

func handlePolicyPending(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) || !usageVaultAccess(w) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	sendJSON(w, 200, map[string]any{"ok": true, "requests": workspaceSessions.pendingPolicyRequests()})
}

func pythonEngineControlPath(path string) bool { return false }
