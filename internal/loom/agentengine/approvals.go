package agentengine

import (
	"errors"
	"fmt"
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
	SessionScope bool `json:"sessionScope,omitempty"`
	// Live state of a menu, re-read from the screen while it stays open:
	// the highlighted option, a ←/→ setting (reasoning effort) and a
	// search field.
	Cursor           *int    `json:"cursor,omitempty"`
	Slider           *Slider `json:"slider,omitempty"`
	Search           *string `json:"search,omitempty"`
	More             []int   `json:"more,omitempty"`
	Tabs             *Tabs   `json:"tabs,omitempty"`
	AnswerInTerminal bool    `json:"answerInTerminal,omitempty"`
	Context          string  `json:"context,omitempty"`
	Source           string  `json:"origin,omitempty"`
	CreatedAt        int64   `json:"createdAt"`
	Viewed           bool    `json:"viewed,omitempty"`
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
	if prev != nil && prev.Kind == "menu" && it.Kind == "menu" && prev.Source == "screen" && it.Source == "screen" {
		// A menu keeps its card from one level to the next (model, then its
		// reasoning level): only what is on screen changes.
		changed := prev.Message != it.Message || !sameOptions(prev.Options, it.Options) || !sameInt(prev.Cursor, it.Cursor) ||
			!sameSlider(prev.Slider, it.Slider) || !sameStr(prev.Search, it.Search) || prev.SessionScope != it.SessionScope || prev.ToolSummary != it.ToolSummary || fmt.Sprint(prev.More) != fmt.Sprint(it.More) || fmt.Sprint(prev.Tabs) != fmt.Sprint(it.Tabs)
		prev.Message, prev.Options, prev.Cursor, prev.Slider, prev.Search, prev.More, prev.Tabs = it.Message, it.Options, it.Cursor, it.Slider, it.Search, it.More, it.Tabs
		prev.SessionScope, prev.ToolSummary, prev.Context, prev.AnswerInTerminal = it.SessionScope, it.ToolSummary, it.Context, it.AnswerInTerminal
		c := *prev
		a.mu.Unlock()
		if changed {
			a.e.bus.publish("approval:updated", c)
		}
		return
	}
	if prev != nil && prev.Kind == it.Kind && prev.Source == it.Source && prev.Message == it.Message && prev.ToolSummary == it.ToolSummary {
		// Same dialog seen again: refresh what was parsed, keep the identity.
		// A dialog first caught mid-draw had no options yet: once they are
		// on screen, it can be answered from Loom.
		changed := len(it.Options) > 0 && !sameOptions(prev.Options, it.Options)
		if len(it.Options) > 0 {
			prev.Options = it.Options
			if prev.AnswerInTerminal && !it.AnswerInTerminal {
				prev.AnswerInTerminal, changed = false, true
			}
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

// answered resolves a request Loom has just answered, and remembers the
// dialog then on screen so that it is not raised again while the CLI clears it.
func (a *approvals) answered(sessionID string) {
	if rs := a.e.get(sessionID); rs != nil {
		rs.mu.Lock()
		rs.answeredSig, rs.answeredAt = rs.dialogSig, time.Now()
		rs.dialog = ""
		rs.mu.Unlock()
	}
	a.resolve(sessionID, "answered")
}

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
			a.answered(it.SessionID)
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
		a.answered(it.SessionID)
		return it, nil
	}
	// The dialog must still be on screen before a key is aimed at it.
	frame := bottom(rs.pickerFrame(p), 40)
	l := p.parseScreenList(frame)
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
		if p.ID == "opencode" && openCodePermission.MatchString(anyEscRe.ReplaceAllString(frame, "")) {
			err = rs.pick(p, 3, "", "")
		} else if !rs.writeRaw("\x1b") {
			err = errNotAccepting
		}
	case "option":
		ok := false
		for _, o := range it.Options {
			if o.N != req.Option {
				continue
			}
			ok = !p.ScreenAnswers
			for _, current := range l.Options {
				if current.N == o.N && current.Label == o.Label {
					ok = true
				}
			}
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
	if p.ID == "pi" && piProjectTrust.MatchString(frame) {
		trusted := req.Action == "approve"
		for _, opt := range l.Options {
			if req.Action == "option" && opt.N == req.Option {
				trusted = strings.HasPrefix(opt.Label, "Trust")
			}
		}
		rs.mu.Lock()
		rs.piProjectTrusted = &trusted
		rs.mu.Unlock()
	}
	if it.Kind == "menu" && req.Action != "deny" {
		// The next level of the menu, or nothing: the screen tells.
		return it, nil
	}
	a.answered(it.SessionID)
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

func sameInt(x, y *int) bool    { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
func sameStr(x, y *string) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
func sameSlider(x, y *Slider) bool {
	if (x == nil) != (y == nil) {
		return false
	}
	return x == nil || (x.Label == y.Label && x.Current == y.Current && strings.Join(x.Values, ",") == strings.Join(y.Values, ","))
}

// menuKeys are the keys a menu card may forward to the CLI, as the
// terminal would: move, adjust, confirm, go back, type a search.
var menuKeys = map[string]bool{"Up": true, "Down": true, "Left": true, "Right": true, "Enter": true, "Escape": true,
	"Tab": true, "BTab": true, "BSpace": true, "Space": true, "PageUp": true, "PageDown": true, "Home": true, "End": true}

// keys forwards keys to the menu on screen and returns it as re-read.
func (a *approvals) keys(id string, keys []string, text string) (*Approval, error) {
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
	if it.Kind != "menu" || it.Source != "screen" || it.AnswerInTerminal {
		return nil, &apiError{400, "INVALID_INPUT", "only an open menu takes keys"}
	}
	if len(keys) > 24 || len([]rune(text)) > 80 {
		return nil, &apiError{400, "INVALID_INPUT", "too many keys"}
	}
	for _, k := range keys {
		single := len(k) == 1 && ((k[0] >= '0' && k[0] <= '9') || (k[0] >= 'a' && k[0] <= 'z') || (k[0] >= 'A' && k[0] <= 'Z'))
		if !menuKeys[k] && !single {
			return nil, &apiError{400, "INVALID_INPUT", "key not allowed: " + k}
		}
	}
	rs := a.e.get(it.SessionID)
	if rs == nil {
		return nil, errApprovalGone
	}
	rs.driveMu.Lock()
	rs.keys(keys...)
	if t := oneLine(text); t != "" {
		rs.typeText(t)
	}
	rs.driveMu.Unlock()
	rs.refreshDialog()
	if cur := a.forSession(it.SessionID); cur != nil {
		return cur, nil
	}
	return &Approval{ID: it.ID, SessionID: it.SessionID, Kind: "menu"}, nil
}
