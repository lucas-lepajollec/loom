package agentengine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// claudeSettingsJSON is passed to Claude Code with --settings. Hooks given
// this way apply to this launch only: nothing is written into the user's
// project or Claude configuration.
func (e *Engine) claudeSettingsJSON() string {
	if e.cfg.Exe == "" {
		return ""
	}
	cmd := func(event string) []map[string]any {
		return []map[string]any{{"hooks": []map[string]any{{"type": "command", "command": shellQuote(e.cfg.Exe) + " agent-hook " + event, "timeout": 10}}}}
	}
	notify := func(matcher, event string) map[string]any {
		return map[string]any{"matcher": matcher, "hooks": []map[string]any{{"type": "command", "command": shellQuote(e.cfg.Exe) + " agent-hook " + event, "timeout": 10}}}
	}
	settings := map[string]any{
		"hooks": map[string]any{
			"SessionStart":      cmd("session_start"),
			"UserPromptSubmit":  cmd("prompt_submitted"),
			"Stop":              cmd("stop"),
			"SubagentStop":      cmd("subagent_stop"),
			"PermissionRequest": []map[string]any{{"matcher": "*", "hooks": []map[string]any{{"type": "command", "command": shellQuote(e.cfg.Exe) + " agent-hook permission_request", "timeout": 10}}}},
			"Notification": []map[string]any{
				notify("permission_prompt", "permission_prompt"),
				notify("idle_prompt", "idle_prompt"),
				notify("elicitation_dialog", "elicitation_dialog"),
			},
		},
		"statusLine": map[string]any{"type": "command", "command": shellQuote(e.cfg.Exe) + " agent-hook statusline", "padding": 0},
	}
	b, _ := json.Marshal(settings)
	return string(b)
}

// HookEvent is what `loom agent-hook` posts: the CLI's hook input plus the
// event name and the Loom session the pane belongs to.
type HookEvent struct {
	Event     string          `json:"event"`
	SessionID string          `json:"sessionId"`
	Payload   json.RawMessage `json:"payload"`
}

type claudeHookInput struct {
	SessionID        string          `json:"session_id"`
	TranscriptPath   string          `json:"transcript_path"`
	Cwd              string          `json:"cwd"`
	HookEventName    string          `json:"hook_event_name"`
	Source           string          `json:"source"`
	Message          string          `json:"message"`
	NotificationType string          `json:"notification_type"`
	ToolName         string          `json:"tool_name"`
	ToolInput        json.RawMessage `json:"tool_input"`
	Prompt           string          `json:"prompt"`
	AgentID          string          `json:"agent_id"`
	AgentType        string          `json:"agent_type"`
	Model            struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	} `json:"model"`
	Version    string `json:"version"`
	RateLimits struct {
		FiveHour *rateWindow `json:"five_hour"`
		SevenDay *rateWindow `json:"seven_day"`
	} `json:"rate_limits"`
	Cost struct {
		TotalCostUSD float64 `json:"total_cost_usd"`
	} `json:"cost"`
	ContextWindow struct {
		Size         int64 `json:"context_window_size"`
		TotalInput   int64 `json:"total_input_tokens"`
		TotalOutput  int64 `json:"total_output_tokens"`
		CurrentUsage *struct {
			Input         int64 `json:"input_tokens"`
			CacheCreation int64 `json:"cache_creation_input_tokens"`
			CacheRead     int64 `json:"cache_read_input_tokens"`
		} `json:"current_usage"`
	} `json:"context_window"`
}

var permissionToolRe = regexp.MustCompile(`permission to use (\S+)`)

// HandleHook applies one hook event. It returns the text a statusline hook
// prints.
func (e *Engine) HandleHook(ev HookEvent) (string, error) {
	rs := e.get(ev.SessionID)
	if rs == nil {
		return "", errNotFound
	}
	var in claudeHookInput
	_ = json.Unmarshal(ev.Payload, &in)
	rs.mu.Lock()
	if in.SessionID != "" && rs.s.Mode == "claude" {
		rs.s.ClaudeSessionID = in.SessionID
	}
	if in.TranscriptPath != "" && filepath.IsAbs(in.TranscriptPath) {
		rs.s.TranscriptPath = in.TranscriptPath
	}
	id := rs.s.ID
	rs.mu.Unlock()
	switch ev.Event {
	case "statusline":
		return e.statusline(rs, in), nil
	case "session_start":
		e.publishUpdate(rs)
	case "prompt_submitted":
		rs.mu.Lock()
		rs.working = true
		rs.workSeen = time.Now()
		rs.s.IsWorking = true
		rs.s.Status = "busy"
		rs.s.LastPromptAt = time.Now().UnixMilli()
		rs.mu.Unlock()
		e.approval.resolve(id, "prompt")
		rs.signal("working")
		e.bus.publish("session:working", map[string]any{"id": id})
		e.bus.publish("hook:prompt_submitted", map[string]any{"sessionId": id, "id": id})
		e.markDirty()
	case "stop":
		rs.mu.Lock()
		rs.working = false
		rs.s.IsWorking = false
		rs.s.Status = "idle"
		rs.mu.Unlock()
		a := e.approval.forSession(id)
		if a != nil && a.Kind != "idle" {
			e.approval.resolve(id, "stop")
		}
		e.markDirty()
		// Claude writes its last message just after the Stop hook returns:
		// announce the end of the turn once the transcript has it.
		go func() {
			e.waitTranscriptAnswer(id, 2*time.Second)
			rs.signal("stop")
			rs.signal("idle")
			e.bus.publish("session:idle", map[string]any{"id": id})
			e.bus.publish("hook:stop", map[string]any{"sessionId": id})
			e.bus.publish("session:completion", map[string]any{"sessionId": id, "mode": "claude"})
			time.Sleep(250 * time.Millisecond)
			e.bus.publish("transcript:complete", map[string]any{"sessionId": id})
		}()
	case "subagent_stop":
		e.bus.publish("subagent:completed", map[string]any{"sessionId": id, "agentId": in.AgentID, "agentType": in.AgentType})
	case "permission_request":
		if in.ToolName == "AskUserQuestion" {
			e.approval.raiseHook(&Approval{SessionID: id, Kind: "question", Message: askedQuestion(in.ToolInput), Questions: claudeQuestions(in.ToolInput)})
		} else if in.ToolName == "ExitPlanMode" {
			var plan struct {
				Plan string `json:"plan"`
			}
			_ = json.Unmarshal(in.ToolInput, &plan)
			e.approval.raiseHook(&Approval{SessionID: id, Kind: "plan", ToolName: in.ToolName, Plan: clip(plan.Plan, 20000)})
		} else {
			e.approval.raiseFromHook(id, "permission", in.ToolName, toolSummary(in.ToolName, in.ToolInput), "")
		}
		rs.signal("blocked")
	case "permission_prompt":
		tool := ""
		if m := permissionToolRe.FindStringSubmatch(in.Message); m != nil {
			tool = m[1]
		}
		if a := e.approval.forSession(id); a == nil || a.Kind == "idle" || a.Kind == "menu" {
			e.approval.raiseFromHook(id, "permission", tool, "", in.Message)
		}
		rs.signal("blocked")
	case "elicitation_dialog":
		e.approval.raiseFromHook(id, "question", "", "", in.Message)
		rs.signal("blocked")
	case "idle_prompt":
		if a := e.approval.forSession(id); a == nil {
			e.approval.put(&Approval{SessionID: id, Kind: "idle", Message: in.Message, Source: "hook"})
		}
	}
	return "", nil
}

type rateWindow struct {
	UsedPercentage *float64 `json:"used_percentage"`
	ResetsAt       *float64 `json:"resets_at"`
}

func (w *rateWindow) usage() map[string]any {
	if w == nil || w.UsedPercentage == nil || w.ResetsAt == nil || *w.ResetsAt <= 0 {
		return nil
	}
	used := *w.UsedPercentage
	if used < 0 {
		used = 0
	} else if used > 100 {
		used = 100
	}
	return map[string]any{"usedPercentage": used, "resetAt": int64(*w.ResetsAt * 1000)}
}

// planFromStatus turns the status line's subscription limits into the
// planUsage the interface shows (Claude's 5-hour and 7-day windows).
func (e *Engine) planFromStatus(in claudeHookInput) {
	five, seven := in.RateLimits.FiveHour.usage(), in.RateLimits.SevenDay.usage()
	if five == nil && seven == nil {
		return
	}
	next := map[string]any{}
	for k, v := range e.planUsage() {
		next[k] = v
	}
	changed := false
	for k, v := range map[string]map[string]any{"fiveHour": five, "sevenDay": seven} {
		if v == nil {
			continue
		}
		if old, ok := next[k].(map[string]any); !ok || old["usedPercentage"] != v["usedPercentage"] || old["resetAt"] != v["resetAt"] {
			changed = true
		}
		next[k] = v
	}
	if changed {
		next["updatedAt"] = time.Now().UnixMilli()
		e.SetPlanUsage(next)
	}
}

func (e *Engine) statusline(rs *runtimeSession, in claudeHookInput) string {
	e.planFromStatus(in)
	rs.mu.Lock()
	changed := false
	if name := strings.TrimSpace(in.Model.DisplayName); name != "" && (rs.s.DisplayModel == nil || rs.s.DisplayModel.Model != name) {
		rs.s.DisplayModel = &DisplayModel{Model: name, Source: "statusline"}
		changed = true
	}
	if in.Version != "" && rs.s.CLIVersion != in.Version {
		rs.s.CLIVersion = in.Version
		changed = true
	}
	if (in.RateLimits.FiveHour != nil || in.RateLimits.SevenDay != nil) && !rs.s.Subscription {
		rs.s.Subscription = true
		changed = true
	}
	if in.Cost.TotalCostUSD > 0 && in.Cost.TotalCostUSD != rs.s.TotalCost {
		rs.s.TotalCost = in.Cost.TotalCostUSD
		changed = true
	}
	if cw := in.ContextWindow; cw.Size > 0 {
		if rs.s.ContextWindowSize != cw.Size {
			rs.s.ContextWindowSize = cw.Size
			changed = true
		}
		if cw.TotalInput > 0 {
			rs.s.InputTokens, rs.s.OutputTokens = cw.TotalInput, cw.TotalOutput
		}
		if u := cw.CurrentUsage; u != nil {
			used := u.Input + u.CacheCreation + u.CacheRead
			if used != rs.s.ContextUsed {
				rs.s.ContextUsed = used
				changed = true
			}
		}
	}
	model := ""
	if rs.s.DisplayModel != nil {
		model = rs.s.DisplayModel.Model
	}
	pct := ""
	if rs.s.ContextWindowSize > 0 && rs.s.ContextUsed > 0 {
		pct = fmt.Sprintf(" · %d%%", rs.s.ContextUsed*100/rs.s.ContextWindowSize)
	}
	rs.mu.Unlock()
	if changed {
		e.publishUpdate(rs)
	}
	return model + pct
}

// toolSummary renders a tool call in one line (command, file, URL…).
func toolSummary(tool string, raw json.RawMessage) string {
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return ""
	}
	pick := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := in[k].(string); ok && strings.TrimSpace(v) != "" {
				return v
			}
			for kk, vv := range in {
				if strings.EqualFold(kk, k) {
					if v, ok := vv.(string); ok && strings.TrimSpace(v) != "" {
						return v
					}
				}
			}
		}
		return ""
	}
	var s string
	switch tool {
	case "Bash", "Shell", "shell", "run_command", "exec_command":
		s = pick("command", "cmd", "CommandLine")
	case "Edit", "Write", "MultiEdit", "Read", "NotebookEdit", "List":
		s = pick("file_path", "filePath", "notebook_path", "path", "AbsolutePath", "TargetFile")
	case "WebFetch":
		s = pick("url")
	case "WebSearch":
		s = pick("query")
	case "Grep", "Glob":
		s = pick("pattern")
	case "Task", "Agent":
		s = pick("description", "prompt")
	default:
		s = pick("command", "file_path", "filePath", "path", "url", "query", "pattern", "description", "prompt")
		if s == "" {
			b, _ := json.Marshal(in)
			s = string(b)
		}
	}
	return clip(strings.TrimSpace(strings.ReplaceAll(s, "\n", " ")), 400)
}

// ReadHookKey reads the key a pane uses to post hook events.
func ReadHookKey(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// waitTranscriptAnswer waits until the conversation's last block after the
// newest prompt is an answer, or max elapses.
func (e *Engine) waitTranscriptAnswer(id string, max time.Duration) {
	deadline := time.Now().Add(max)
	for time.Now().Before(deadline) {
		blocks, err := e.Conversation(id)
		if err == nil && len(blocks) > 0 && blocks[len(blocks)-1].Kind == "response" {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// askedQuestion is the first question of an AskUserQuestion call.
func askedQuestion(raw json.RawMessage) string {
	var in struct {
		Questions []struct {
			Question string `json:"question"`
			Header   string `json:"header"`
		} `json:"questions"`
	}
	if json.Unmarshal(raw, &in) != nil || len(in.Questions) == 0 {
		return ""
	}
	return firstNonEmpty(in.Questions[0].Question, in.Questions[0].Header)
}

// questionsFrom reads the questions of Claude's AskUserQuestion and Codex's
// request_user_input: the same shape in both CLIs.
func questionsFrom(raw []byte) []Question {
	var in struct {
		Questions []struct {
			Question string `json:"question"`
			Header   string `json:"header"`
			Multi    bool   `json:"multiSelect"`
			Options  []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	var out []Question
	for _, q := range in.Questions {
		item := Question{Header: clip(q.Header, 80), Question: clip(q.Question, 600), Multi: q.Multi}
		for i, o := range q.Options {
			item.Options = append(item.Options, ApprovalOption{N: i + 1, Label: clip(o.Label, 160), Hint: clip(o.Description, 400)})
		}
		if item.Question != "" {
			out = append(out, item)
		}
	}
	return out
}

func claudeQuestions(raw json.RawMessage) []Question { return questionsFrom(raw) }
