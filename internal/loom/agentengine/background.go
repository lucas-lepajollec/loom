package agentengine

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// BackgroundTask is work that a CLI has reported as running independently of
// the current turn. StartedAt is a Unix timestamp in milliseconds.
type BackgroundTask struct {
	ID          string `json:"id"`
	Command     string `json:"command,omitempty"`
	Description string `json:"description,omitempty"`
	StartedAt   int64  `json:"startedAt"`
	Kind        string `json:"kind"` // shell | agent | other
}

func (e *Engine) BackgroundTasks(id string) ([]BackgroundTask, error) {
	rs := e.get(id)
	if rs == nil {
		return nil, errNotFound
	}
	rs.mu.Lock()
	s, started := *rs.s, rs.startAt
	rs.mu.Unlock()
	empty := []BackgroundTask{}
	if s.Status == "stopped" {
		return empty, nil
	}
	switch s.Mode {
	case "claude":
		path := claudeConversationPath(s)
		if path == "" {
			return empty, nil
		}
		tasks, err := readTranscriptSnapshot(path, "blocks", newClaudeParser, func(p transcriptParser) []BackgroundTask {
			return p.(*claudeParser).background.tasks(started)
		})
		if errors.Is(err, os.ErrNotExist) {
			return empty, nil // Claude writes the transcript with the first prompt.
		}
		return tasks, err
	case "codex":
		if s.TranscriptPath == "" {
			// ActiveTools also lets the engine discover the rollout on first use.
			e.trackConversation(rs)
			s = rs.snapshot()
		}
		if s.TranscriptPath == "" {
			return empty, nil
		}
		return readTranscriptSnapshot(s.TranscriptPath, "blocks", newCodexParser, func(p transcriptParser) []BackgroundTask {
			return p.(*codexParser).background.tasks(started)
		})
	case "antigravity":
		if s.TranscriptPath == "" {
			e.trackAntigravity(rs)
			s = rs.snapshot()
		}
		if s.TranscriptPath == "" {
			return empty, nil
		}
		blocks, _, err := readAntigravity(s.TranscriptPath)
		if err != nil {
			return empty, nil
		}
		for _, b := range blocks {
			if t := b.Tool; t != nil && t.Name == "invoke_subagent" && t.Status == "running" {
				empty = append(empty, BackgroundTask{ID: t.ID, Description: t.Summary, StartedAt: t.StartMs, Kind: "agent"})
			}
		}
		return empty, nil
	case "opencode":
		if s.TranscriptPath == "" || s.ResumeSessionID == "" {
			e.trackOpenCode(rs)
			s = rs.snapshot()
		}
		if s.TranscriptPath != "" && s.ResumeSessionID != "" {
			return openCodeBackgroundTasks(s.TranscriptPath, s.ResumeSessionID)
		}
	}
	return empty, nil
}

// OpenCode 2.x records detached shells and subagent runs in its job table.
// The row is retired when the job's completion is delivered to the session.
func openCodeBackgroundTasks(path, sessionID string) ([]BackgroundTask, error) {
	out := []BackgroundTask{}
	db, closeDB, err := openSQLite(path)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer closeDB()
	root, cols, err := db.tableInfo("job")
	sid, ok := cols["session_id"]
	if err != nil || !ok {
		return out, nil
	}
	err = db.walkColEq(root, sid, sessionID, func(r sqliteRow) bool {
		id := colStr(r, cols, "id")
		if id == "" || colStr(r, cols, "status") != "running" {
			return true
		}
		task := BackgroundTask{ID: id, StartedAt: colInt(r, cols, "time_created"), Description: colStr(r, cols, "title")}
		switch colStr(r, cols, "kind") {
		case "shell":
			task.Kind = "shell"
		case "subagent", "agent":
			task.Kind = "agent"
		default:
			task.Kind = "other"
		}
		out = append(out, task)
		return true
	})
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt < out[j].StartedAt })
	return out, err
}

type backgroundState struct {
	running  map[string]BackgroundTask
	finished map[string]int64
}

func (b *backgroundState) start(id string, task BackgroundTask) {
	if id == "" {
		return
	}
	if at, finished := b.finished[id]; finished && at >= task.StartedAt {
		// The CLI can report completion before delivering the start result.
		return
	}
	if b.running == nil {
		b.running = make(map[string]BackgroundTask)
	}
	if _, running := b.running[id]; !running {
		task.ID = id
		b.running[id] = task
	}
}

func (b *backgroundState) finish(id, timestamp string) {
	if id == "" {
		return
	}
	delete(b.running, id)
	if b.finished == nil {
		b.finished = make(map[string]int64)
	}
	b.finished[id] = parseTime(timestamp)
}

func (b *backgroundState) tasks(start time.Time) []BackgroundTask {
	out := make([]BackgroundTask, 0, len(b.running))
	for _, task := range b.running {
		if task.StartedAt == 0 || task.StartedAt >= start.UnixMilli() {
			out = append(out, task)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt == out[j].StartedAt {
			return out[i].ID < out[j].ID
		}
		return out[i].StartedAt < out[j].StartedAt
	})
	return out
}

type claudeBackground struct {
	backgroundState
	pending map[string]claudeBackgroundCall
}

type claudeBackgroundCall struct {
	task       BackgroundTask
	stopID     string
	background bool
}

func (b *claudeBackground) call(c claudeContent, timestamp string) {
	switch c.Name {
	case "Bash", "Agent", "Task", "Monitor", "TaskStop", "KillShell":
	default:
		return
	}
	var input struct {
		Command         string          `json:"command"`
		Description     string          `json:"description"`
		RunInBackground json.RawMessage `json:"run_in_background"`
		TaskID          string          `json:"task_id"`
		ShellID         string          `json:"shell_id"`
	}
	if c.ID == "" || json.Unmarshal(c.Input, &input) != nil {
		return
	}
	var call claudeBackgroundCall
	call.task.StartedAt = parseTime(timestamp)
	switch c.Name {
	case "Bash":
		call.task.Kind = "shell"
		call.task.Command = clip(input.Command, 400)
		call.background = string(input.RunInBackground) == "true"
	case "Agent", "Task":
		call.task.Kind = "agent"
		call.task.Description = clip(firstNonEmpty(input.Description, c.Name), 400)
	case "Monitor":
		call.task.Kind = "other"
		call.task.Command = clip(input.Command, 400)
		call.task.Description = clip(firstNonEmpty(input.Description, c.Name), 400)
	case "TaskStop", "KillShell":
		call.stopID = firstNonEmpty(input.TaskID, input.ShellID)
	}
	if b.pending == nil {
		b.pending = make(map[string]claudeBackgroundCall)
	}
	b.pending[c.ID] = call
}

var (
	claudeShellStart     = regexp.MustCompile(`^Command running in background with ID:\s*([\w-]+)`)
	claudeAgentID        = regexp.MustCompile(`(?m)^agentId:\s*([\w-]+)`)
	claudeTaskNotice     = regexp.MustCompile(`(?s)<task-notification>(.*?)</task-notification>`)
	claudeTaskNoticeID   = regexp.MustCompile(`<task-id>\s*([\w-]+)\s*</task-id>`)
	claudeTaskNoticeDone = regexp.MustCompile(`<status>\s*(?:completed|failed|stopped|killed)\s*</status>`)
)

func (b *claudeBackground) result(c claudeContent, raw json.RawMessage, output, timestamp string) {
	call := b.pending[c.ToolUseID]
	delete(b.pending, c.ToolUseID)
	if c.IsError {
		return
	}
	if call.stopID != "" {
		b.finish(call.stopID, timestamp)
		return
	}
	var result struct {
		BackgroundTaskID string `json:"backgroundTaskId"`
		AgentID          string `json:"agentId"`
		Status           string `json:"status"`
		TaskID           string `json:"taskId"`
	}
	_ = json.Unmarshal(raw, &result)
	var id string
	switch call.task.Kind {
	case "shell":
		id = result.BackgroundTaskID
		if id == "" && call.background {
			id = firstMatch(claudeShellStart, output)
		}
	case "agent":
		if result.Status == "async_launched" {
			id = result.AgentID
		} else if result.Status == "" && strings.HasPrefix(output, "Async agent launched successfully.") {
			id = firstMatch(claudeAgentID, output)
		}
	case "other":
		id = result.TaskID
	}
	b.start(id, call.task)
}

func (b *claudeBackground) notification(text, timestamp string) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "<task-notification>") {
		return
	}
	for _, notice := range claudeTaskNotice.FindAllStringSubmatch(text, -1) {
		if claudeTaskNoticeDone.MatchString(notice[1]) {
			b.finish(firstMatch(claudeTaskNoticeID, notice[1]), timestamp)
		}
	}
}

func firstMatch(pattern *regexp.Regexp, text string) string {
	if m := pattern.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

type codexBackground struct {
	backgroundState
	pending map[string]BackgroundTask
}

var (
	codexExecCall    = regexp.MustCompile(`\btools\.exec_command\s*\(`)
	codexExecCommand = regexp.MustCompile(`\btools\.exec_command\s*\(\s*\{\s*(?:cmd|"cmd")\s*:\s*("(?:[^"\\]|\\.)*")`)
)

func (b *codexBackground) call(id, code, timestamp string) {
	calls := codexExecCall.FindAllStringIndex(code, 2)
	if id == "" || (len(calls) == 0 && !strings.Contains(code, "tools.write_stdin")) {
		return
	}
	task := BackgroundTask{Kind: "shell", StartedAt: parseTime(timestamp), Description: "Codex exec"}
	// Calls can run arbitrary JavaScript. Only take a command from a literal
	// when there is one start and no polls to confuse it with.
	if len(calls) == 1 && !strings.Contains(code, "tools.write_stdin") {
		if literal := firstMatch(codexExecCommand, code); literal != "" {
			_ = json.Unmarshal([]byte(literal), &task.Command)
			task.Command = clip(task.Command, 400)
		}
	}
	if b.pending == nil {
		b.pending = make(map[string]BackgroundTask)
	}
	b.pending[id] = task
}

func (b *codexBackground) result(id string, raw json.RawMessage) {
	task, ok := b.pending[id]
	if !ok {
		return
	}
	delete(b.pending, id)
	var contents []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &contents) != nil {
		return
	}
	for _, content := range contents {
		if content.Type != "input_text" {
			continue
		}
		var output struct {
			ChunkID   string `json:"chunk_id"`
			SessionID int    `json:"session_id"`
			ExitCode  *int   `json:"exit_code"`
			Label     string `json:"label"`
		}
		if json.Unmarshal([]byte(content.Text), &output) != nil || output.ChunkID == "" || output.SessionID <= 0 || output.ExitCode != nil {
			continue
		}
		if task.Command == "" {
			task.Description = clip(firstNonEmpty(output.Label, "Codex exec"), 400)
		}
		b.start(strconv.Itoa(output.SessionID), task)
	}
}
