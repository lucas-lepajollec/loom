package nativeagent

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

type question struct {
	fields  []Field
	id      any
	method  string
	params  frame
	choices []Option
}
type protocol struct {
	saveSettings          func(sessionSettings) error
	claudeMessage         string
	interruptRequested    bool
	restoreQueue          []Action
	settings              map[string]setting
	changes               map[int]Action
	approvalPolicy        string
	session               Session
	nativeID, turn, state string
	emit                  func(Event)
	write                 func(frame) error
	sequence              int
	calls                 map[string]string
	pending               map[string]question
	unknown               map[string]bool
	streamed              map[string]bool
	models                []Option
}

func newProtocol(s Session, emit func(Event), write func(frame) error) *protocol {
	return &protocol{settings: map[string]setting{}, changes: map[int]Action{}, session: s, state: "starting", emit: emit, write: write, calls: map[string]string{}, pending: map[string]question{}, unknown: map[string]bool{}, streamed: map[string]bool{}}
}
func (p *protocol) event(kind, text string) { p.emit(Event{Kind: kind, Text: text}) }
func (p *protocol) status(s string)         { p.state = s; p.emit(Event{Kind: "state", Key: s}) }
func (p *protocol) finish(text string) {
	p.interruptRequested = false
	p.pending = map[string]question{}
	p.streamed = map[string]bool{}
	p.turn = ""
	p.event("end", text)
	p.status("ready")
}
func (p *protocol) fail(text string) {
	p.event("error", text)
	p.pending = map[string]question{}
	p.status("failed")
}
func (p *protocol) drift(name string) {
	if !p.unknown[name] && len(p.unknown) < 64 {
		p.unknown[name] = true
		p.event("diagnostic", "Unrecognized CLI event: "+name)
	}
}
func (p *protocol) rpc(method string, params frame) error {
	p.sequence++
	id := strconv.Itoa(p.sequence)
	p.calls[id] = method
	return p.write(frame{"jsonrpc": "2.0", "id": p.sequence, "method": method, "params": params})
}
func (p *protocol) control(sub string, args frame) error {
	p.sequence++
	id := strconv.Itoa(p.sequence)
	p.calls[id] = sub
	if args == nil {
		args = frame{}
	}
	args["subtype"] = sub
	return p.write(frame{"type": "control_request", "request_id": id, "request": args})
}
func (p *protocol) initialize() error {
	switch p.session.Provider {
	case "claude":
		return p.control("initialize", nil)
	case "codex":
		return p.rpc("initialize", frame{"clientInfo": frame{"name": "loom", "title": "Loom", "version": "1"}})
	default:
		return p.rpc("initialize", frame{"protocolVersion": 1, "clientCapabilities": frame{}})
	}
}
func (p *protocol) action(a Action) error {
	switch a.Kind {
	case "send":
		if p.state != "ready" {
			return errors.New("CLI is not ready")
		}
		if strings.TrimSpace(a.Text) == "" || len(a.Text) > 65536 {
			return errors.New("invalid prompt")
		}
		prompt := a.Text
		if len(a.Files) > 0 {
			prompt += "\n\n"
			for _, path := range a.Files {
				prompt += "\n" + strconv.Quote(path)
			}
		}
		var e error
		switch p.session.Provider {
		case "claude":
			id := p.nativeID
			if id == "" {
				id = p.session.ID
			}
			e = p.write(frame{"type": "user", "message": frame{"role": "user", "content": prompt}, "parent_tool_use_id": nil, "session_id": id})
		case "codex":
			args := frame{"threadId": p.nativeID, "input": []frame{{"type": "text", "text": prompt, "text_elements": []any{}}}}
			if p.session.Model != "" {
				args["model"] = p.session.Model
			}
			if p.approvalPolicy != "" {
				args["approvalPolicy"] = p.approvalPolicy
			}
			if p.session.Effort != "" {
				args["effort"] = p.session.Effort
			}
			e = p.rpc("turn/start", args)
		case "antigravity":
			e = p.rpc("session/prompt", frame{"sessionId": p.nativeID, "prompt": []frame{{"type": "text", "text": prompt}}})
		}
		if e != nil {
			return e
		}
		p.event("user", a.Text)
		for _, path := range a.Files {
			p.event("attachment", path)
		}
		p.status("working")
		return nil
	case "interrupt":
		if p.state != "working" {
			return errors.New("no active turn")
		}
		switch p.session.Provider {
		case "claude":
			err := p.control("interrupt", nil)
			p.interruptRequested = err == nil
			return err
		case "codex":
			if p.turn == "" {
				return errors.New("turn is starting")
			}
			return p.rpc("turn/interrupt", frame{"threadId": p.nativeID, "turnId": p.turn})
		default:
			return p.write(frame{"jsonrpc": "2.0", "method": "session/cancel", "params": frame{"sessionId": p.nativeID}})
		}
	case "effort", "permissions":
		return p.configure(a)
	case "answer":
		return p.answer(a)
	case "model":
		if p.state != "ready" {
			return errors.New("CLI is not ready")
		}
		valid := false
		for _, option := range p.models {
			if option.ID == a.Text {
				valid = true
				break
			}
		}
		if !valid {
			return errors.New("unknown model")
		}
		switch p.session.Provider {
		case "claude":
			return p.changeSetting(a, func() error { return p.control("set_model", frame{"model": a.Text}) })
		case "antigravity":
			return p.agyChange(a)
		default:
			p.selected(a)
			p.event("model", a.Text)
			return nil
		}
	}
	return errors.New("unknown action")
}
func (p *protocol) request(id any, method string, params frame, choices []Option, text string, fields ...Field) {
	key := NewID()
	p.pending[key] = question{id: id, method: method, params: params, choices: choices, fields: fields}
	p.emit(Event{Kind: "request", Key: key, Text: text, Options: choices, Fields: fields})
}
func (p *protocol) answer(a Action) error {
	q, ok := p.pending[a.Key]
	if !ok {
		return errors.New("request expired")
	}
	valid := false
	for _, o := range q.choices {
		if o.ID == a.Text {
			valid = true
			break
		}
	}
	if !valid {
		return errors.New("invalid choice")
	}
	var values map[string]any
	if a.Text == "submit" || a.Text == "accept" && len(q.fields) > 0 {
		var e error
		values, e = validateFields(q.fields, a.Values)
		if e != nil {
			return e
		}
	}
	var msg frame
	switch p.session.Provider {
	case "claude":
		val := frame{"behavior": "deny", "message": "Declined in Loom"}
		if a.Text == "allow" {
			val = frame{"behavior": "allow", "updatedInput": q.params["input"]}
		}
		if a.Text == "submit" {
			input := obj(q.params["input"])
			input["answers"] = values
			val = frame{"behavior": "allow", "updatedInput": input}
		}
		msg = frame{"type": "control_response", "response": frame{"subtype": "success", "request_id": q.id, "response": val}}
	case "antigravity":
		msg = frame{"jsonrpc": "2.0", "id": q.id, "result": frame{"outcome": frame{"outcome": "selected", "optionId": a.Text}}}
	case "codex":
		val := frame{"decision": a.Text}
		if q.method == "item/permissions/requestApproval" {
			perms := any(frame{})
			if a.Text == "allow" {
				perms = q.params["permissions"]
			}
			val = frame{"permissions": perms, "scope": "turn"}
		}
		if q.method == "item/tool/requestUserInput" {
			answers := frame{}
			for _, f := range q.fields {
				answers[f.ID] = frame{"answers": a.Values[f.ID]}
			}
			val = frame{"answers": answers}
		}
		if q.method == "mcpServer/elicitation/request" {
			val = frame{"action": a.Text, "content": values, "_meta": nil}
		}
		msg = frame{"jsonrpc": "2.0", "id": q.id, "result": val}
	}
	if e := p.write(msg); e != nil {
		return e
	}
	delete(p.pending, a.Key)
	p.emit(Event{Kind: "resolved", Key: a.Key, Text: a.Text})
	return nil
}
func (p *protocol) receive(m frame) error {
	if p.session.Provider == "claude" {
		return p.claude(m)
	}
	method := str(m["method"])
	params := obj(m["params"])
	id, hasID := m["id"]
	if method == "" && hasID {
		key := fmt.Sprint(id)
		op, ok := p.calls[key]
		if !ok {
			return nil
		}
		delete(p.calls, key)
		n, _ := strconv.Atoi(key)
		p.settingReply(n, m["error"] == nil)
		if e := obj(m["error"]); e != nil {
			msg := op + ": " + str(e["message"])
			if op == "turn/start" || op == "session/prompt" {
				p.event("error", msg)
				p.finish("failed")
			} else if p.session.Provider == "antigravity" && p.state == "starting" && strings.HasPrefix(op, "session/set_") {
				p.fail("Could not restore saved CLI settings: " + msg)
			} else if op == "model/list" || strings.HasPrefix(op, "session/set_") || op == "turn/interrupt" {
				p.event("diagnostic", msg)
			} else {
				p.fail(msg)
			}
			return nil
		}
		r := obj(m["result"])
		if p.session.Provider == "codex" {
			return p.codexResponse(op, r)
		}
		return p.agyResponse(op, r)
	}
	if p.session.Provider == "codex" {
		return p.codexMessage(method, id, hasID, params)
	}
	return p.agyMessage(method, id, hasID, params)
}
func (p *protocol) unsupported(id any, method string) error {
	p.drift(method)
	return p.write(frame{"jsonrpc": "2.0", "id": id, "error": frame{"code": -32601, "message": "Unsupported by Loom: " + method}})
}
func (p *protocol) setModels(rows any, id, label string) {
	p.models = nil
	for _, v := range arr(rows) {
		m := obj(v)
		key := str(m[id])
		if key == "" {
			continue
		}
		name := str(m[label])
		if name == "" {
			name = key
		}
		p.models = append(p.models, Option{key, name})
	}
	p.emit(Event{Kind: "models", Options: p.models})
}
func (p *protocol) identify(id string) { p.nativeID = id; p.emit(Event{Kind: "identity", Text: id}) }
