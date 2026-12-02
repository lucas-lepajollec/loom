package agentengine

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ApprovalOption is one numbered choice of a CLI dialog.
type ApprovalOption struct {
	N     int    `json:"n"`
	Label string `json:"label"`
	Hint  string `json:"hint,omitempty"`
}

// Approval is a request a session is waiting on: a permission, a question,
// or an idle prompt (the agent finished and waits for input).
type Approval struct {
	ID               string           `json:"id"`
	SessionID        string           `json:"sessionId"`
	SessionName      string           `json:"sessionName,omitempty"`
	Mode             string           `json:"mode,omitempty"`
	Kind             string           `json:"kind"`
	ToolName         string           `json:"toolName,omitempty"`
	ToolSummary      string           `json:"toolSummary,omitempty"`
	Message          string           `json:"message,omitempty"`
	Options          []ApprovalOption `json:"options,omitempty"`
	AnswerInTerminal bool             `json:"answerInTerminal,omitempty"`
	Context          string           `json:"context,omitempty"`
	Source           string           `json:"origin,omitempty"`
	CreatedAt        int64            `json:"createdAt"`
	Viewed           bool             `json:"viewed,omitempty"`
}

type approvals struct {
	e     *Engine
	mu    sync.Mutex
	items map[string]*Approval // by session id
	seq   int
}

func newApprovals(e *Engine) *approvals { return &approvals{e: e, items: map[string]*Approval{}} }

func (a *approvals) list() []Approval {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Approval, 0, len(a.items))
	for _, it := range a.items {
		out = append(out, *it)
	}
	return out
}

func (a *approvals) forSession(id string) *Approval {
	a.mu.Lock()
	defer a.mu.Unlock()
	if it := a.items[id]; it != nil {
		c := *it
		return &c
	}
	return nil
}

func (a *approvals) put(it *Approval) {
	a.mu.Lock()
	prev := a.items[it.SessionID]
	if prev != nil && prev.Kind == it.Kind && prev.Source == it.Source && prev.Message == it.Message && prev.ToolSummary == it.ToolSummary {
		// Same dialog seen again: refresh what was parsed, keep the identity.
		changed := len(it.Options) > 0 && len(prev.Options) == 0
		if len(it.Options) > 0 {
			prev.Options = it.Options
		}
		if it.Context != "" {
			prev.Context = it.Context
		}
		c := *prev
		a.mu.Unlock()
		if changed {
			a.e.bus.publish("approval:updated", c)
		}
		return
	}
	a.seq++
	it.ID = "ap-" + strconv.FormatInt(time.Now().UnixMilli(), 36) + "-" + strconv.Itoa(a.seq)
	it.CreatedAt = time.Now().UnixMilli()
	if rs := a.e.get(it.SessionID); rs != nil {
		s := rs.snapshot()
		it.SessionName, it.Mode = s.Name, s.Mode
	}
	a.items[it.SessionID] = it
	c := *it
	a.mu.Unlock()
	if prev != nil {
		a.e.bus.publish("approval:resolved", map[string]any{"id": prev.ID, "sessionId": prev.SessionID, "reason": "superseded"})
	}
	a.e.bus.publish("approval:pending", c)
}

func (a *approvals) resolve(sessionID, reason string) {
	a.mu.Lock()
	it := a.items[sessionID]
	delete(a.items, sessionID)
	a.mu.Unlock()
	if it != nil {
		a.e.bus.publish("approval:resolved", map[string]any{"id": it.ID, "sessionId": sessionID, "reason": reason})
	}
}

func (a *approvals) dropSession(id string) { a.resolve(id, "session") }

// raiseFromHook records a dialog a CLI reported through its hooks.
func (a *approvals) raiseFromHook(sessionID, kind, tool, summary, message string) {
	it := &Approval{SessionID: sessionID, Kind: kind, ToolName: tool, ToolSummary: summary, Message: message, Source: "hook"}
	if rs := a.e.get(sessionID); rs != nil {
		rs.mu.Lock()
		frame, name := rs.dialog, rs.s.MuxName
		rs.mu.Unlock()
		// The hook can fire before the dialog is drawn: read the screen now,
		// then once more shortly after.
		if frame == "" && name != "" {
			if text, err := rs.tmux().captureText(name); err == nil {
				frame = bottom(text, 30)
			}
		}
		if frame != "" {
			it.Options = parseDialogOptions(frame)
			it.Context = clip(frame, 4000)
		}
		if len(it.Options) == 0 && name != "" {
			go func() {
				time.Sleep(600 * time.Millisecond)
				if text, err := rs.tmux().captureText(name); err == nil {
					if opts := parseDialogOptions(bottom(text, 30)); len(opts) > 0 {
						a.raiseFromScreen(sessionID, kind, "", bottom(text, 30), opts, false)
					}
				}
			}()
		}
	}
	a.put(it)
}

// raiseFromScreen records a dialog read off the pane.
func (a *approvals) raiseFromScreen(sessionID, kind, title, frame string, options []ApprovalOption, terminalOnly bool) {
	a.mu.Lock()
	prev := a.items[sessionID]
	a.mu.Unlock()
	if prev != nil && prev.Source == "hook" && prev.Kind != "idle" {
		if len(options) > 0 && len(prev.Options) == 0 {
			a.mu.Lock()
			prev.Options = options
			prev.Context = clip(frame, 4000)
			c := *prev
			a.mu.Unlock()
			a.e.bus.publish("approval:updated", c)
		}
		return
	}
	a.put(&Approval{SessionID: sessionID, Kind: kind, Message: title, ToolSummary: dialogSubject(frame), Options: options, AnswerInTerminal: terminalOnly, Context: clip(frame, 4000), Source: "screen"})
}

// clearScreen resolves a dialog that left the screen.
func (a *approvals) clearScreen(sessionID string) {
	a.mu.Lock()
	it := a.items[sessionID]
	a.mu.Unlock()
	if it != nil && it.Kind != "idle" {
		a.resolve(sessionID, "answered")
	}
}

var errApprovalGone = errors.New("Approval not found or no longer pending")

// answer types the keystrokes for an answer into the dialog.
func (a *approvals) answer(id, action string, option int, text string) (*Approval, error) {
	a.mu.Lock()
	var it *Approval
	for _, x := range a.items {
		if x.ID == id {
			it = x
		}
	}
	a.mu.Unlock()
	if it == nil {
		return nil, errApprovalGone
	}
	if it.AnswerInTerminal {
		return nil, &apiError{400, "INVALID_INPUT", "this dialog must be answered in the terminal"}
	}
	rs := a.e.get(it.SessionID)
	if rs == nil {
		return nil, errApprovalGone
	}
	var keys string
	switch action {
	case "approve":
		if it.Kind == "idle" {
			return nil, &apiError{400, "INVALID_INPUT", "idle prompts take a text answer"}
		}
		keys = "1"
	case "deny":
		if it.Kind == "idle" {
			return nil, &apiError{400, "INVALID_INPUT", "idle prompts take a text answer"}
		}
		keys = "\x1b"
	case "option":
		ok := false
		for _, o := range it.Options {
			ok = ok || o.N == option
		}
		if !ok {
			return nil, &apiError{400, "INVALID_INPUT", "option is not among the dialog options"}
		}
		keys = strconv.Itoa(option)
	case "text":
		t := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r", " "), "\n", " "))
		if t == "" {
			return nil, &apiError{400, "INVALID_INPUT", "empty answer"}
		}
		if _, err := rs.input(t+"\r", true); err != nil {
			return nil, err
		}
		a.resolve(it.SessionID, "answered")
		return it, nil
	default:
		return nil, &apiError{400, "INVALID_INPUT", "unknown action"}
	}
	// The dialog must still be on screen before a key is aimed at it.
	if it.Source == "screen" || len(it.Options) > 0 {
		rs.mu.Lock()
		name := rs.s.MuxName
		rs.mu.Unlock()
		if frame, err := rs.tmux().captureText(name); err == nil && len(it.Options) > 0 && len(parseDialogOptions(bottom(frame, 30))) == 0 {
			a.resolve(it.SessionID, "gone")
			return nil, &apiError{409, "CONFLICT", "The dialog is no longer on screen"}
		}
	}
	if !rs.writeRaw(keys) {
		return nil, &apiError{422, "OPERATION_FAILED", "Session is not accepting input"}
	}
	a.resolve(it.SessionID, "answered")
	return it, nil
}

// viewed acknowledges an idle prompt (a human looked at the session).
func (a *approvals) viewed(sessionID string) string {
	a.mu.Lock()
	it := a.items[sessionID]
	if it == nil || it.Kind != "idle" || it.Viewed {
		a.mu.Unlock()
		return ""
	}
	it.Viewed = true
	c := *it
	a.mu.Unlock()
	a.resolve(sessionID, "viewed")
	return c.ID
}

type apiError struct {
	Status int
	Code   string
	Msg    string
}

func (e *apiError) Error() string { return e.Msg }
