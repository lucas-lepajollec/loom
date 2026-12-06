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

// claudeSlug is the folder name Claude Code gives a working directory under
// ~/.claude/projects: every character other than a letter or digit becomes -.
var slugRe = regexp.MustCompile(`[^A-Za-z0-9]`)

func claudeSlug(dir string) string { return slugRe.ReplaceAllString(dir, "-") }

// claudeTranscript finds the JSONL for conversation id.
func claudeTranscript(workingDir, id string) string {
	if id == "" {
		return ""
	}
	root := claudeProjectsDir()
	p := filepath.Join(root, claudeSlug(workingDir), id+".jsonl")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	matches, _ := filepath.Glob(filepath.Join(root, "*", id+".jsonl"))
	if len(matches) > 0 {
		return matches[0]
	}
	return ""
}

func codexHome() string {
	if d := os.Getenv("CODEX_HOME"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}

// codexRolloutByID finds a rollout file by thread id.
func codexRolloutByID(id string) string {
	if id == "" {
		return ""
	}
	root := filepath.Join(codexHome(), "sessions")
	var found string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || found != "" {
			return nil
		}
		if !d.IsDir() && strings.HasSuffix(p, id+".jsonl") {
			found = p
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// codexMetaOf reads a rollout's session_meta (first line).
func codexMetaOf(path string) (codexMeta, bool) {
	f, err := os.Open(path)
	if err != nil {
		return codexMeta{}, false
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 256<<10)
	line, err := r.ReadSlice('\n')
	if err != nil && len(line) == 0 {
		return codexMeta{}, false
	}
	var e struct {
		Type    string    `json:"type"`
		Payload codexMeta `json:"payload"`
	}
	if json.Unmarshal(line, &e) != nil || e.Type != "session_meta" {
		return codexMeta{}, false
	}
	return e.Payload, true
}

// recentCodexRollouts lists rollouts modified since t, newest first.
func recentCodexRollouts(since time.Time) []string {
	root := filepath.Join(codexHome(), "sessions")
	type item struct {
		p string
		m time.Time
	}
	var list []item
	for d := 0; d < 3; d++ {
		day := time.Now().AddDate(0, 0, -d)
		dir := filepath.Join(root, day.Format("2006"), day.Format("01"), day.Format("02"))
		ents, _ := os.ReadDir(dir)
		for _, en := range ents {
			if en.IsDir() || !strings.HasSuffix(en.Name(), ".jsonl") {
				continue
			}
			info, err := en.Info()
			if err != nil || info.ModTime().Before(since) {
				continue
			}
			list = append(list, item{filepath.Join(dir, en.Name()), info.ModTime()})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].m.After(list[j].m) })
	out := make([]string, len(list))
	for i, it := range list {
		out[i] = it.p
	}
	return out
}

// trackConversation keeps each session's transcript path and native
// conversation id current (Claude after /clear, Codex after its first turn).
func (e *Engine) trackConversation(rs *runtimeSession) {
	rs.mu.Lock()
	s := *rs.s
	start := rs.startAt
	rs.mu.Unlock()
	switch s.Mode {
	case "claude":
		if s.TranscriptPath != "" {
			if _, err := os.Stat(s.TranscriptPath); err == nil {
				return
			}
		}
		id := s.ClaudeSessionID
		if id == "" {
			id = s.ID
		}
		if p := claudeTranscript(s.WorkingDir, id); p != "" {
			rs.mu.Lock()
			rs.s.TranscriptPath = p
			rs.mu.Unlock()
			e.markDirty()
		}
	case "codex":
		if s.TranscriptPath != "" {
			if _, err := os.Stat(s.TranscriptPath); err == nil {
				e.codexDetails(rs, s.TranscriptPath)
				return
			}
		}
		if s.ResumeSessionID != "" {
			if p := codexRolloutByID(s.ResumeSessionID); p != "" {
				rs.mu.Lock()
				rs.s.TranscriptPath = p
				rs.mu.Unlock()
				e.markDirty()
				return
			}
		}
		if start.IsZero() {
			start = time.UnixMilli(s.CreatedAt)
		}
		rs.mu.Lock()
		lastPrompt := rs.lastPrompt
		rs.mu.Unlock()
		claimed := e.claimedTranscripts(s.ID)
		var cands []string
		for _, p := range recentCodexRollouts(start.Add(-5 * time.Second)) {
			if claimed[p] {
				continue
			}
			if m, ok := codexMetaOf(p); ok && (m.Cwd == s.WorkingDir || m.Cwd == s.PaneCwd) {
				cands = append(cands, p)
			}
		}
		read := func(p string) []Block { b, _ := readTranscript(p, newCodexParser); return b }
		if best := pickConversation(cands, read, lastPrompt, s.Adopted == "", start); best != "" {
			m, _ := codexMetaOf(best)
			rs.mu.Lock()
			rs.s.TranscriptPath = best
			rs.s.ResumeSessionID = m.ID
			rs.mu.Unlock()
			e.markDirty()
		}
	case "antigravity":
		e.trackAntigravity(rs)
	case "opencode":
		e.trackOpenCode(rs)
	case "pi":
		e.trackPi(rs)
	}
}

func (e *Engine) claimedTranscripts(except string) map[string]bool {
	out := map[string]bool{}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for id, rs := range e.sessions {
		if id == except {
			continue
		}
		rs.mu.Lock()
		if rs.s.TranscriptPath != "" {
			out[rs.s.TranscriptPath] = true
		}
		rs.mu.Unlock()
	}
	return out
}

// codexDetails copies the model and token counts a rollout reports.
func (e *Engine) codexDetails(rs *runtimeSession, path string) {
	if _, err := readTranscript(path, newCodexParser); err != nil {
		return
	}
	c := cachedParser(path, "blocks")
	if c == nil {
		return
	}
	c.mu.Lock()
	p, ok := c.parser.(*codexParser)
	var model, version string
	var tok *codexTokens
	if ok {
		model, version, tok = p.meta.Model, p.meta.Version, p.lastTok
	}
	c.mu.Unlock()
	if !ok {
		return
	}
	rs.mu.Lock()
	changed := false
	if model != "" && (rs.s.DisplayModel == nil || (rs.s.DisplayModel.Source != "screen" && rs.s.DisplayModel.Model != model)) {
		rs.s.DisplayModel = &DisplayModel{Model: model, Source: "transcript"}
		changed = true
	}
	if version != "" && rs.s.CLIVersion != version {
		rs.s.CLIVersion = version
		changed = true
	}
	if tok != nil {
		if tok.Total.Input != rs.s.InputTokens || tok.Window != rs.s.ContextWindowSize {
			changed = true
		}
		rs.s.InputTokens, rs.s.OutputTokens = tok.Total.Input, tok.Total.Output
		rs.s.ContextWindowSize, rs.s.ContextUsed = tok.Window, tok.Last.Input
	}
	rs.mu.Unlock()
	if changed {
		e.publishUpdate(rs)
	}
}

// Conversation returns a session's conversation blocks.
func (e *Engine) Conversation(id string) ([]Block, error) {
	rs := e.get(id)
	if rs == nil {
		return nil, errNotFound
	}
	rs.mu.Lock()
	s := *rs.s
	rs.mu.Unlock()
	switch s.Mode {
	case "claude":
		path := claudeConversationPath(s)
		if path == "" {
			return []Block{}, nil
		}
		blocks, err := readTranscript(path, newClaudeParser)
		if errors.Is(err, os.ErrNotExist) {
			// Claude names its file at launch and writes it with the first prompt.
			return []Block{}, nil
		}
		return blocks, err
	case "codex":
		if s.TranscriptPath == "" {
			e.trackConversation(rs)
			rs.mu.Lock()
			s.TranscriptPath = rs.s.TranscriptPath
			rs.mu.Unlock()
		}
		if s.TranscriptPath == "" {
			return rs.mergeCommands([]Block{}), nil
		}
		blocks, err := readTranscript(s.TranscriptPath, newCodexParser)
		return rs.mergeCommands(blocks), err
	case "antigravity":
		blocks, err := e.antigravityConversation(rs)
		return rs.mergeCommands(blocks), err
	case "opencode":
		blocks, err := e.openCodeConversation(rs)
		return rs.mergeCommands(blocks), err
	case "pi":
		blocks, err := e.piConversation(rs)
		return rs.mergeCommands(blocks), err
	}
	return []Block{}, nil
}

func claudeConversationPath(s Session) string {
	if s.TranscriptPath != "" {
		return s.TranscriptPath
	}
	return claudeTranscript(s.WorkingDir, firstNonEmpty(s.ClaudeSessionID, s.ID))
}

// ActiveTools lists the tool calls of the current turn that have no result.
func (e *Engine) ActiveTools(id string) []map[string]any {
	blocks, err := e.Conversation(id)
	if err != nil {
		return nil
	}
	var out []map[string]any
	for i := len(blocks) - 1; i >= 0; i-- {
		b := blocks[i]
		if b.Kind == "prompt" {
			break
		}
		if b.Tool != nil && b.Tool.Status == "running" {
			out = append(out, map[string]any{"id": b.Tool.ID, "name": b.Tool.Name, "command": firstNonEmpty(b.Tool.Summary, b.Tool.Name), "startedAt": b.Tool.StartMs})
		}
	}
	return out
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// promptKey normalises a prompt for matching against a transcript.
func promptKey(s string) string {
	k := strings.Join(strings.Fields(s), " ")
	if r := []rune(k); len(r) > 80 {
		k = string(r[:80])
	}
	return k
}

// holdsPrompt reports whether blocks contain a user prompt starting like p.
func holdsPrompt(blocks []Block, p string) bool {
	key := promptKey(p)
	if key == "" {
		return false
	}
	for i := len(blocks) - 1; i >= 0 && i >= len(blocks)-400; i-- {
		if blocks[i].Kind == "prompt" && strings.HasPrefix(promptKey(blocks[i].Text), key) {
			return true
		}
	}
	return false
}

// pickConversation chooses among candidate transcripts of one folder: the
// one holding the last prompt Loom sent, else the only candidate, else the
// earliest started after the session (fresh sessions only). Ambiguity
// leaves the session on its terminal rather than show another conversation.
func pickConversation(cands []string, read func(string) []Block, lastPrompt string, fresh bool, start time.Time) string {
	if lastPrompt != "" {
		for _, c := range cands {
			if holdsPrompt(read(c), lastPrompt) {
				return c
			}
		}
	}
	if len(cands) == 1 {
		return cands[0]
	}
	if !fresh {
		return ""
	}
	best, bestAt := "", int64(0)
	for _, c := range cands {
		b := read(c)
		if len(b) == 0 {
			continue
		}
		at := parseTime(b[0].Timestamp)
		if at > 0 && at < start.Add(-5*time.Second).UnixMilli() {
			continue
		}
		if best == "" || (at > 0 && at < bestAt) {
			best, bestAt = c, at
		}
	}
	return best
}

func (rs *runtimeSession) mergeCommands(blocks []Block) []Block {
	rs.mu.Lock()
	cmds := append([]Block(nil), rs.commands...)
	rs.mu.Unlock()
	return withCommands(blocks, cmds)
}
