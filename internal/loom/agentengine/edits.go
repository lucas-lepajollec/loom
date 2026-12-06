package agentengine

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
)

// EditEntry is one file change made by the agent, read from its transcript.
type EditEntry struct {
	ID      string `json:"id"`
	TS      int64  `json:"ts"`
	Path    string `json:"path"`
	RelPath string `json:"relPath"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Created bool   `json:"created"`
	Tool    string `json:"tool,omitempty"`
	diff    string
}

type editHistory struct {
	e  *Engine
	mu sync.Mutex
}

func newEditHistory(e *Engine) *editHistory { return &editHistory{e: e} }

func (h *editHistory) syncLater(string) {}

type piPendingEdit struct {
	tool    string
	path    string
	content string
}

type editsParser struct {
	entries   []EditEntry
	pending   map[string]string // tool_use id -> tool name
	piPending map[string]piPendingEdit
}

func newEditsParser() transcriptParser {
	return &editsParser{pending: map[string]string{}, piPending: map[string]piPendingEdit{}}
}

func (p *editsParser) blocks() []Block { return nil }

func (p *editsParser) line(l []byte) {
	var e struct {
		Type        string `json:"type"`
		Timestamp   string `json:"timestamp"`
		IsSidechain bool   `json:"isSidechain"`
		Message     struct {
			Role       string          `json:"role"`
			Content    json.RawMessage `json:"content"`
			ToolCallID string          `json:"toolCallId"`
			IsError    bool            `json:"isError"`
			Timestamp  int64           `json:"timestamp"`
			Details    json.RawMessage `json:"details"`
		} `json:"message"`
		ToolUseResult json.RawMessage `json:"toolUseResult"`
		// Codex
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(l, &e) != nil || e.IsSidechain {
		return
	}
	switch e.Type {
	case "assistant":
		_, list := claudeContents(e.Message.Content)
		for _, c := range list {
			if c.Type == "tool_use" && (c.Name == "Edit" || c.Name == "Write" || c.Name == "MultiEdit" || c.Name == "NotebookEdit") {
				p.pending[c.ID] = c.Name
			}
		}
	case "user":
		if len(e.ToolUseResult) == 0 || e.ToolUseResult[0] != '{' {
			return
		}
		_, list := claudeContents(e.Message.Content)
		id, tool := "", ""
		for _, c := range list {
			if c.Type == "tool_result" {
				if t, ok := p.pending[c.ToolUseID]; ok {
					id, tool = c.ToolUseID, t
				}
			}
		}
		if id == "" {
			return
		}
		var r struct {
			FilePath string `json:"filePath"`
			Type     string `json:"type"`
			Content  string `json:"content"`
			Patch    []struct {
				OldStart int      `json:"oldStart"`
				OldLines int      `json:"oldLines"`
				NewStart int      `json:"newStart"`
				NewLines int      `json:"newLines"`
				Lines    []string `json:"lines"`
			} `json:"structuredPatch"`
		}
		if json.Unmarshal(e.ToolUseResult, &r) != nil || r.FilePath == "" {
			return
		}
		ent := EditEntry{ID: id, TS: parseTime(e.Timestamp), Path: r.FilePath, Tool: tool, Created: r.Type == "create"}
		var b strings.Builder
		if ent.Created && len(r.Patch) == 0 {
			lines := strings.Split(strings.TrimSuffix(r.Content, "\n"), "\n")
			fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", len(lines))
			for _, x := range lines {
				b.WriteString("+" + x + "\n")
			}
			ent.Added = len(lines)
		}
		for _, h := range r.Patch {
			fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
			for _, x := range h.Lines {
				b.WriteString(x + "\n")
				switch {
				case strings.HasPrefix(x, "+"):
					ent.Added++
				case strings.HasPrefix(x, "-"):
					ent.Removed++
				}
			}
		}
		ent.diff = b.String()
		delete(p.pending, id)
		p.entries = append(p.entries, ent)
	case "event_msg":
		var pl struct {
			Type string `json:"type"`
			Item struct {
				Type    string `json:"type"`
				ID      string `json:"id"`
				Changes map[string]struct {
					Type string `json:"type"`
					Diff string `json:"unified_diff"`
				} `json:"changes"`
			} `json:"item"`
			Completed int64 `json:"completed_at_ms"`
		}
		if json.Unmarshal(e.Payload, &pl) != nil || pl.Type != "item_completed" || pl.Item.Type != "FileChange" {
			return
		}
		ts := pl.Completed
		if ts == 0 {
			ts = parseTime(e.Timestamp)
		}
		paths := make([]string, 0, len(pl.Item.Changes))
		for k := range pl.Item.Changes {
			paths = append(paths, k)
		}
		sortStrings(paths)
		for i, path := range paths {
			ch := pl.Item.Changes[path]
			ent := EditEntry{ID: fmt.Sprintf("%s-%d", pl.Item.ID, i), TS: ts, Path: path, Tool: "apply_patch", Created: ch.Type == "add", diff: ch.Diff}
			for _, x := range strings.Split(ch.Diff, "\n") {
				if strings.HasPrefix(x, "+") && !strings.HasPrefix(x, "+++") {
					ent.Added++
				} else if strings.HasPrefix(x, "-") && !strings.HasPrefix(x, "---") {
					ent.Removed++
				}
			}
			p.entries = append(p.entries, ent)
		}
	case "message":
		// Pi JSONL
		switch e.Message.Role {
		case "assistant":
			var list []piContentItem
			if len(e.Message.Content) > 0 && e.Message.Content[0] == '[' && json.Unmarshal(e.Message.Content, &list) == nil {
				for _, c := range list {
					if c.Type != "toolCall" {
						continue
					}
					tool := piToolName(c.Name)
					if tool != "Edit" && tool != "Write" {
						continue
					}
					var in struct {
						Path     string `json:"path"`
						FilePath string `json:"file_path"`
						Content  string `json:"content"`
					}
					_ = json.Unmarshal(c.Arguments, &in)
					p.piPending[c.ID] = piPendingEdit{tool: tool, path: firstNonEmpty(in.Path, in.FilePath), content: in.Content}
				}
			}
		case "toolResult":
			pe, ok := p.piPending[e.Message.ToolCallID]
			if !ok {
				return
			}
			delete(p.piPending, e.Message.ToolCallID)
			if e.Message.IsError || pe.path == "" {
				return
			}
			ts := parseTime(e.Timestamp)
			if ts == 0 {
				ts = e.Message.Timestamp
			}
			switch pe.tool {
			case "Edit":
				var det struct {
					Patch string `json:"patch"`
					Diff  string `json:"diff"`
				}
				if json.Unmarshal(e.Message.Details, &det) != nil {
					return
				}
				patch := firstNonEmpty(det.Patch, det.Diff)
				if patch == "" {
					return
				}
				added, removed := countUnifiedDiff(patch)
				p.entries = append(p.entries, EditEntry{ID: e.Message.ToolCallID, TS: ts, Path: pe.path, Tool: "Edit", Added: added, Removed: removed, diff: patch})
			case "Write":
				diff, added := createdFileDiff(pe.content)
				p.entries = append(p.entries, EditEntry{ID: e.Message.ToolCallID, TS: ts, Path: pe.path, Tool: "Write", Added: added, Created: true, diff: diff})
			}
		}
	}
}

// Edits lists the session's file changes.
func (e *Engine) Edits(id string) ([]EditEntry, error) {
	rs := e.get(id)
	if rs == nil {
		return nil, errNotFound
	}
	if _, err := e.Conversation(id); err != nil {
		return nil, err
	}
	rs.mu.Lock()
	path, sid, dir, mode := rs.s.TranscriptPath, rs.s.ResumeSessionID, rs.s.WorkingDir, rs.s.Mode
	rs.mu.Unlock()
	if mode == "opencode" {
		if path == "" || sid == "" {
			return []EditEntry{}, nil
		}
		_, _, out, err := readOpenCode(path, sid)
		if err != nil {
			return []EditEntry{}, nil
		}
		normalizeEditPaths(out, dir)
		return out, nil
	}
	if path == "" || (mode != "claude" && mode != "codex" && mode != "pi") {
		return []EditEntry{}, nil
	}
	if _, err := readTranscriptKind(path, "edits", newEditsParser); err != nil {
		return []EditEntry{}, nil
	}
	c := cachedParser(path, "edits")
	if c == nil {
		return []EditEntry{}, nil
	}
	c.mu.Lock()
	p := c.parser.(*editsParser)
	out := make([]EditEntry, len(p.entries))
	copy(out, p.entries)
	c.mu.Unlock()
	normalizeEditPaths(out, dir)
	return out, nil
}

func normalizeEditPaths(out []EditEntry, dir string) {
	for i := range out {
		if dir != "" && out[i].Path != "" && !filepath.IsAbs(out[i].Path) {
			out[i].Path = filepath.Join(dir, out[i].Path)
		}
		if rel, err := filepath.Rel(dir, out[i].Path); err == nil && !strings.HasPrefix(rel, "..") {
			out[i].RelPath = rel
		} else {
			out[i].RelPath = out[i].Path
		}
	}
}

// EditDiff returns one change as a unified diff.
func (e *Engine) EditDiff(id, entryID string) (string, bool, error) {
	list, err := e.Edits(id)
	if err != nil {
		return "", false, err
	}
	rs := e.get(id)
	rs.mu.Lock()
	path, sid, mode := rs.s.TranscriptPath, rs.s.ResumeSessionID, rs.s.Mode
	rs.mu.Unlock()
	if mode == "opencode" {
		_, _, edits, err := readOpenCode(path, sid)
		if err != nil {
			return "", false, errNotFound
		}
		for _, x := range edits {
			if x.ID == entryID {
				d := x.diff
				trunc := false
				if len(d) > 512<<10 {
					d, trunc = d[:512<<10], true
				}
				return d, trunc, nil
			}
		}
		return "", false, errNotFound
	}
	c := cachedParser(path, "edits")
	if c == nil {
		return "", false, errNotFound
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, x := range c.parser.(*editsParser).entries {
		if x.ID == entryID {
			d := x.diff
			trunc := false
			if len(d) > 512<<10 {
				d, trunc = d[:512<<10], true
			}
			_ = list
			return d, trunc, nil
		}
	}
	return "", false, errNotFound
}
