package agentengine

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Antigravity keeps each conversation in a SQLite database named after its
// id under ~/.gemini/antigravity-cli/conversations. Each row of `steps` is
// one protobuf message; the step type says what it holds. Observed with
// Antigravity CLI 1.5.22 (see compatibility.json):
//
//	14  user input        field 19 → 2: text
//	15  planner response  field 20 → 1: answer text, 3: thinking,
//	                      7 (repeated): tool call {1: id, 2: name, 3: JSON args}
//	132, 101              a tool's execution: field 5 → 4 is the call, 5 → 3 its status;
//	                      invoke_subagent's 140 → 2 → 1 names the child conversation
//	101                   also a message from a subagent: 114 → 3 "agent_message",
//	                      114 → 4 → 3 the sender's conversation id
//	17  error             field 24 → 1: message shown to the user
//	23  usage metrics     ignored
//
// Every step carries its metadata in field 5 → 1 (a timestamp). Unknown step
// types are skipped and counted, so a CLI update shows up as a diagnostic
// rather than a wrong conversation.

func antigravityDir() string {
	if d := os.Getenv("ANTIGRAVITY_CLI_HOME"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".gemini", "antigravity-cli")
}

// pb is a decoded protobuf field.
type pb struct {
	num   int
	wire  int
	v     uint64
	bytes []byte
}

func pbVarint(b []byte, i int) (uint64, int, bool) {
	var v uint64
	for s := 0; s < 64; s += 7 {
		if i >= len(b) {
			return 0, i, false
		}
		c := b[i]
		i++
		v |= uint64(c&0x7f) << s
		if c < 0x80 {
			return v, i, true
		}
	}
	return 0, i, false
}

// pbParse decodes one message level; ok is false when b is not a message.
func pbParse(b []byte) ([]pb, bool) {
	var out []pb
	for i := 0; i < len(b); {
		k, j, ok := pbVarint(b, i)
		if !ok || k>>3 == 0 {
			return nil, false
		}
		i = j
		f := pb{num: int(k >> 3), wire: int(k & 7)}
		switch f.wire {
		case 0:
			v, j, ok := pbVarint(b, i)
			if !ok {
				return nil, false
			}
			f.v, i = v, j
		case 1:
			if i+8 > len(b) {
				return nil, false
			}
			f.bytes, i = b[i:i+8], i+8
		case 5:
			if i+4 > len(b) {
				return nil, false
			}
			f.bytes, i = b[i:i+4], i+4
		case 2:
			n, j, ok := pbVarint(b, i)
			if !ok || j+int(n) > len(b) || int(n) < 0 {
				return nil, false
			}
			f.bytes, i = b[j:j+int(n)], j+int(n)
		default:
			return nil, false
		}
		out = append(out, f)
	}
	return out, true
}

func pbGet(fs []pb, path ...int) []pb {
	cur := fs
	for i, n := range path {
		var next []pb
		for _, f := range cur {
			if f.num != n {
				continue
			}
			if i == len(path)-1 {
				next = append(next, f)
				continue
			}
			if f.wire == 2 {
				if sub, ok := pbParse(f.bytes); ok {
					next = append(next, sub...)
				}
			}
			break
		}
		cur = next
	}
	return cur
}

func pbString(fs []pb, path ...int) string {
	for _, f := range pbGet(fs, path...) {
		if f.wire == 2 && utf8.Valid(f.bytes) {
			return string(f.bytes)
		}
	}
	return ""
}

func pbTime(fs []pb, path ...int) string {
	for _, f := range pbGet(fs, path...) {
		if f.wire != 2 {
			continue
		}
		sub, ok := pbParse(f.bytes)
		if !ok {
			continue
		}
		var sec, nano int64
		for _, s := range sub {
			if s.num == 1 && s.wire == 0 {
				sec = int64(s.v)
			}
			if s.num == 2 && s.wire == 0 {
				nano = int64(s.v)
			}
		}
		if sec > 0 {
			return time.Unix(sec, nano).UTC().Format(time.RFC3339Nano)
		}
	}
	return ""
}

type agyConv struct {
	mu      sync.Mutex
	stamp   string
	blocks  []Block
	unknown map[int]int
}

var agyCache = struct {
	sync.Mutex
	m map[string]*agyConv
}{m: map[string]*agyConv{}}

func fileStamp(path string) string {
	var b strings.Builder
	for _, p := range []string{path, path + "-wal"} {
		if st, err := os.Stat(p); err == nil {
			b.WriteString(st.ModTime().Format(time.RFC3339Nano))
			b.WriteString(itoa(int(st.Size())))
		}
		b.WriteByte('|')
	}
	return b.String()
}

// readAntigravity decodes a conversation database into blocks.
func readAntigravity(path string) ([]Block, map[int]int, error) {
	agyCache.Lock()
	c := agyCache.m[path]
	if c == nil {
		c = &agyConv{}
		agyCache.m[path] = c
	}
	agyCache.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	stamp := fileStamp(path)
	if stamp == c.stamp && c.blocks != nil {
		return c.blocks, c.unknown, nil
	}
	var blocks []Block
	var unknown map[int]int
	var err error
	// The CLI may be writing: a torn read is retried.
	for attempt := 0; attempt < 3; attempt++ {
		blocks, unknown, err = decodeAntigravity(path)
		if err == nil {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if err != nil {
		return nil, nil, err
	}
	c.stamp, c.blocks, c.unknown = stamp, blocks, unknown
	return blocks, unknown, nil
}

func decodeAntigravity(path string) ([]Block, map[int]int, error) {
	db, closeDB, err := openSQLite(path)
	if err != nil {
		return nil, nil, err
	}
	defer closeDB()
	root, cols, err := db.tableInfo("steps")
	if err != nil {
		return nil, nil, err
	}
	typeCol, okType := cols["step_type"]
	if !okType {
		typeCol = 1
	}
	payloadCol, okPayload := cols["step_payload"]
	if !okPayload {
		payloadCol = 9
	}
	type step struct {
		idx     int64
		typ     int64
		payload []byte
	}
	var steps []step
	err = db.walk(root, func(r sqliteRow) bool {
		if typeCol >= len(r.Cols) || payloadCol >= len(r.Cols) {
			return true
		}
		typ, _ := r.Cols[typeCol].(int64)
		payload, _ := r.Cols[payloadCol].([]byte)
		steps = append(steps, step{r.RowID, typ, payload})
		return true
	})
	if err != nil {
		return nil, nil, err
	}
	sort.Slice(steps, func(i, j int) bool { return steps[i].idx < steps[j].idx })
	var out []Block
	unknown := map[int]int{}
	turn := 0
	calls := map[string]int{}
	subagents := map[string]int{} // child conversation id → its call
	for _, s := range steps {
		fs, ok := pbParse(s.payload)
		if !ok {
			unknown[int(s.typ)]++
			continue
		}
		ts := pbTime(fs, 5, 1)
		switch s.typ {
		case 14:
			text := strings.TrimSpace(pbString(fs, 19, 2))
			if text == "" {
				text = strings.TrimSpace(pbString(fs, 19, 3, 1))
			}
			if text == "" {
				continue
			}
			turn++
			out = append(out, Block{Kind: "prompt", Label: "Prompt", Role: "user", Text: text, Timestamp: ts, Turn: turn})
		case 15:
			if turn == 0 {
				continue
			}
			if text := strings.TrimSpace(pbString(fs, 20, 3)); text != "" {
				out = append(out, Block{Kind: "thinking", Label: "Thinking", Role: "assistant", Text: text, Timestamp: ts, Turn: turn})
			}
			for _, call := range pbGet(fs, 20, 7) {
				sub, ok := pbParse(call.bytes)
				if !ok {
					continue
				}
				id, name, args := pbString(sub, 1), pbString(sub, 2), pbString(sub, 3)
				if name == "" {
					continue
				}
				summary := toolSummary(agyToolName(name), json.RawMessage(args))
				label := agyToolLabel(name)
				if summary != "" {
					label += " · " + summary
				}
				calls[id] = len(out)
				out = append(out, Block{Kind: "tool", Label: "Tool", Role: "assistant", Text: label, Timestamp: ts, Turn: turn,
					Tool: &ToolBlock{ID: id, Name: name, Summary: summary, Input: clip(args, 4000), Status: "running", StartMs: parseTime(ts)}})
			}
			if text := strings.TrimSpace(pbString(fs, 20, 1)); text != "" {
				out = append(out, Block{Kind: "response", Label: "Response", Role: "assistant", Text: text, Timestamp: ts, Turn: turn})
			}
		case 132:
			call := pbGet(fs, 5, 4)
			if len(call) == 0 {
				continue
			}
			sub, ok := pbParse(call[0].bytes)
			if !ok {
				continue
			}
			i, ok := calls[pbString(sub, 1)]
			if !ok || out[i].Tool == nil {
				continue
			}
			// A subagent runs on after its call returns: it stays running
			// until it messages back.
			if child := agySubagentID(fs); child != "" && out[i].Tool.Name == "invoke_subagent" {
				subagents[child] = i
				continue
			}
			out[i].Tool.Status = "done"
		case 101:
			if call := pbGet(fs, 5, 4); len(call) > 0 {
				if sub, ok := pbParse(call[0].bytes); ok {
					if i, ok := calls[pbString(sub, 1)]; ok && out[i].Tool != nil {
						out[i].Tool.Status = "done"
					}
				}
			}
			// A message from a subagent this conversation started.
			if from := agyMessageSender(fs); from != "" {
				if i, ok := subagents[from]; ok {
					out[i].Tool.Status = "done"
					delete(subagents, from)
				}
			}
		case 17:
			msg := strings.TrimSpace(pbString(fs, 24, 1))
			if msg == "" {
				msg = strings.TrimSpace(pbString(fs, 24, 2))
			}
			if msg != "" && turn > 0 {
				out = append(out, Block{Kind: "response", Label: "Error", Role: "assistant", Text: "⚠️ " + msg, Timestamp: ts, Turn: turn, Phase: "error"})
			}
		case 23:
			// usage metrics
		default:
			unknown[int(s.typ)]++
		}
	}
	// Tool calls of a finished conversation that never got a result step.
	if n := len(out); n > 0 && out[n-1].Kind == "response" {
		for i := range out {
			if out[i].Tool != nil && out[i].Tool.Status == "running" && out[i].Turn < out[n-1].Turn {
				out[i].Tool.Status = "done"
			}
		}
	}
	if out == nil {
		out = []Block{}
	}
	return out, unknown, nil
}

var agyChildRe = regexp.MustCompile(`"conversationId":\s*"([0-9a-f-]{36})"`)

// agySubagentID is the conversation id of the subagent an invoke_subagent
// step created ("Created the following subagent: {conversationId…}").
func agySubagentID(fs []pb) string {
	if m := agyChildRe.FindStringSubmatch(pbString(fs, 140, 2, 1)); m != nil {
		return m[1]
	}
	return ""
}

// agyMessageSender is the conversation that sent a message step.
func agyMessageSender(fs []pb) string {
	if pbString(fs, 114, 3) != "agent_message" {
		return ""
	}
	return pbString(fs, 114, 4, 3)
}

// agyWaiting reports whether a conversation's last turn still waits on a
// subagent: the CLI is back at its prompt but the turn is not over.
func agyWaiting(path string) bool {
	blocks, _, err := readAntigravity(path)
	if err != nil || len(blocks) == 0 {
		return false
	}
	last := blocks[len(blocks)-1].Turn
	for i := len(blocks) - 1; i >= 0 && blocks[i].Turn == last; i-- {
		t := blocks[i].Tool
		if t != nil && t.Name == "invoke_subagent" && t.Status == "running" && time.Since(time.UnixMilli(t.StartMs)) < 2*time.Hour {
			return true
		}
	}
	return false
}

func agyToolName(name string) string {
	switch name {
	case "run_command":
		return "Bash"
	case "view_file", "read_file":
		return "Read"
	case "write_to_file", "write_file", "replace_file_content", "multi_replace_file_content", "edit_file":
		return "Edit"
	case "list_dir", "list_directory":
		return "Read"
	case "read_url_content":
		return "WebFetch"
	case "search_web":
		return "WebSearch"
	case "grep_search", "find_by_name":
		return "Grep"
	}
	return name
}

func agyToolLabel(name string) string {
	switch name {
	case "run_command":
		return "Shell"
	case "view_file", "read_file":
		return "Read"
	case "write_to_file", "write_file":
		return "Write"
	case "list_dir", "list_directory":
		return "List"
	case "grep_search":
		return "Search"
	case "replace_file_content", "multi_replace_file_content", "edit_file":
		return "Edit"
	}
	return name
}

// agyWorkspace returns the folder a conversation was opened in.
func agyWorkspace(path string) string {
	db, closeDB, err := openSQLite(path)
	if err != nil {
		return ""
	}
	defer closeDB()
	root, err := db.tableRoot("trajectory_metadata_blob")
	if err != nil {
		return ""
	}
	var ws string
	_ = db.walk(root, func(r sqliteRow) bool {
		if len(r.Cols) >= 2 {
			if b, ok := r.Cols[1].([]byte); ok {
				if i := bytes.Index(b, []byte("file://")); i >= 0 {
					rest := b[i+7:]
					end := 0
					for end < len(rest) && rest[end] >= 0x20 && rest[end] != '"' {
						end++
					}
					ws = string(rest[:end])
					for !utf8.ValidString(ws) && len(ws) > 0 {
						ws = ws[:len(ws)-1]
					}
				}
			}
		}
		return false
	})
	return strings.TrimRight(ws, "/")
}

// trackAntigravity finds the conversation database of a session: the one
// it resumed, else the first conversation opened in its folder after it
// started that no other session claims.
func (e *Engine) trackAntigravity(rs *runtimeSession) {
	rs.mu.Lock()
	s := *rs.s
	start := rs.startAt
	rs.mu.Unlock()
	dir := filepath.Join(antigravityDir(), "conversations")
	if s.ResumeSessionID != "" {
		p := filepath.Join(dir, s.ResumeSessionID+".db")
		rs.mu.Lock()
		lp, lpAt := rs.lastPrompt, rs.lastPromptAt
		rs.mu.Unlock()
		stale := false
		if lp != "" && !strings.HasPrefix(lp, "/") && !strings.HasPrefix(lp, "!") && time.Since(lpAt) > 8*time.Second {
			// The CLI may have moved to another conversation (/clear, /resume).
			if b, _, err := readAntigravity(p); err == nil && !holdsPrompt(b, lp) {
				stale = true
			}
		}
		if _, err := os.Stat(p); err == nil && !stale {
			if s.TranscriptPath != p {
				rs.mu.Lock()
				rs.s.TranscriptPath = p
				rs.mu.Unlock()
				e.markDirty()
			}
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
	ents, _ := os.ReadDir(dir)
	var cands []string
	for _, en := range ents {
		name := en.Name()
		if !strings.HasSuffix(name, ".db") {
			continue
		}
		p := filepath.Join(dir, name)
		if claimed[p] {
			continue
		}
		info, err := en.Info()
		if err != nil {
			continue
		}
		mod := info.ModTime()
		if st, err := os.Stat(p + "-wal"); err == nil && st.ModTime().After(mod) {
			mod = st.ModTime()
		}
		if mod.Before(start.Add(-5*time.Second)) || agyWorkspace(p) != s.WorkingDir {
			continue
		}
		cands = append(cands, p)
	}
	read := func(p string) []Block { b, _, _ := readAntigravity(p); return b }
	if best := pickConversation(cands, read, lastPrompt, s.Adopted == "", start); best != "" {
		rs.mu.Lock()
		rs.s.TranscriptPath = best
		rs.s.ResumeSessionID = strings.TrimSuffix(filepath.Base(best), ".db")
		rs.mu.Unlock()
		e.markDirty()
	}
}

func (e *Engine) antigravityConversation(rs *runtimeSession) ([]Block, error) {
	rs.mu.Lock()
	path := rs.s.TranscriptPath
	rs.mu.Unlock()
	if path == "" {
		e.trackAntigravity(rs)
		rs.mu.Lock()
		path = rs.s.TranscriptPath
		rs.mu.Unlock()
	}
	if path == "" {
		return []Block{}, nil
	}
	blocks, _, err := readAntigravity(path)
	if err != nil {
		return []Block{}, nil
	}
	return blocks, nil
}
