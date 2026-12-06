package agentengine

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Pi stores each session as an append-only JSONL file under
// ~/.pi/agent/sessions/--<cwd-slug>--/<timestamp>_<id>.jsonl
// (or $PI_CODING_AGENT_SESSION_DIR / $PI_CODING_AGENT_DIR/sessions).
// Observed with Pi 1.8.0 (see compatibility.json):
//
//	session                header: id, cwd, version, timestamp
//	model_change           provider, modelId
//	thinking_level_change  thinkingLevel
//	compaction             context compaction boundary
//	message                role: user | assistant | toolResult | bashExecution | system

var piSlugRe = regexp.MustCompile(`[/\\:]`)
var piResumedScreen = regexp.MustCompile(`(?m)^\s*Resumed session(?: in [^\n]+)?[ \t]*$`)

func piSessionsDir() string {
	home, _ := os.UserHomeDir()
	agentDir := piAgentDir(home)
	dir := os.Getenv("PI_CODING_AGENT_SESSION_DIR")
	if dir == "" {
		var settings struct {
			SessionDir string `json:"sessionDir"`
		}
		if b, err := readHead(filepath.Join(agentDir, "settings.json"), 256<<10); err == nil {
			_ = json.Unmarshal(b, &settings)
		}
		dir = settings.SessionDir
	}
	if strings.HasPrefix(dir, "~/") {
		dir = filepath.Join(home, dir[2:])
	}
	return firstNonEmpty(dir, filepath.Join(agentDir, "sessions"))
}

// piSlug encodes a working directory the same way Pi's session manager does:
// "--" + cwd without leading slash, with path separators and colons replaced by "-".
func piSlug(dir string) string {
	d := strings.TrimLeft(filepath.Clean(dir), `/\`)
	return "--" + piSlugRe.ReplaceAllString(d, "-") + "--"
}

type piHeader struct {
	Type          string `json:"type"`
	Version       int    `json:"version"`
	ID            string `json:"id"`
	Timestamp     string `json:"timestamp"`
	Cwd           string `json:"cwd"`
	ParentSession string `json:"parentSession"`
}

func piHeaderOf(path string) (piHeader, bool) {
	f, err := os.Open(path)
	if err != nil {
		return piHeader{}, false
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	line, err := r.ReadSlice('\n')
	if err != nil && len(line) == 0 {
		return piHeader{}, false
	}
	var h piHeader
	if json.Unmarshal(line, &h) != nil || h.Type != "session" {
		return piHeader{}, false
	}
	return h, true
}

func piSessionByID(workingDir, id string) string {
	if id == "" {
		return ""
	}
	root := piSessionsDir()
	for _, pat := range []string{
		filepath.Join(root, piSlug(workingDir), "*_"+id+".jsonl"),
		filepath.Join(root, piSlug(workingDir), id+".jsonl"),
		filepath.Join(root, "*", "*_"+id+".jsonl"),
		filepath.Join(root, "*", id+".jsonl"),
		filepath.Join(root, "*_"+id+".jsonl"),
		filepath.Join(root, id+".jsonl"),
	} {
		if matches, _ := filepath.Glob(pat); len(matches) > 0 {
			return matches[0]
		}
	}
	return ""
}

// recentPiSessions lists session JSONL files for workingDir (and optional
// paneCwd) modified at or after since, newest first.
func recentPiSessions(workingDir, paneCwd string, since time.Time) []string {
	root := piSessionsDir()
	dirs := []string{filepath.Join(root, piSlug(workingDir)), root}
	if paneCwd != "" && paneCwd != workingDir {
		dirs = append(dirs, filepath.Join(root, piSlug(paneCwd)))
	}
	wd := strings.TrimRight(workingDir, "/")
	pcwd := strings.TrimRight(paneCwd, "/")
	type item struct {
		p string
		m time.Time
	}
	seen := map[string]bool{}
	var list []item
	for _, dir := range dirs {
		ents, _ := os.ReadDir(dir)
		for _, en := range ents {
			if en.IsDir() || !strings.HasSuffix(en.Name(), ".jsonl") {
				continue
			}
			p := filepath.Join(dir, en.Name())
			if seen[p] {
				continue
			}
			seen[p] = true
			info, err := en.Info()
			if err != nil || info.ModTime().Before(since) {
				continue
			}
			if h, ok := piHeaderOf(p); ok && h.Cwd != "" {
				hcwd := strings.TrimRight(h.Cwd, "/")
				if hcwd != wd && (pcwd == "" || hcwd != pcwd) {
					continue
				}
			}
			list = append(list, item{p, info.ModTime()})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].m.After(list[j].m) })
	out := make([]string, len(list))
	for i, it := range list {
		out[i] = it.p
	}
	return out
}

// ---------- Pi JSONL parser ----------

type piParser struct {
	out       []Block
	turn      int
	toolIndex map[string]int
	meta      piHeader
	model     string
	effort    string
	inputTok  int64
	outputTok int64
	totalCost float64
}

func newPiParser() transcriptParser {
	return &piParser{toolIndex: map[string]int{}}
}

type piEntry struct {
	Type          string          `json:"type"`
	ID            string          `json:"id"`
	Timestamp     string          `json:"timestamp"`
	Cwd           string          `json:"cwd"`
	Version       int             `json:"version"`
	Provider      string          `json:"provider"`
	ModelID       string          `json:"modelId"`
	ThinkingLevel string          `json:"thinkingLevel"`
	Message       json.RawMessage `json:"message"`
}

type piContentItem struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func piContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s
	}
	var list []piContentItem
	if json.Unmarshal(raw, &list) != nil {
		return ""
	}
	var parts []string
	for _, c := range list {
		if c.Type == "text" && c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func (p *piParser) line(l []byte) {
	var e piEntry
	if json.Unmarshal(l, &e) != nil {
		return
	}
	switch e.Type {
	case "session":
		if p.meta.ID == "" {
			p.meta = piHeader{Type: e.Type, Version: e.Version, ID: e.ID, Timestamp: e.Timestamp, Cwd: e.Cwd}
		}
	case "model_change":
		if strings.TrimSpace(e.ModelID) != "" {
			p.model = strings.TrimSpace(e.ModelID)
		}
	case "thinking_level_change":
		if strings.TrimSpace(e.ThinkingLevel) != "" {
			p.effort = strings.TrimSpace(e.ThinkingLevel)
		}
	case "compaction":
		p.out = append(p.out, Block{Kind: "compact", Label: "Compacted", Role: "system", Text: "Conversation compacted", Timestamp: e.Timestamp, Turn: p.turn})
	case "message":
		p.message(e.Message, e.Timestamp)
	}
}

func (p *piParser) message(raw json.RawMessage, entryTS string) {
	var m struct {
		Role         string          `json:"role"`
		Content      json.RawMessage `json:"content"`
		Model        string          `json:"model"`
		StopReason   string          `json:"stopReason"`
		ErrorMessage string          `json:"errorMessage"`
		ToolCallID   string          `json:"toolCallId"`
		ToolName     string          `json:"toolName"`
		IsError      bool            `json:"isError"`
		Command      string          `json:"command"`
		Output       string          `json:"output"`
		ExitCode     *int            `json:"exitCode"`
		Cancelled    bool            `json:"cancelled"`
		Timestamp    int64           `json:"timestamp"`
		Usage        *struct {
			Input  int64 `json:"input"`
			Output int64 `json:"output"`
			Cost   *struct {
				Total float64 `json:"total"`
			} `json:"cost"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return
	}
	ts := entryTS
	if ts == "" && m.Timestamp > 0 {
		ts = msToRFC3339(m.Timestamp)
	}
	switch m.Role {
	case "user":
		text := strings.TrimSpace(piContentText(m.Content))
		if text == "" {
			return
		}
		p.turn++
		p.out = append(p.out, Block{Kind: "prompt", Label: "Prompt", Role: "user", Text: text, Timestamp: ts, Turn: p.turn})
	case "bashExecution":
		cmd := strings.TrimSpace(m.Command)
		if cmd == "" {
			return
		}
		st := "done"
		if m.Cancelled || (m.ExitCode != nil && *m.ExitCode != 0) {
			st = "error"
		}
		p.out = append(p.out, Block{
			Kind: "command", Label: "Command", Role: "user", Text: "! " + cmd, Timestamp: ts, Turn: p.turn,
			Tool: &ToolBlock{Name: "!", Input: cmd, Output: clip(strings.TrimSpace(m.Output), 8000), Status: st, Exit: m.ExitCode, StartMs: parseTime(ts)},
		})
	case "assistant":
		if strings.TrimSpace(m.Model) != "" {
			p.model = strings.TrimSpace(m.Model)
		}
		if m.Usage != nil {
			p.inputTok += m.Usage.Input
			p.outputTok += m.Usage.Output
			if m.Usage.Cost != nil && m.Usage.Cost.Total > 0 {
				p.totalCost += m.Usage.Cost.Total
			}
		}
		var list []piContentItem
		if len(m.Content) > 0 && m.Content[0] == '[' {
			_ = json.Unmarshal(m.Content, &list)
		}
		var texts []string
		for _, c := range list {
			switch c.Type {
			case "thinking":
				if t := strings.TrimSpace(c.Thinking); t != "" && p.turn > 0 {
					p.out = append(p.out, Block{Kind: "thinking", Label: "Thinking", Role: "assistant", Text: t, Timestamp: ts, Turn: p.turn})
				}
			case "toolCall":
				if p.turn == 0 || c.Name == "" {
					continue
				}
				normName := piToolName(c.Name)
				summary := toolSummary(normName, c.Arguments)
				var files []string
				if normName == "Read" || normName == "Edit" || normName == "Write" {
					if fp := piArgPath(c.Arguments); fp != "" {
						files = []string{fp}
						if summary == "" {
							summary = fp
						}
					}
				}
				label := normName
				if summary != "" {
					label += " · " + summary
				}
				p.toolIndex[c.ID] = len(p.out)
				p.out = append(p.out, Block{
					Kind: "tool", Label: "Tool", Role: "assistant", Text: label, Timestamp: ts, Turn: p.turn,
					Tool: &ToolBlock{
						ID:      c.ID,
						Name:    normName,
						Summary: summary,
						Input:   clip(string(c.Arguments), 4000),
						Status:  "running",
						Files:   files,
						StartMs: parseTime(ts),
					},
				})
			case "text":
				if strings.TrimSpace(c.Text) != "" {
					texts = append(texts, c.Text)
				}
			}
		}
		if len(texts) > 0 && p.turn > 0 {
			text := strings.TrimSpace(strings.Join(texts, "\n\n"))
			if text != "" {
				p.out = append(p.out, Block{Kind: "response", Label: "Response", Role: "assistant", Text: text, Timestamp: ts, Turn: p.turn})
			}
		}
		switch m.StopReason {
		case "aborted":
			closeRunningTools(p.out, p.turn, "error")
			p.out = append(p.out, Block{Kind: "prompt", Label: "Prompt", Role: "user", Text: "[Request interrupted by user]", Timestamp: ts, Turn: p.turn})
		case "error":
			closeRunningTools(p.out, p.turn, "error")
			msg := strings.TrimSpace(m.ErrorMessage)
			if msg == "" {
				msg = "Assistant turn failed"
			}
			if p.turn > 0 {
				p.out = append(p.out, Block{Kind: "response", Label: "Error", Role: "assistant", Text: "⚠️ " + msg, Timestamp: ts, Turn: p.turn, Phase: "error"})
			}
		}
	case "toolResult":
		if i, ok := p.toolIndex[m.ToolCallID]; ok && i < len(p.out) && p.out[i].Tool != nil {
			t := *p.out[i].Tool
			t.Status = "done"
			if m.IsError {
				t.Status = "error"
			}
			t.Output = clip(piContentText(m.Content), 4000)
			p.out[i].Tool = &t
		}
	}
}

func (p *piParser) blocks() []Block { return append([]Block(nil), p.out...) }

func piToolName(name string) string {
	switch strings.ToLower(name) {
	case "bash":
		return "Bash"
	case "powershell":
		return "Shell"
	case "read":
		return "Read"
	case "edit":
		return "Edit"
	case "write":
		return "Write"
	case "grep":
		return "Grep"
	case "find":
		return "Glob"
	case "ls":
		return "List"
	default:
		return name
	}
}

func piArgPath(raw json.RawMessage) string {
	var in struct {
		Path     string `json:"path"`
		FilePath string `json:"file_path"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return ""
	}
	return firstNonEmpty(in.Path, in.FilePath)
}

// trackPi matches a Loom session to its Pi session JSONL file: the resumed
// session id, else an unclaimed session file in the same folder modified
// after launch.
func (e *Engine) trackPi(rs *runtimeSession) {
	rs.mu.Lock()
	s := *rs.s
	start := rs.startAt
	lp, lpAt := rs.lastPrompt, rs.lastPromptAt
	resumed := rs.screenHead
	rs.mu.Unlock()
	if strings.HasPrefix(lp, "/") || strings.HasPrefix(lp, "!") {
		lp = ""
	}
	if resumed != "" {
		if path := e.piOnScreen(s, resumed); path != "" && path != s.TranscriptPath {
			e.setPiConversation(rs, path)
			return
		}
	}

	if s.TranscriptPath != "" {
		stale := false
		if lp != "" && time.Since(lpAt) > 8*time.Second {
			if b, err := readTranscript(s.TranscriptPath, newPiParser); err == nil && !holdsPrompt(b, lp) {
				stale = true
			}
		}
		if !stale {
			if _, err := os.Stat(s.TranscriptPath); err == nil {
				e.piDetails(rs, s.TranscriptPath)
				return
			}
		}
	}
	if s.ResumeSessionID != "" {
		if p := piSessionByID(s.WorkingDir, s.ResumeSessionID); p != "" {
			stale := false
			if lp != "" && time.Since(lpAt) > 8*time.Second {
				if b, err := readTranscript(p, newPiParser); err == nil && !holdsPrompt(b, lp) {
					stale = true
				}
			}
			if !stale {
				rs.mu.Lock()
				rs.s.TranscriptPath = p
				rs.mu.Unlock()
				e.markDirty()
				e.piDetails(rs, p)
				return
			}
		}
	}
	if start.IsZero() {
		start = time.UnixMilli(s.CreatedAt)
	}
	claimed := e.claimedTranscripts(s.ID)
	var cands []string
	for _, p := range recentPiSessions(s.WorkingDir, s.PaneCwd, start.Add(-5*time.Second)) {
		if claimed[p] {
			continue
		}
		cands = append(cands, p)
	}
	read := func(p string) []Block { b, _ := readTranscript(p, newPiParser); return b }
	if best := pickConversation(cands, read, lp, s.Adopted == "", start); best != "" {
		e.setPiConversation(rs, best)
	}
}

// Pi displays the resumed transcript without naming its file. Match a
// visible user turn only when it identifies a single saved transcript.
func (e *Engine) piOnScreen(s Session, frame string) string {
	screen := " " + strings.Join(strings.Fields(frame), " ") + " "
	claimed := e.claimedTranscripts(s.ID)
	best := ""
	for i, path := range recentPiSessions(s.WorkingDir, s.PaneCwd, time.Time{}) {
		if i >= 64 {
			break
		}
		if claimed[path] {
			continue
		}
		blocks, _ := readTranscript(path, newPiParser)
		for i := len(blocks) - 1; i >= 0; i-- {
			if blocks[i].Kind != "prompt" {
				continue
			}
			prompt := strings.Join(strings.Fields(blocks[i].Text), " ")
			if len(prompt) >= 12 && strings.Contains(screen, " "+prompt+" ") {
				if best != "" {
					return ""
				}
				best = path
			}
			break
		}
	}
	return best
}

func (e *Engine) setPiConversation(rs *runtimeSession, path string) {
	h, _ := piHeaderOf(path)
	rs.mu.Lock()
	if rs.s.TranscriptPath != path {
		rs.s.TranscriptPath = path
		rs.s.InputTokens, rs.s.OutputTokens, rs.s.TotalCost = 0, 0, 0
		rs.commands = nil
	}
	if h.ID != "" {
		rs.s.ResumeSessionID = h.ID
		rs.s.Launch.ResumeID = h.ID
	}
	rs.mu.Unlock()
	e.piDetails(rs, path)
	e.publishUpdate(rs)
}

func (e *Engine) piDetails(rs *runtimeSession, path string) {
	if _, err := readTranscript(path, newPiParser); err != nil {
		return
	}
	c := cachedParser(path, "blocks")
	if c == nil {
		return
	}
	c.mu.Lock()
	p, ok := c.parser.(*piParser)
	var model string
	var inTok, outTok int64
	var cost float64
	if ok {
		model, inTok, outTok, cost = p.model, p.inputTok, p.outputTok, p.totalCost
	}
	c.mu.Unlock()
	if !ok {
		return
	}
	rs.mu.Lock()
	changed := false
	liveModel := rs.s.PID != nil && rs.s.Controls != nil && rs.s.Controls.Model != ""
	if !liveModel && model != "" && (rs.s.DisplayModel == nil || rs.s.DisplayModel.Model != model) {
		rs.s.DisplayModel = &DisplayModel{Model: model, Source: "transcript"}
		changed = true
	}
	if inTok > 0 || outTok > 0 {
		if inTok != rs.s.InputTokens || outTok != rs.s.OutputTokens {
			rs.s.InputTokens, rs.s.OutputTokens = inTok, outTok
			changed = true
		}
	}
	if cost > 0 && cost != rs.s.TotalCost {
		rs.s.TotalCost = cost
		changed = true
	}
	rs.mu.Unlock()
	if changed {
		e.publishUpdate(rs)
	}
}

func (e *Engine) piConversation(rs *runtimeSession) ([]Block, error) {
	rs.mu.Lock()
	path := rs.s.TranscriptPath
	rs.mu.Unlock()
	if path == "" {
		e.trackPi(rs)
		rs.mu.Lock()
		path = rs.s.TranscriptPath
		rs.mu.Unlock()
	}
	if path == "" {
		return []Block{}, nil
	}
	blocks, err := readTranscript(path, newPiParser)
	if errors.Is(err, os.ErrNotExist) {
		return []Block{}, nil
	}
	if err == nil {
		e.piDetails(rs, path)
	}
	return blocks, err
}
