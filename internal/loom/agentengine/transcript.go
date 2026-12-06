package agentengine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Block is one entry of a conversation as the Agents interface reads it
// (GET /sessions/:id/last-response?context=full). kind is prompt, response,
// tool or status; tool and detail carry the structured form for richer views.
type Block struct {
	Kind      string     `json:"kind"`
	Label     string     `json:"label,omitempty"`
	Role      string     `json:"role"`
	Text      string     `json:"text"`
	Timestamp string     `json:"timestamp,omitempty"`
	Turn      int        `json:"turn"`
	Queued    bool       `json:"queued,omitempty"`
	Tool      *ToolBlock `json:"tool,omitempty"`
	Phase     string     `json:"phase,omitempty"`
}

// ToolBlock is a tool call with its input and outcome.
type ToolBlock struct {
	ID      string   `json:"id,omitempty"`
	Name    string   `json:"name"`
	Summary string   `json:"summary,omitempty"`
	Input   string   `json:"input,omitempty"`
	Output  string   `json:"output,omitempty"`
	Status  string   `json:"status,omitempty"` // running | done | error
	Exit    *int     `json:"exitCode,omitempty"`
	Files   []string `json:"files,omitempty"`
	StartMs int64    `json:"startedAt,omitempty"`
}

// transcriptParser consumes a transcript line by line and keeps its state,
// so a growing file is only read from where the last read stopped.
type transcriptParser interface {
	line([]byte)
	blocks() []Block
}

type cachedTranscript struct {
	mu     sync.Mutex
	path   string
	ino    uint64
	offset int64
	parser transcriptParser
	used   time.Time
}

var transcriptCache = struct {
	sync.Mutex
	m map[string]*cachedTranscript
}{m: map[string]*cachedTranscript{}}

// readTranscript parses path with a parser made by mk, reusing the parse of
// earlier calls when the file only grew.
func readTranscript(path string, mk func() transcriptParser) ([]Block, error) {
	return readTranscriptKind(path, "blocks", mk)
}

func cachedParser(path, kind string) *cachedTranscript {
	transcriptCache.Lock()
	defer transcriptCache.Unlock()
	return transcriptCache.m[kind+"\x00"+path]
}

func readTranscriptKind(path, kind string, mk func() transcriptParser) ([]Block, error) {
	return readTranscriptSnapshot(path, kind, mk, transcriptParser.blocks)
}

func readTranscriptSnapshot[T any](path, kind string, mk func() transcriptParser, snapshot func(transcriptParser) T) (T, error) {
	var zero T
	key := kind + "\x00" + path
	transcriptCache.Lock()
	c := transcriptCache.m[key]
	if c == nil {
		c = &cachedTranscript{path: path, used: time.Now()}
		transcriptCache.m[key] = c
		if len(transcriptCache.m) > 64 {
			var oldest string
			var at time.Time
			for k, v := range transcriptCache.m {
				if oldest == "" || v.used.Before(at) {
					oldest, at = k, v.used
				}
			}
			delete(transcriptCache.m, oldest)
		}
	}
	c.used = time.Now()
	transcriptCache.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	f, err := os.Open(path)
	if err != nil {
		return zero, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return zero, err
	}
	ino := fileID(st)
	if c.parser == nil || ino != c.ino || st.Size() < c.offset {
		c.parser, c.offset, c.ino = mk(), 0, ino
	}
	if st.Size() > c.offset {
		if _, err := f.Seek(c.offset, io.SeekStart); err != nil {
			return zero, err
		}
		r := bufio.NewReaderSize(io.LimitReader(f, st.Size()-c.offset), 1<<20)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 && line[len(line)-1] == '\n' {
				c.offset += int64(len(line))
				if l := bytes.TrimSpace(line); len(l) > 0 {
					c.parser.line(l)
				}
			}
			if err != nil {
				break // an unterminated last line is read next time
			}
		}
	}
	return snapshot(c.parser), nil
}

// ---------- Claude Code JSONL ----------

type claudeParser struct {
	out        []Block
	turn       int
	userSeen   map[string]bool
	asstSeen   map[string]bool
	toolIndex  map[string]int
	background claudeBackground
}

func newClaudeParser() transcriptParser {
	return &claudeParser{userSeen: map[string]bool{}, asstSeen: map[string]bool{}, toolIndex: map[string]int{}}
}

type claudeEntry struct {
	Type             string          `json:"type"`
	Subtype          string          `json:"subtype"`
	Operation        string          `json:"operation"`
	Content          json.RawMessage `json:"content"`
	Timestamp        string          `json:"timestamp"`
	IsMeta           bool            `json:"isMeta"`
	IsSidechain      bool            `json:"isSidechain"`
	IsCompactSummary bool            `json:"isCompactSummary"`
	Message          struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Attachment *struct {
		Type        string `json:"type"`
		Prompt      string `json:"prompt"`
		CommandMode string `json:"commandMode"`
		Timestamp   string `json:"timestamp"`
		Origin      *struct {
			Kind string `json:"kind"`
		} `json:"origin"`
	} `json:"attachment"`
	ToolUseResult json.RawMessage `json:"toolUseResult"`
}

type claudeContent struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

var claudeSynthetic = regexp.MustCompile(`(?i)^(?:<local-command|<command-name>|<task-notification>|<system-reminder>|<teammate-message\b|Another Claude session sent a message:|Base directory for this skill:|Caveat: The messages below)`)

func claudeContents(raw json.RawMessage) (string, []claudeContent) {
	if len(raw) == 0 {
		return "", nil
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s, nil
	}
	var list []claudeContent
	_ = json.Unmarshal(raw, &list)
	return "", list
}

func (p *claudeParser) pushUser(text, ts string, queued bool) {
	// Consecutive human inputs (a prompt queued while the agent works) share
	// one turn; tool steps in between do not start a new one.
	last := ""
	for i := len(p.out) - 1; i >= 0; i-- {
		if p.out[i].Kind != "tool" {
			last = p.out[i].Role
			break
		}
	}
	if last != "user" {
		p.turn++
	}
	p.out = append(p.out, Block{Kind: "prompt", Label: "Prompt", Role: "user", Text: text, Timestamp: ts, Turn: p.turn, Queued: queued})
	p.userSeen[text] = true
	p.asstSeen = map[string]bool{}
}

func (p *claudeParser) line(l []byte) {
	var e claudeEntry
	if json.Unmarshal(l, &e) != nil || e.IsSidechain {
		return
	}
	switch e.Type {
	case "queue-operation":
		if e.Operation == "enqueue" {
			text, _ := claudeContents(e.Content)
			p.background.notification(text, e.Timestamp)
		}
	case "system":
		switch e.Subtype {
		case "compact_boundary":
			p.out = append(p.out, Block{Kind: "compact", Label: "Compacted", Role: "system", Text: "Conversation compacted", Timestamp: e.Timestamp, Turn: p.turn})
		case "local_command":
			var text string
			_ = json.Unmarshal(e.Content, &text)
			p.localCommand(text, e.Timestamp)
		}
		return
	case "attachment":
		a := e.Attachment
		if a != nil && a.Type == "queued_command" && a.Origin != nil && a.Origin.Kind == "task-notification" {
			p.background.notification(a.Prompt, e.Timestamp)
		}
		if a == nil || a.Type != "queued_command" || a.Origin == nil || a.Origin.Kind != "human" || a.CommandMode != "prompt" {
			return
		}
		text := strings.TrimSpace(a.Prompt)
		if text == "" || claudeSynthetic.MatchString(text) || p.userSeen[text] {
			return
		}
		ts := a.Timestamp
		if ts == "" {
			ts = e.Timestamp
		}
		p.pushUser(text, ts, true)
	case "user":
		str, list := claudeContents(e.Message.Content)
		var texts []string
		if str != "" {
			p.background.notification(str, e.Timestamp)
			texts = append(texts, str)
		}
		for _, c := range list {
			switch c.Type {
			case "text":
				p.background.notification(c.Text, e.Timestamp)
				texts = append(texts, c.Text)
			case "tool_result":
				i, visible := p.toolIndex[c.ToolUseID]
				_, pending := p.background.pending[c.ToolUseID]
				if !visible && !pending {
					continue
				}
				output := toolResultText(c.Content)
				if pending {
					p.background.result(c, e.ToolUseResult, output, e.Timestamp)
				}
				if visible && i < len(p.out) && p.out[i].Tool != nil {
					t := *p.out[i].Tool
					t.Status = "done"
					if c.IsError {
						t.Status = "error"
					}
					t.Output = clip(output, 4000)
					p.out[i].Tool = &t
				}
			}
		}
		text := strings.TrimSpace(strings.Join(texts, "\n"))
		if !e.IsMeta && p.localCommand(text, e.Timestamp) {
			return
		}
		if text == "" || e.IsMeta || e.IsCompactSummary || claudeSynthetic.MatchString(text) || p.userSeen[text] {
			return
		}
		p.pushUser(text, e.Timestamp, false)
	case "assistant":
		_, list := claudeContents(e.Message.Content)
		var texts []string
		for _, c := range list {
			switch c.Type {
			case "text":
				if strings.TrimSpace(c.Text) != "" {
					texts = append(texts, c.Text)
				}
			case "thinking":
				// Claude writes its reasoning in clear for some turns only.
				if t := strings.TrimSpace(c.Thinking); t != "" && p.turn > 0 {
					p.out = append(p.out, Block{Kind: "thinking", Label: "Thinking", Role: "assistant", Text: t, Timestamp: e.Timestamp, Turn: p.turn})
				}
			case "tool_use":
				p.background.call(c, e.Timestamp)
				if p.turn == 0 {
					continue
				}
				if c.Name == "ExitPlanMode" {
					var in struct {
						Plan string `json:"plan"`
					}
					if json.Unmarshal(c.Input, &in) == nil && strings.TrimSpace(in.Plan) != "" {
						p.out = append(p.out, Block{Kind: "plan", Label: "Plan", Role: "assistant", Text: clip(in.Plan, 20000), Timestamp: e.Timestamp, Turn: p.turn})
						continue
					}
				}
				summary := toolSummary(c.Name, c.Input)
				label := c.Name
				if summary != "" {
					label += " · " + summary
				}
				p.toolIndex[c.ID] = len(p.out)
				p.out = append(p.out, Block{Kind: "tool", Label: "Tool", Role: "assistant", Text: label, Timestamp: e.Timestamp, Turn: p.turn,
					Tool: &ToolBlock{ID: c.ID, Name: c.Name, Summary: summary, Input: clip(string(c.Input), 4000), Status: "running", StartMs: parseTime(e.Timestamp)}})
			}
		}
		text := strings.TrimSpace(strings.Join(texts, "\n\n"))
		if text == "" || p.asstSeen[text] {
			return
		}
		p.out = append(p.out, Block{Kind: "response", Label: "Response", Role: "assistant", Text: text, Timestamp: e.Timestamp, Turn: p.turn})
		p.asstSeen[text] = true
		p.userSeen = map[string]bool{}
	}
}

func (p *claudeParser) blocks() []Block { return append([]Block(nil), p.out...) }

var (
	cmdNameRe   = regexp.MustCompile(`(?s)<command-name>\s*(.*?)\s*</command-name>`)
	cmdArgsRe   = regexp.MustCompile(`(?s)<command-args>\s*(.*?)\s*</command-args>`)
	cmdStdoutRe = regexp.MustCompile(`(?s)<local-command-(?:stdout|stderr)>(.*?)</local-command-(?:stdout|stderr)>`)
	bashInRe    = regexp.MustCompile(`(?s)<bash-input>(.*?)</bash-input>`)
	bashOutRe   = regexp.MustCompile(`(?s)<bash-(?:stdout|stderr)>(.*?)</bash-(?:stdout|stderr)>`)
)

// localCommand records a / command or a ! shell command the user ran in
// Claude Code, and the output Claude printed for it. It reports whether
// text was one of them.
func (p *claudeParser) localCommand(text, ts string) bool {
	last := func() *Block {
		if n := len(p.out); n > 0 && p.out[n-1].Kind == "command" {
			return &p.out[n-1]
		}
		return nil
	}
	switch {
	case cmdNameRe.MatchString(text):
		name := cmdNameRe.FindStringSubmatch(text)[1]
		args := ""
		if m := cmdArgsRe.FindStringSubmatch(text); m != nil {
			args = strings.TrimSpace(m[1])
		}
		label := strings.TrimSpace(name + " " + args)
		p.out = append(p.out, Block{Kind: "command", Label: "Command", Role: "user", Text: label, Timestamp: ts, Turn: p.turn,
			Tool: &ToolBlock{Name: name, Input: args, Status: "done", StartMs: parseTime(ts)}})
		return true
	case bashInRe.MatchString(text):
		cmd := strings.TrimSpace(bashInRe.FindStringSubmatch(text)[1])
		p.out = append(p.out, Block{Kind: "command", Label: "Command", Role: "user", Text: "! " + cmd, Timestamp: ts, Turn: p.turn,
			Tool: &ToolBlock{Name: "!", Input: cmd, Status: "done", StartMs: parseTime(ts)}})
		return true
	case cmdStdoutRe.MatchString(text) || bashOutRe.MatchString(text):
		var parts []string
		for _, m := range append(cmdStdoutRe.FindAllStringSubmatch(text, -1), bashOutRe.FindAllStringSubmatch(text, -1)...) {
			if t := strings.TrimSpace(ansiRe.ReplaceAllString(m[1], "")); t != "" {
				parts = append(parts, t)
			}
		}
		if b := last(); b != nil && b.Tool != nil {
			t := *b.Tool
			t.Output = clip(strings.TrimSpace(t.Output+"\n"+strings.Join(parts, "\n")), 8000)
			b.Tool = &t
		}
		return true
	}
	return false
}

func toolResultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s
	}
	var list []claudeContent
	if json.Unmarshal(raw, &list) == nil {
		var parts []string
		for _, c := range list {
			if c.Type == "text" {
				parts = append(parts, c.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func parseTime(ts string) int64 {
	if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		return t.UnixMilli()
	}
	return 0
}

// ---------- Codex rollout JSONL ----------

type codexParser struct {
	modern     []Block // item_completed records (Codex ≥ 0.16x)
	legacy     []Block // event_msg user_message / agent_message
	resp       []Block // response_item messages, last resort
	mTurn      int
	lTurn      int
	rTurn      int
	meta       codexMeta
	lastTok    *codexTokens
	done       bool
	background codexBackground
}

type codexMeta struct {
	ID       string `json:"id"`
	Cwd      string `json:"cwd"`
	Time     string `json:"timestamp"`
	Version  string `json:"cli_version"`
	Model    string
	Effort   string
	Complete int64
}

type codexTokens struct {
	Total struct {
		Input  int64 `json:"input_tokens"`
		Output int64 `json:"output_tokens"`
	} `json:"total_token_usage"`
	Last struct {
		Input int64 `json:"input_tokens"`
	} `json:"last_token_usage"`
	Window int64 `json:"model_context_window"`
}

func newCodexParser() transcriptParser { return &codexParser{} }

var codexInjected = regexp.MustCompile(`(?i)^(?:# AGENTS\.md instructions\b|<environment_context\b|<turn_aborted\b|<codex_internal_context\b|<recommended_plugins\b|<user_instructions\b|# Options\b|<user_shell_command>)`)

func codexText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s
	}
	var list []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return ""
	}
	var parts []string
	for _, c := range list {
		if c.Text != "" && c.Type != "input_image" {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func (p *codexParser) line(l []byte) {
	var e struct {
		Type      string          `json:"type"`
		Timestamp string          `json:"timestamp"`
		Payload   json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(l, &e) != nil {
		return
	}
	var pl struct {
		Type    string          `json:"type"`
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
		Message json.RawMessage `json:"message"`
		Phase   string          `json:"phase"`
		Item    json.RawMessage `json:"item"`
		Name    string          `json:"name"`
		CallID  string          `json:"call_id"`
		Input   string          `json:"input"`
		Output  json.RawMessage `json:"output"`
		Info    *codexTokens    `json:"info"`
		Model   string          `json:"model"`
		Collab  *struct {
			Settings struct {
				Model  string `json:"model"`
				Effort string `json:"reasoning_effort"`
			} `json:"settings"`
		} `json:"collaboration_mode"`
		CompletedAt int64 `json:"completed_at"`
	}
	_ = json.Unmarshal(e.Payload, &pl)
	ts := e.Timestamp
	switch e.Type {
	case "session_meta":
		if p.meta.ID == "" {
			_ = json.Unmarshal(e.Payload, &p.meta)
		}
	case "turn_context":
		if pl.Model != "" {
			p.meta.Model = pl.Model
		}
		if pl.Collab != nil && pl.Collab.Settings.Effort != "" {
			p.meta.Effort = pl.Collab.Settings.Effort
		}
	case "event_msg":
		switch pl.Type {
		case "token_count":
			if pl.Info != nil {
				p.lastTok = pl.Info
			}
		case "task_started":
			p.done = false
		case "task_complete", "turn_aborted":
			p.done = true
			p.meta.Complete = time.Now().UnixMilli()
			var tc struct {
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
				Reason string `json:"reason"`
			}
			_ = json.Unmarshal(e.Payload, &tc)
			msg := ""
			if tc.Error != nil {
				msg = tc.Error.Message
			} else if pl.Type == "turn_aborted" && tc.Reason != "" && tc.Reason != "interrupted" {
				msg = "Turn aborted: " + tc.Reason
			}
			if msg = strings.TrimSpace(msg); msg != "" {
				b := Block{Kind: "response", Label: "Error", Role: "assistant", Text: "⚠️ " + msg, Timestamp: ts, Phase: "error"}
				if len(p.modern) > 0 || len(p.resp) == 0 {
					b.Turn = p.mTurn
					p.modern = append(p.modern, b)
				}
				if len(p.resp) > 0 {
					b.Turn = p.rTurn
					p.resp = append(p.resp, b)
				}
				b.Turn = p.lTurn
				p.legacy = append(p.legacy, b)
			}
		case "user_message":
			if t := strings.TrimSpace(codexText(pl.Message)); t != "" && !codexInjected.MatchString(t) {
				p.lTurn++
				p.legacy = append(p.legacy, Block{Kind: "prompt", Label: "Prompt", Role: "user", Text: t, Timestamp: ts, Turn: p.lTurn})
			}
		case "agent_message":
			if t := strings.TrimSpace(codexText(pl.Message)); t != "" {
				p.legacy = append(p.legacy, Block{Kind: "response", Label: "Response", Role: "assistant", Text: t, Timestamp: ts, Turn: p.lTurn, Phase: pl.Phase})
			}
		case "item_completed":
			p.item(pl.Item, ts)
		}
	case "response_item":
		switch pl.Type {
		case "custom_tool_call":
			if pl.Name == "exec" {
				p.background.call(pl.CallID, pl.Input, ts)
			}
		case "custom_tool_call_output":
			p.background.result(pl.CallID, pl.Output)
		}
		if pl.Type == "message" && (pl.Role == "user" || pl.Role == "assistant") {
			t := strings.TrimSpace(codexText(pl.Content))
			if t == "" || (pl.Role == "user" && codexInjected.MatchString(t)) {
				return
			}
			if pl.Role == "user" {
				p.rTurn++
				p.resp = append(p.resp, Block{Kind: "prompt", Label: "Prompt", Role: "user", Text: t, Timestamp: ts, Turn: p.rTurn})
			} else {
				p.resp = append(p.resp, Block{Kind: "response", Label: "Response", Role: "assistant", Text: t, Timestamp: ts, Turn: p.rTurn})
			}
		}
	}
}

func (p *codexParser) item(raw json.RawMessage, ts string) {
	var it struct {
		Type      string                     `json:"type"`
		ID        string                     `json:"id"`
		Content   json.RawMessage            `json:"content"`
		Phase     string                     `json:"phase"`
		Command   json.RawMessage            `json:"command"`
		Output    string                     `json:"aggregated_output"`
		Exit      *int                       `json:"exit_code"`
		Status    string                     `json:"status"`
		ProcessID string                     `json:"process_id"`
		Source    string                     `json:"source"`
		Changes   map[string]json.RawMessage `json:"changes"`
		Path      string                     `json:"path"`
		Server    string                     `json:"server"`
		Tool      string                     `json:"tool"`
		Query     string                     `json:"query"`
		Summary   []string                   `json:"summary_text"`
		Text      string                     `json:"text"`
	}
	if json.Unmarshal(raw, &it) != nil {
		return
	}
	switch it.Type {
	case "UserMessage":
		t := strings.TrimSpace(codexText(it.Content))
		if t == "" || codexInjected.MatchString(t) {
			return
		}
		p.mTurn++
		p.modern = append(p.modern, Block{Kind: "prompt", Label: "Prompt", Role: "user", Text: t, Timestamp: ts, Turn: p.mTurn})
	case "Plan":
		if t := strings.TrimSpace(it.Text); t != "" {
			p.modern = append(p.modern, Block{Kind: "plan", Label: "Plan", Role: "assistant", Text: clip(t, 20000), Timestamp: ts, Turn: p.mTurn})
		}
	case "ContextCompaction":
		p.modern = append(p.modern, Block{Kind: "compact", Label: "Compacted", Role: "system", Text: "Conversation compacted", Timestamp: ts, Turn: p.mTurn})
	case "ImageView":
		path := strings.TrimPrefix(it.Path, "file://")
		p.modern = append(p.modern, Block{Kind: "tool", Label: "Tool", Role: "assistant", Text: "View image · " + path, Timestamp: ts, Turn: p.mTurn,
			Tool: &ToolBlock{ID: it.ID, Name: "ViewImage", Summary: path, Files: []string{path}, Status: "done"}})
	case "AgentMessage":
		if t := strings.TrimSpace(codexText(it.Content)); t != "" && !strings.HasPrefix(t, "<proposed_plan>") {
			p.modern = append(p.modern, Block{Kind: "response", Label: "Response", Role: "assistant", Text: t, Timestamp: ts, Turn: p.mTurn, Phase: it.Phase})
		}
	case "Reasoning":
		// Codex keeps a readable summary of its reasoning when the model gives one.
		if t := strings.TrimSpace(strings.Join(it.Summary, "\n\n")); t != "" && p.mTurn > 0 {
			p.modern = append(p.modern, Block{Kind: "thinking", Label: "Thinking", Role: "assistant", Text: t, Timestamp: ts, Turn: p.mTurn})
		}
	case "CommandExecution":
		if it.Source == "unified_exec_startup" && it.Exit != nil {
			p.background.finish(it.ProcessID, ts)
		}
		cmd := codexCommand(it.Command)
		st := "done"
		if it.Exit != nil && *it.Exit != 0 {
			st = "error"
		}
		p.modern = append(p.modern, Block{Kind: "tool", Label: "Tool", Role: "assistant", Text: "Shell · " + clip(cmd, 300), Timestamp: ts, Turn: p.mTurn,
			Tool: &ToolBlock{ID: it.ID, Name: "Shell", Summary: clip(cmd, 400), Output: clip(it.Output, 4000), Status: st, Exit: it.Exit}})
	case "FileChange":
		var files []string
		for f := range it.Changes {
			files = append(files, f)
		}
		sortStrings(files)
		label := "Edit"
		if len(files) == 1 {
			label += " · " + files[0]
		} else if len(files) > 1 {
			label += " · " + files[0] + " (+" + itoa(len(files)-1) + ")"
		}
		p.modern = append(p.modern, Block{Kind: "tool", Label: "Tool", Role: "assistant", Text: label, Timestamp: ts, Turn: p.mTurn,
			Tool: &ToolBlock{ID: it.ID, Name: "Edit", Files: files, Status: "done"}})
	case "McpToolCall":
		p.modern = append(p.modern, Block{Kind: "tool", Label: "Tool", Role: "assistant", Text: "MCP · " + it.Server + "/" + it.Tool, Timestamp: ts, Turn: p.mTurn,
			Tool: &ToolBlock{ID: it.ID, Name: it.Server + "/" + it.Tool, Status: "done"}})
	case "WebSearch":
		p.modern = append(p.modern, Block{Kind: "tool", Label: "Tool", Role: "assistant", Text: "Web search · " + it.Query, Timestamp: ts, Turn: p.mTurn,
			Tool: &ToolBlock{ID: it.ID, Name: "WebSearch", Summary: it.Query, Status: "done"}})
	}
}

func codexCommand(raw json.RawMessage) string {
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		if len(list) >= 3 && (strings.HasSuffix(list[0], "sh") || strings.HasSuffix(list[0], "bash") || strings.HasSuffix(list[0], "zsh")) && (list[1] == "-lc" || list[1] == "-c") {
			return list[2]
		}
		return strings.Join(list, " ")
	}
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

func (p *codexParser) blocks() []Block {
	switch {
	case len(p.modern) > 0:
		return append([]Block(nil), p.modern...)
	case len(p.legacy) > 0:
		return append([]Block(nil), p.legacy...)
	default:
		return append([]Block(nil), p.resp...)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// lastAnswer is the newest assistant response text.
func lastAnswer(blocks []Block) (string, string) {
	for i := len(blocks) - 1; i >= 0; i-- {
		if blocks[i].Kind == "response" {
			return blocks[i].Text, blocks[i].Timestamp
		}
	}
	return "", ""
}

// compactBlocks is the form served to the interface: tool details are kept
// for the newest turns only (older turns keep their one-line steps), so a
// conversation of thousands of tool calls stays light to poll.
func compactBlocks(blocks []Block, detailTurns int) []Block {
	lastTurn := 0
	for _, b := range blocks {
		if b.Turn > lastTurn {
			lastTurn = b.Turn
		}
	}
	out := make([]Block, 0, len(blocks))
	for _, b := range blocks {
		if b.Kind == "thinking" {
			if b.Turn <= lastTurn-detailTurns {
				continue
			}
			b.Text = clip(b.Text, 4000)
		}
		if b.Tool != nil {
			// Older turns keep their prompt and answers; their steps are
			// served on demand (?detail=all), as before.
			if b.Turn <= lastTurn-detailTurns {
				continue
			}
			t := *b.Tool
			t.Input, t.Output = clip(t.Input, 1500), clip(t.Output, 1500)
			b.Tool = &t
			b.Text = clip(b.Text, 240)
		}
		out = append(out, b)
	}
	return out
}
