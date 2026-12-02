package nativeagent

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var yesNo = []Option{{"allow", "Allow once"}, {"deny", "Deny"}}

var commandName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_:./-]{0,127}$`)

func (p *protocol) commands(rows any) {
	items := []Option{}
	seen := map[string]bool{}
	for _, value := range arr(rows) {
		row := obj(value)
		name := str(row["name"])
		if name == "" {
			name = str(value)
		}
		name = strings.TrimPrefix(name, "/")
		if !commandName.MatchString(name) || seen[name] {
			continue
		}
		seen[name] = true
		items = append(items, Option{"/" + name, str(row["description"])})
	}
	p.emit(Event{Kind: "commands", Options: items})
}

func (p *protocol) claude(m frame) error {
	switch typ := str(m["type"]); typ {
	case "control_response":
		r := obj(m["response"])
		id := str(r["request_id"])
		op := p.calls[id]
		delete(p.calls, id)
		n, _ := strconv.Atoi(id)
		p.settingReply(n, r["subtype"] == "success")
		if r["subtype"] == "error" {
			if op == "interrupt" {
				p.interruptRequested = false
			}
			if op == "initialize" {
				p.fail(description(r["error"]))
			} else {
				p.event("diagnostic", description(r["error"]))
			}
			return nil
		}
		if op == "initialize" {
			p.commands(obj(r["response"])["commands"])
			p.offer("permissions", str(obj(r["response"])["current_permission_mode"]), "", options("default", "plan"))
			p.setModels(obj(r["response"])["models"], "value", "displayName")
			p.status("ready")
		}
	case "control_request":
		req := obj(m["request"])
		if req["subtype"] == "can_use_tool" {
			if req["tool_name"] == "AskUserQuestion" {
				fields := userFields(obj(req["input"])["questions"], true)
				if len(fields) > 0 {
					p.request(m["request_id"], "question", req, []Option{{"submit", "Submit"}, {"deny", "Decline"}}, "AskUserQuestion", fields...)
					return nil
				}
			}
			p.request(m["request_id"], "can_use_tool", req, yesNo, str(req["tool_name"])+"\n"+description(req["input"]))
			return nil
		}
		p.drift(str(req["subtype"]))
		return p.write(frame{"type": "control_response", "response": frame{"subtype": "error", "request_id": m["request_id"], "error": "Unsupported request in Loom"}})
	case "control_cancel_request":
		for key, q := range p.pending {
			if q.id == m["request_id"] {
				delete(p.pending, key)
				p.emit(Event{Kind: "resolved", Key: key})
			}
		}
	case "stream_event":
		e := obj(m["event"])
		switch str(e["type"]) {
		case "message_start":
			p.claudeMessage = str(obj(e["message"])["id"])
		case "content_block_delta":
			d := obj(e["delta"])
			if d["type"] == "text_delta" && p.claudeMessage != "" {
				key := fmt.Sprintf("%s/%v", p.claudeMessage, e["index"])
				p.streamed[key] = true
				p.emit(Event{Kind: "delta", Key: key, Text: str(d["text"])})
			}
		}
	case "assistant", "user":
		for index, v := range arr(obj(m["message"])["content"]) {
			b := obj(v)
			switch k := str(b["type"]); k {
			case "text":
				if typ == "assistant" {
					key := fmt.Sprintf("%s/%d", str(obj(m["message"])["id"]), index)
					if p.streamed[key] {
						p.emit(Event{Kind: "replace", Key: key, Text: str(b["text"])})
					} else {
						p.event("assistant", str(b["text"]))
					}
				}
			case "thinking":
				p.event("thought", str(b["thinking"]))
			case "tool_use":
				p.emit(Event{Kind: "tool", Key: str(b["id"]), Title: str(b["name"]), Status: "running", Text: description(b["input"])})
			case "tool_result":
				status := "completed"
				if b["is_error"] == true {
					status = "failed"
				}
				p.emit(Event{Kind: "tool", Key: str(b["tool_use_id"]), Status: status, Text: description(b["content"])})
			default:
				p.drift(k)
			}
		}
	case "result":
		if id := str(m["session_id"]); id != "" {
			p.identify(id)
		}
		reason := str(m["subtype"])
		// Claude can finish a canceled HTTP request with an empty result and
		// bookkeeping diagnostics instead of an explicit canceled status.
		cancelled := p.interruptRequested && m["is_error"] == true && str(m["result"]) == ""
		for _, detail := range arr(m["errors"]) {
			if !strings.HasPrefix(str(detail), "[ede_diagnostic] result_type=user ") {
				cancelled = false
			}
		}
		if cancelled {
			reason = "interrupted"
		} else if m["is_error"] == true {
			detail := description(m["result"])
			if detail == "" {
				detail = description(m["errors"])
			}
			if detail == "" {
				detail = str(m["subtype"])
			}
			p.event("error", detail)
		}
		if m["usage"] != nil {
			p.event("usage", description(m["usage"]))
		}
		p.finish(reason)
	case "system":
		if sub := str(m["subtype"]); sub == "init" {
			if id := str(m["session_id"]); id != "" {
				p.identify(id)
			}
			p.event("model", str(m["model"]))
			if cmds, ok := m["slash_commands"]; ok {
				p.commands(cmds)
			}
		} else if sub != "" {
			p.event("progress", sub)
		}
	case "rate_limit_event":
		p.event("usage", description(m["rate_limit_info"]))
	case "keep_alive": // Transport heartbeat.
	default:
		p.drift(typ)
	}
	return nil
}

func (p *protocol) codexResponse(op string, r frame) error {
	switch op {
	case "initialize":
		if e := p.write(frame{"method": "initialized"}); e != nil {
			return e
		}
		if e := p.rpc("model/list", frame{}); e != nil {
			return e
		}
		args := frame{"cwd": p.session.Dir}
		if p.approvalPolicy != "" {
			args["approvalPolicy"] = p.approvalPolicy
		}
		if p.session.Model != "" {
			args["model"] = p.session.Model
		}
		if p.nativeID != "" {
			args["threadId"] = p.nativeID
			return p.rpc("thread/resume", args)
		}
		return p.rpc("thread/start", args)
	case "thread/start", "thread/resume":
		id := str(obj(r["thread"])["id"])
		if id == "" {
			p.fail("Missing Codex thread ID")
			return nil
		}
		p.identify(id)
		p.event("model", str(r["model"]))
		p.offer("permissions", str(r["approvalPolicy"]), "", options("on-request", "untrusted", "never"))
		p.status("ready")
	case "model/list":
		p.setModels(r["data"], "id", "displayName")
		for _, row := range arr(r["data"]) {
			m := obj(row)
			if m["isDefault"] == true && p.session.Model == "" || p.session.Model != "" && str(m["id"]) == p.session.Model {
				var levels []Option
				for _, level := range arr(m["supportedReasoningEfforts"]) {
					v := str(obj(level)["reasoningEffort"])
					if v != "" {
						levels = append(levels, Option{v, v})
					}
				}
				effort := p.session.Effort
				if effort == "" {
					effort = str(m["defaultReasoningEffort"])
				}
				p.offer("effort", effort, "", levels)
			}
		}
	case "turn/start":
		p.turn = str(obj(r["turn"])["id"])
	}
	return nil
}
func (p *protocol) codexMessage(method string, id any, request bool, v frame) error {
	if request {
		switch method {
		case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
			choices := []Option{{"accept", "Allow once"}, {"decline", "Deny"}}
			if list := arr(v["availableDecisions"]); list != nil {
				choices = nil
				for _, decision := range list {
					switch str(decision) {
					case "accept":
						choices = append(choices, Option{"accept", "Allow once"})
					case "decline", "cancel":
						choices = append(choices, Option{str(decision), str(decision)})
					}
				}
			}
			if len(choices) == 0 {
				return p.unsupported(id, method)
			}
			p.request(id, method, v, choices, description(v))
		case "item/permissions/requestApproval":
			p.request(id, method, v, yesNo, description(v["permissions"]))
		case "item/tool/requestUserInput":
			fields := userFields(v["questions"], false)
			if len(fields) == 0 {
				return p.unsupported(id, method)
			}
			p.request(id, method, v, []Option{{"submit", "Submit"}}, "", fields...)
		case "mcpServer/elicitation/request":
			choices := []Option{{"decline", "Decline"}, {"cancel", "Cancel"}}
			fields, ok := formFields(obj(v["requestedSchema"]))
			if ok {
				choices = append([]Option{{"accept", "Accept"}}, choices...)
			}
			text := str(v["message"])
			if url := str(v["url"]); url != "" {
				text += "\n" + url
			}
			p.request(id, method, v, choices, text, fields...)
		default:
			return p.unsupported(id, method)
		}
		return nil
	}
	switch method {
	case "turn/started":
		p.turn = str(obj(v["turn"])["id"])
	case "turn/completed":
		turn := obj(v["turn"])
		if err := turn["error"]; err != nil {
			p.event("error", description(err))
		}
		p.finish(str(turn["status"]))
	case "item/agentMessage/delta":
		key := str(v["itemId"])
		p.streamed[key] = true
		p.emit(Event{Kind: "delta", Text: str(v["delta"]), Key: key})
	case "item/completed":
		item := obj(v["item"])
		switch kind := str(item["type"]); kind {
		case "userMessage": // Already logged at submission.
		case "agentMessage":
			if p.streamed[str(item["id"])] {
				p.emit(Event{Kind: "replace", Key: str(item["id"]), Text: str(item["text"])})
			} else {
				p.event("assistant", str(item["text"]))
			}
		case "reasoning":
			p.event("thought", description(item["summary"]))
		case "fileChange":
			p.codexTool(item, "completed")
			p.event("diff", description(item["changes"]))
		case "plan":
			p.event("plan", str(item["text"]))
		default:
			p.codexTool(item, "completed")
		}
	case "turn/plan/updated":
		p.plan(v["plan"], "step", str(v["explanation"]))
	case "turn/diff/updated":
		p.event("diff", str(v["diff"]))
	case "thread/tokenUsage/updated":
		p.event("usage", description(v["tokenUsage"]))
	case "serverRequest/resolved":
		for key, q := range p.pending {
			if fmt.Sprint(q.id) == fmt.Sprint(v["requestId"]) {
				delete(p.pending, key)
				p.emit(Event{Kind: "resolved", Key: key})
			}
		}
	case "error":
		p.event("error", description(v["error"]))
	case "item/started":
		item := obj(v["item"])
		switch str(item["type"]) {
		case "commandExecution", "mcpToolCall", "dynamicToolCall", "webSearch", "fileChange", "collabAgentToolCall":
			p.codexTool(item, "running")
		}
	case "item/commandExecution/outputDelta":
		p.emit(Event{Kind: "tool_output", Key: str(v["itemId"]), Text: str(v["delta"])})
	case "thread/started", "thread/status/changed", "turn/status/changed", "item/reasoning/summaryTextDelta", "item/reasoning/summaryPartAdded", "item/reasoning/textDelta":
	default:
		p.drift(method)
	}
	return nil
}
func (p *protocol) agyResponse(op string, r frame) error {
	switch op {
	case "initialize":
		if fmt.Sprint(r["protocolVersion"]) != "1" {
			p.fail("Unsupported Antigravity ACP version")
			return nil
		}
		args := frame{"cwd": p.session.Dir, "mcpServers": []any{}}
		if p.nativeID != "" {
			args["sessionId"] = p.nativeID
			return p.rpc("session/load", args)
		}
		return p.rpc("session/new", args)
	case "session/new", "session/load":
		if id := str(r["sessionId"]); id != "" {
			p.identify(id)
		}
		if p.nativeID == "" {
			p.fail("Missing Antigravity session ID")
			return nil
		}
		models := obj(r["models"])
		p.setModels(models["availableModels"], "modelId", "name")
		p.event("model", str(models["currentModelId"]))
		p.offer("model", str(models["currentModelId"]), "", p.models)
		p.agySettings(r)
		p.restoreQueue = []Action{{Kind: "permissions", Text: p.session.mode}, {Kind: "model", Text: p.session.Model}, {Kind: "effort", Text: p.session.Effort}}
		return p.restoreAgySettings()
	case "session/set_model", "session/set_mode", "session/set_config_option":
		if _, ok := r["configOptions"]; ok {
			p.agySettings(r)
		}
		if p.state == "starting" {
			return p.restoreAgySettings()
		}
	case "session/prompt":
		p.finish(str(r["stopReason"]))
	}
	return nil
}
func (p *protocol) agyMessage(method string, id any, request bool, v frame) error {
	if request {
		if method != "session/request_permission" {
			return p.unsupported(id, method)
		}
		var choices []Option
		for _, o := range arr(v["options"]) {
			m := obj(o)
			if s := str(m["optionId"]); s != "" {
				choices = append(choices, Option{s, str(m["name"])})
			}
		}
		if len(choices) == 0 {
			return p.unsupported(id, method)
		}
		p.request(id, method, v, choices, description(v["toolCall"]))
		return nil
	}
	if method != "session/update" {
		p.drift(method)
		return nil
	}
	u := obj(v["update"])
	content := obj(u["content"])
	switch kind := str(u["sessionUpdate"]); kind {
	case "agent_message_chunk":
		if content["type"] == "text" {
			p.emit(Event{Kind: "delta", Key: "agy", Text: str(content["text"])})
		} else {
			p.event("attachment", str(content["type"]))
		}
	case "agent_thought_chunk":
		p.event("thought", str(content["text"]))
	case "tool_call", "tool_call_update":
		p.emit(Event{Kind: "tool", Key: str(u["toolCallId"]), Title: str(u["title"]), Status: str(u["status"]), Text: description(u["content"])})
	case "plan":
		p.plan(u["entries"], "content", "")
	case "usage_update":
		p.event("usage", description(u))
	case "config_option_update":
		p.agySettings(u)
	case "available_commands_update":
		p.commands(u["availableCommands"])
	case "current_mode_update":
		cfg := p.settings["permissions"]
		p.offer("permissions", str(u["currentModeId"]), cfg.remote, cfg.options)
	case "user_message_chunk": // Live user messages were logged at submission.
	default:
		p.drift(kind)
	}
	return nil
}

func (p *protocol) codexTool(item frame, phase string) {
	title := str(item["command"])
	if title == "" {
		title = str(item["tool"])
	}
	if title == "" {
		title = str(item["type"])
	}
	if status := str(item["status"]); status != "" {
		phase = status
	}
	text := description(item["arguments"])
	if text == "" {
		text = description(item["aggregatedOutput"])
	}
	if text == "" {
		text = description(item)
	}
	p.emit(Event{Kind: "tool", Key: str(item["id"]), Title: title, Status: phase, Text: text})
}
func (p *protocol) plan(value any, field, explanation string) {
	e := Event{Kind: "plan", Text: explanation}
	for _, entry := range arr(value) {
		v := obj(entry)
		if text := str(v[field]); text != "" {
			e.Steps = append(e.Steps, Step{Text: text, Status: str(v["status"])})
		}
	}
	if len(e.Steps) == 0 && e.Text == "" {
		e.Text = description(value)
	}
	p.emit(e)
}
