package agentengine

import (
	"errors"
	"strconv"
	"sync"
	"time"
)

// ApprovalOption is one numbered choice of a CLI dialog.
type ApprovalOption struct {
	N     int    `json:"n"`
	Label string `json:"label"`
	Hint  string `json:"hint,omitempty"`
	// Text: the option takes the user's own words (Type something…).
	Text bool `json:"text,omitempty"`
	// Multi/Checked: a box of a multiple-choice question.
	Multi   bool `json:"multi,omitempty"`
	Checked bool `json:"checked,omitempty"`
}

// Question is one part of a request that asks the user to choose.
type Question struct {
	Header   string           `json:"header,omitempty"`
	Question string           `json:"question"`
	Options  []ApprovalOption `json:"options"`
	Multi    bool             `json:"multiSelect,omitempty"`
}

// Approval is a request a session is waiting on: a permission, a question,
// or an idle prompt (the agent finished and waits for input).
type Approval struct {
	ID          string           `json:"id"`
	SessionID   string           `json:"sessionId"`
	SessionName string           `json:"sessionName,omitempty"`
	Mode        string           `json:"mode,omitempty"`
	Kind        string           `json:"kind"`
	ToolName    string           `json:"toolName,omitempty"`
	ToolSummary string           `json:"toolSummary,omitempty"`
	Message     string           `json:"message,omitempty"`
	Options     []ApprovalOption `json:"options,omitempty"`
	// Questions: every part of a multi-part question, answered at once.
	Questions []Question `json:"questions,omitempty"`
	// Plan: the plan a CLI asks to approve (Markdown).
	Plan string `json:"plan,omitempty"`
	// SessionScope: a choice can apply to this session only.
	SessionScope     bool   `json:"sessionScope,omitempty"`
	AnswerInTerminal bool   `json:"answerInTerminal,omitempty"`
	Context          string `json:"context,omitempty"`
	Source           string `json:"origin,omitempty"`
	CreatedAt        int64  `json:"createdAt"`
	Viewed           bool   `json:"viewed,omitempty"`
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
		changed := len(it.Options) > 0 && !sameOptions(prev.Options, it.Options)
		if len(it.Options) > 0 {
			prev.Options = it.Options
		}
		if len(it.Questions) > 0 && len(prev.Questions) == 0 {
			prev.Questions, changed = it.Questions, true
		}
		if it.Plan != "" && prev.Plan == "" {
			prev.Plan, changed = it.Plan, true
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
	a.raiseHook(&Approval{SessionID: sessionID, Kind: kind, ToolName: tool, ToolSummary: summary, Message: message})
}

// raiseHook records a request reported by a hook, with its options read
// off the screen.
func (a *approvals) raiseHook(it *Approval) {
	it.Source = "hook"
	sessionID, kind := it.SessionID, it.Kind
	if rs := a.e.get(sessionID); rs != nil {
		rs.mu.Lock()
		frame, name := rs.dialog, rs.s.MuxName
		rs.mu.Unlock()
		// The hook can fire before the dialog is drawn: read the screen now,
		// then once more shortly after.
		if frame == "" && name != "" {
			if text, err := rs.tmux().captureText(name); err == nil {
				frame = bottom(text, 40)
			}
		}
		if frame != "" {
			it.Options = parseDialogOptions(frame)
			it.Context = clip(frame, 4000)
			it.SessionScope = sessionScopeHint.MatchString(frame)
		}
		if len(it.Options) == 0 && name != "" {
			go func() {
				time.Sleep(600 * time.Millisecond)
				if text, err := rs.tmux().captureText(name); err == nil {
					f := bottom(text, 40)
					if opts := parseDialogOptions(f); len(opts) > 0 {
						a.raiseScreen(&Approval{SessionID: sessionID, Kind: kind, Options: opts, Context: clip(f, 4000), Source: "screen", SessionScope: sessionScopeHint.MatchString(f)})
					}
				}
			}()
		}
	}
	a.put(it)
}

// raiseScreen records a dialog read off the pane. A request a hook already
// named keeps its identity; the screen only adds its options.
func (a *approvals) raiseScreen(it *Approval) {
	a.mu.Lock()
	prev := a.items[it.SessionID]
	if prev != nil && prev.Source == "hook" && prev.Kind != "idle" {
		changed := false
		if len(it.Options) > 0 && !sameOptions(prev.Options, it.Options) {
			prev.Options, prev.Context = it.Options, it.Context
			changed = true
		}
		if it.SessionScope && !prev.SessionScope {
			prev.SessionScope = true
			changed = true
		}
		c := *prev
		a.mu.Unlock()
		if changed {
			a.e.bus.publish("approval:updated", c)
		}
		return
	}
	a.mu.Unlock()
	a.put(it)
}

func sameOptions(x, y []ApprovalOption) bool {
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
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

// AnswerRequest is an answer to a pending request.
type AnswerRequest struct {
	Action string `json:"action"` // approve | deny | option | text | answers
	Option int    `json:"option"`
	Text   string `json:"text"`
	// Scope "session": apply a menu choice to this session only.
	Scope   string           `json:"scope"`
	Answers []QuestionAnswer `json:"answers"`
}

// answer types the keystrokes for an answer into the dialog.
func (a *approvals) answer(id string, req AnswerRequest) (*Approval, error) {
	a.mu.Lock()
	var it *Approval
	for _, x := range a.items {
		if x.ID == id {
			c := *x
			it = &c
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
	if req.Action == "text" {
		t := oneLine(req.Text)
		if t == "" {
			return nil, &apiError{400, "INVALID_INPUT", "empty answer"}
		}
		if it.Kind != "idle" && it.Kind != "plan" && it.Source != "artifact" {
			// A dialog with a free-text option: type into it.
			for _, o := range it.Options {
				if o.Text {
					req.Action, req.Option = "option", o.N
				}
			}
		}
		if req.Action == "text" {
			if _, err := rs.input(t+"\r", true); err != nil {
				return nil, err
			}
			a.resolve(it.SessionID, "answered")
			return it, nil
		}
	}
	if it.Kind == "idle" && req.Action != "text" {
		return nil, &apiError{400, "INVALID_INPUT", "idle prompts take a text answer"}
	}
	p := profileFor(rs.snapshot().Mode)
	if p == nil {
		return nil, errApprovalGone
	}
	rs.driveMu.Lock()
	defer rs.driveMu.Unlock()
	if it.Source == "artifact" {
		if err := rs.reviewArtifacts(req.Action == "approve" || (req.Action == "option" && req.Option == 1), req.Text); err != nil {
			return nil, err
		}
		a.resolve(it.SessionID, "answered")
		return it, nil
	}
	// The dialog must still be on screen before a key is aimed at it.
	frame := bottom(rs.frame(), 40)
	l := parseList(frame)
	if len(it.Options) > 0 && len(l.Options) == 0 {
		a.resolve(it.SessionID, "gone")
		return nil, &apiError{409, "CONFLICT", "The dialog is no longer on screen"}
	}
	var err error
	switch req.Action {
	case "approve":
		if len(l.Options) > 0 {
			err = rs.pick(p, 1, req.Scope, "")
		} else if !rs.writeRaw("1") {
			err = errNotAccepting
		}
	case "deny":
		if !rs.writeRaw("\x1b") {
			err = errNotAccepting
		}
	case "option":
		ok := false
		for _, o := range it.Options {
			ok = ok || o.N == req.Option
		}
		if !ok {
			return nil, &apiError{400, "INVALID_INPUT", "option is not among the dialog options"}
		}
		err = rs.pick(p, req.Option, req.Scope, req.Text)
	case "answers":
		if len(it.Questions) == 0 {
			return nil, &apiError{400, "INVALID_INPUT", "this request has no questions"}
		}
		err = rs.answerQuestions(p, it, req.Answers)
	default:
		return nil, &apiError{400, "INVALID_INPUT", "unknown action"}
	}
	if err != nil {
		return nil, err
	}
	a.resolve(it.SessionID, "answered")
	return it, nil
}

var errNotAccepting = &apiError{422, "OPERATION_FAILED", "Session is not accepting input"}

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
