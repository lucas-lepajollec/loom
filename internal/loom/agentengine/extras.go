package agentengine

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------- activity ----------

type activityEvent struct {
	ID        string `json:"id"`
	Timestamp int64  `json:"timestamp"`
	Title     string `json:"title"`
	Details   string `json:"details,omitempty"`
	Severity  string `json:"severity"`
}

// RunSummary is the activity timeline of a session.
func (e *Engine) RunSummary(id string) (map[string]any, error) {
	s, ok := e.Session(id)
	if !ok {
		return nil, errNotFound
	}
	blocks, _ := e.Conversation(id)
	events := []activityEvent{{ID: "created", Timestamp: s.CreatedAt, Title: "Session created", Details: s.WorkingDir, Severity: "info"}}
	tools := 0
	for i, b := range blocks {
		ts := parseTime(b.Timestamp)
		switch b.Kind {
		case "prompt":
			events = append(events, activityEvent{ID: "p" + itoa(i), Timestamp: ts, Title: "Prompt", Details: clip(b.Text, 200), Severity: "info"})
		case "tool":
			tools++
			sev := "info"
			if b.Tool != nil && b.Tool.Status == "error" {
				sev = "warning"
			}
			events = append(events, activityEvent{ID: "t" + itoa(i), Timestamp: ts, Title: clip(b.Text, 120), Severity: sev})
		case "response":
			events = append(events, activityEvent{ID: "r" + itoa(i), Timestamp: ts, Title: "Response", Details: clip(b.Text, 200), Severity: "success"})
		}
	}
	if s.LastError != "" {
		events = append(events, activityEvent{ID: "err", Timestamp: s.LastActivityAt, Title: "Error", Details: s.LastError, Severity: "error"})
	}
	if len(events) > 400 {
		events = events[len(events)-400:]
	}
	return map[string]any{"summary": map[string]any{"events": events, "toolCalls": tools}}, nil
}

// ---------- Claude subagents ----------

type subagent struct {
	AgentID       string `json:"agentId"`
	Description   string `json:"description,omitempty"`
	AgentType     string `json:"agentType,omitempty"`
	Model         string `json:"model,omitempty"`
	Status        string `json:"status"`
	ToolCallCount int    `json:"toolCallCount"`
	StartedAt     int64  `json:"startedAt,omitempty"`
	SessionID     string `json:"sessionId"`
	path          string
}

func (e *Engine) subagentDir(s Session) string {
	if s.TranscriptPath == "" {
		return ""
	}
	return strings.TrimSuffix(s.TranscriptPath, ".jsonl") + string(filepath.Separator) + "subagents"
}

// Subagents lists the subagents a Claude session started.
func (e *Engine) Subagents(id string) ([]subagent, error) {
	s, ok := e.Session(id)
	if !ok {
		return nil, errNotFound
	}
	out := []subagent{}
	dir := e.subagentDir(s)
	if dir == "" {
		return out, nil
	}
	metas, _ := filepath.Glob(filepath.Join(dir, "agent-*.meta.json"))
	for _, m := range metas {
		var meta struct {
			AgentType   string `json:"agentType"`
			Description string `json:"description"`
			Model       string `json:"pickedEffortModel"`
			Finished    bool   `json:"finished"`
		}
		b, err := os.ReadFile(m)
		if err != nil || json.Unmarshal(b, &meta) != nil {
			continue
		}
		agent := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(m), "agent-"), ".meta.json")
		sa := subagent{AgentID: agent, Description: meta.Description, AgentType: meta.AgentType, Model: meta.Model, Status: "completed", SessionID: id,
			path: strings.TrimSuffix(m, ".meta.json") + ".jsonl"}
		if !meta.Finished {
			sa.Status = "active"
		}
		if st, err := os.Stat(sa.path); err == nil {
			sa.StartedAt = st.ModTime().UnixMilli()
			if blocks, err := readTranscript(sa.path, newSidechainParser); err == nil {
				for _, b := range blocks {
					if b.Kind == "tool" {
						sa.ToolCallCount++
					}
				}
			}
		}
		out = append(out, sa)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt > out[j].StartedAt })
	return out, nil
}

// SubagentTranscript renders one subagent's conversation as text lines.
func (e *Engine) SubagentTranscript(agentID string) (map[string]any, error) {
	e.mu.RLock()
	ids := append([]string(nil), e.order...)
	e.mu.RUnlock()
	for _, id := range ids {
		list, _ := e.Subagents(id)
		for _, a := range list {
			if a.AgentID != agentID {
				continue
			}
			blocks, err := readTranscript(a.path, newSidechainParser)
			if err != nil {
				return nil, err
			}
			var lines []string
			for _, b := range blocks {
				switch b.Kind {
				case "prompt":
					lines = append(lines, "▶ "+b.Text, "")
				case "tool":
					lines = append(lines, "⚙ "+b.Text)
				case "response":
					lines = append(lines, "", b.Text, "")
				}
			}
			return map[string]any{"formatted": lines, "agentId": agentID}, nil
		}
	}
	return nil, errNotFound
}

// sidechainParser reads a subagent transcript (every row is a sidechain).
type sidechainParser struct{ claudeParser }

func newSidechainParser() transcriptParser {
	p := newClaudeParser().(*claudeParser)
	return &sidechainParser{*p}
}

func (p *sidechainParser) line(l []byte) {
	l = []byte(strings.Replace(string(l), `"isSidechain":true`, `"isSidechain":false`, 1))
	p.claudeParser.line(l)
}

// ---------- unified history ----------

// HistoryRow is a past conversation that can be resumed.
type HistoryRow struct {
	SessionID       string   `json:"sessionId"`
	Mode            string   `json:"mode"`
	Name            string   `json:"name,omitempty"`
	Title           string   `json:"title,omitempty"`
	WorkingDir      string   `json:"workingDir"`
	ClaudeSessionID string   `json:"claudeSessionId,omitempty"`
	ResumeID        string   `json:"resumeId,omitempty"`
	LastActivityAt  int64    `json:"lastActivityAt"`
	CreatedAt       int64    `json:"createdAt,omitempty"`
	Sources         []string `json:"sources"`
}

var historyCache = struct {
	sync.Mutex
	at   time.Time
	rows []HistoryRow
	meta map[string]historyMeta
}{meta: map[string]historyMeta{}}

type historyMeta struct {
	mod   time.Time
	cwd   string
	title string
	id    string
}

// History lists resumable conversations from the CLIs' own stores.
func (e *Engine) History(offset, limit int) ([]HistoryRow, int) {
	historyCache.Lock()
	defer historyCache.Unlock()
	if time.Since(historyCache.at) > 20*time.Second || historyCache.rows == nil {
		historyCache.rows = e.scanHistory()
		historyCache.at = time.Now()
	}
	rows := historyCache.rows
	total := len(rows)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if limit <= 0 || end > total {
		end = total
	}
	return append([]HistoryRow(nil), rows[offset:end]...), total
}

func (e *Engine) scanHistory() []HistoryRow {
	type file struct {
		path, mode string
		mod        time.Time
	}
	var files []file
	for mode, root := range map[string]string{"claude": claudeProjectsDir(), "pi": piSessionsDir()} {
		matches, _ := filepath.Glob(filepath.Join(root, "*", "*.jsonl"))
		if mode == "pi" {
			flat, _ := filepath.Glob(filepath.Join(root, "*.jsonl"))
			matches = append(matches, flat...)
		}
		for _, path := range matches {
			if st, err := os.Stat(path); err == nil && st.Size() > 0 {
				files = append(files, file{path, mode, st.ModTime()})
			}
		}
	}
	_ = filepath.WalkDir(filepath.Join(codexHome(), "sessions"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
			if info, err := d.Info(); err == nil {
				files = append(files, file{p, "codex", info.ModTime()})
			}
		}
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	if len(files) > 600 {
		files = files[:600]
	}
	live := map[string]bool{}
	for _, s := range e.List() {
		live[s.ID] = true
		if s.ClaudeSessionID != "" {
			live[s.ClaudeSessionID] = true
		}
		if s.ResumeSessionID != "" && (s.PID != nil || profileFor(s.Mode) == nil || profileFor(s.Mode).ResumeFlag == "") {
			live[s.ResumeSessionID] = true
		}
	}
	var rows []HistoryRow
	for _, f := range files {
		m, ok := historyCache.meta[f.path]
		if !ok || !m.mod.Equal(f.mod) {
			m = readHistoryMeta(f.path, f.mode)
			m.mod = f.mod
			historyCache.meta[f.path] = m
		}
		if m.id == "" || m.cwd == "" || m.title == "" {
			continue
		}
		row := HistoryRow{SessionID: m.id, Mode: f.mode, Title: m.title, Name: clip(m.title, 60), WorkingDir: m.cwd, LastActivityAt: f.mod.UnixMilli(), Sources: []string{"history"}}
		if f.mode == "claude" {
			row.ClaudeSessionID = m.id
		} else {
			row.ResumeID = m.id
		}
		if live[m.id] {
			row.Sources = append(row.Sources, "live")
		}
		rows = append(rows, row)
	}
	openCodePath := openCodeDBPath()
	if sessions, err := listOpenCodeSessions(openCodePath); err == nil {
		for _, s := range sessions {
			if s.ParentID != "" || s.Directory == "" {
				continue
			}
			title := s.Title
			if title == "" {
				blocks, _, _, _ := readOpenCode(openCodePath, s.ID)
				for _, b := range blocks {
					if b.Kind == "prompt" {
						title = clip(strings.Join(strings.Fields(b.Text), " "), 160)
						break
					}
				}
				if title == "" {
					continue
				}
			}
			row := HistoryRow{SessionID: s.ID, ResumeID: s.ID, Mode: "opencode",
				Name: clip(title, 60), Title: title, WorkingDir: s.Directory,
				LastActivityAt: s.TimeUpdated, CreatedAt: s.TimeCreated, Sources: []string{"history"}}
			if live[s.ID] {
				row.Sources = append(row.Sources, "live")
			}
			rows = append(rows, row)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].LastActivityAt > rows[j].LastActivityAt })
	return rows
}

func readHistoryMeta(path, mode string) historyMeta {
	f, err := os.Open(path)
	if err != nil {
		return historyMeta{}
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 256<<10)
	var m historyMeta
	if mode == "claude" {
		m.id = strings.TrimSuffix(filepath.Base(path), ".jsonl")
	}
	for i := 0; i < 400; i++ {
		line, err := r.ReadSlice('\n')
		if len(line) > 0 && len(line) < 256<<10 {
			if mode == "claude" {
				var en struct {
					Type    string `json:"type"`
					Cwd     string `json:"cwd"`
					IsMeta  bool   `json:"isMeta"`
					Sidech  bool   `json:"isSidechain"`
					Message struct {
						Content json.RawMessage `json:"content"`
					} `json:"message"`
				}
				if json.Unmarshal(line, &en) == nil {
					if m.cwd == "" && en.Cwd != "" {
						m.cwd = en.Cwd
					}
					if en.Type == "user" && !en.IsMeta && !en.Sidech && m.title == "" {
						s, list := claudeContents(en.Message.Content)
						for _, c := range list {
							if c.Type == "text" {
								s += c.Text
							}
						}
						s = strings.TrimSpace(s)
						if s != "" && !claudeSynthetic.MatchString(s) {
							m.title = clip(strings.Join(strings.Fields(s), " "), 160)
						}
					}
				}
			} else if mode == "pi" {
				if m.id == "" {
					var h piHeader
					if json.Unmarshal(line, &h) == nil && h.Type == "session" {
						m.id, m.cwd = h.ID, h.Cwd
					}
				}
				var en piEntry
				if json.Unmarshal(line, &en) == nil && en.Type == "message" {
					var msg struct {
						Role    string          `json:"role"`
						Content json.RawMessage `json:"content"`
					}
					if json.Unmarshal(en.Message, &msg) == nil && msg.Role == "user" {
						m.title = clip(strings.Join(strings.Fields(piContentText(msg.Content)), " "), 160)
					}
				}
			} else {
				p := &codexParser{}
				p.line(line)
				if p.meta.ID != "" {
					m.id, m.cwd = p.meta.ID, p.meta.Cwd
				}
				if b := p.blocks(); len(b) > 0 && b[0].Kind == "prompt" && m.title == "" {
					m.title = clip(strings.Join(strings.Fields(b[0].Text), " "), 160)
				}
			}
			if m.cwd != "" && m.title != "" && m.id != "" {
				return m
			}
		}
		if err != nil && err != bufio.ErrBufferFull {
			break
		}
	}
	return m
}

// ---------- reboot restore ----------

// RestoreEntry is a session a host reboot stopped.
type RestoreEntry struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Mode       string `json:"mode"`
	WorkingDir string `json:"workingDir"`
	ResumeID   string `json:"resumeId,omitempty"`
	At         int64  `json:"at"`
}

func mergeRestore(cur, add []RestoreEntry) []RestoreEntry {
	seen := map[string]bool{}
	for _, r := range cur {
		seen[r.ID] = true
	}
	for _, r := range add {
		if !seen[r.ID] {
			cur = append(cur, r)
		}
	}
	return cur
}

func (e *Engine) RestorePlan() []RestoreEntry {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return append([]RestoreEntry{}, e.restore...)
}

// Restore restarts the listed sessions (all when ids is empty).
func (e *Engine) Restore(ids []string) (restored []string, skipped []map[string]string) {
	plan := e.RestorePlan()
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var keep []RestoreEntry
	for _, r := range plan {
		if len(ids) > 0 && !want[r.ID] {
			keep = append(keep, r)
			continue
		}
		if rs := e.get(r.ID); rs != nil {
			if err := e.StartSession(r.ID, false); err != nil {
				skipped = append(skipped, map[string]string{"sessionId": r.ID, "reason": err.Error()})
				continue
			}
			restored = append(restored, r.ID)
			continue
		}
		s, err := e.Create(CreateOptions{WorkingDir: r.WorkingDir, Mode: r.Mode, Name: r.Name, ResumeID: r.ResumeID})
		if err == nil {
			err = e.StartSession(s.ID, false)
		}
		if err != nil {
			skipped = append(skipped, map[string]string{"sessionId": r.ID, "reason": err.Error()})
			continue
		}
		restored = append(restored, r.ID)
	}
	e.mu.Lock()
	e.restore = keep
	e.mu.Unlock()
	e.markDirty()
	return restored, skipped
}

func (e *Engine) DismissRestore() {
	e.mu.Lock()
	e.restore = nil
	e.mu.Unlock()
	e.markDirty()
}

// ---------- usage ----------

type usageState struct {
	e        *Engine
	mu       sync.Mutex
	plan     map[string]any
	tokens   map[string]map[string]int64 // day -> in/out
	lastSeen map[string][2]int64
}

func newUsageState(e *Engine) *usageState {
	return &usageState{e: e, tokens: map[string]map[string]int64{}, lastSeen: map[string][2]int64{}}
}

// tick accumulates token usage per day from the sessions' counters.
func (u *usageState) tick() {
	day := time.Now().Format("2006-01-02")
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, s := range u.e.List() {
		prev := u.lastSeen[s.ID]
		dIn, dOut := s.InputTokens-prev[0], s.OutputTokens-prev[1]
		if prev == [2]int64{} {
			dIn, dOut = 0, 0
		}
		if dIn < 0 || dOut < 0 {
			dIn, dOut = 0, 0
		}
		u.lastSeen[s.ID] = [2]int64{s.InputTokens, s.OutputTokens}
		if dIn == 0 && dOut == 0 {
			continue
		}
		d := u.tokens[day]
		if d == nil {
			d = map[string]int64{}
			u.tokens[day] = d
		}
		d["inputTokens"] += dIn
		d["outputTokens"] += dOut
	}
}

// TokenStats reports tokens per day.
func (e *Engine) TokenStats() map[string]any {
	u := e.usage
	u.mu.Lock()
	defer u.mu.Unlock()
	var days []map[string]any
	for day, d := range u.tokens {
		days = append(days, map[string]any{"date": day, "inputTokens": d["inputTokens"], "outputTokens": d["outputTokens"]})
	}
	sort.Slice(days, func(i, j int) bool { return days[i]["date"].(string) < days[j]["date"].(string) })
	return map[string]any{"daily": days}
}

// SetPlanUsage records subscription limits (from Loom's quota reader).
func (e *Engine) SetPlanUsage(p map[string]any) {
	e.usage.mu.Lock()
	e.usage.plan = p
	e.usage.mu.Unlock()
	if p != nil {
		e.bus.publish("session:statusTelemetry", p)
	}
}

func (e *Engine) planUsage() map[string]any {
	e.usage.mu.Lock()
	defer e.usage.mu.Unlock()
	return e.usage.plan
}
