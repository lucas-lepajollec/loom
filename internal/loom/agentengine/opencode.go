package agentengine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// OpenCode stores all sessions in one SQLite database in WAL mode under
// ~/.local/share/opencode/opencode.db (or $XDG_DATA_HOME/opencode/opencode.db).
// Observed with OpenCode 2.4.2 (see compatibility.json):
//
//	session_v2       one row per session (id, parent_id, directory, version, model, time_created, time_updated)
//	session_message  one row per turn event (id, session_id, type, seq, time_created, data JSON)
//	session_part     parts of an assistant message (message_id, session_id, ordinal, type, call_id, time_created, data JSON)
//
// Migrated 1.x messages carry their parts inline in session_message.data.content;
// older 1.x databases that predate session_v2 use session, message and part.

func openCodeDBPath() string {
	if p := os.Getenv("OPENCODE_DB_PATH"); p != "" {
		return p
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "opencode", "opencode.db")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "opencode", "opencode.db")
}

type openCodeMeta struct {
	ID           string
	ParentID     string
	Directory    string
	Title        string
	Version      string
	Model        string
	TimeCreated  int64
	TimeUpdated  int64
	InputTokens  int64
	OutputTokens int64
	Cost         float64
}

type openCodeConv struct {
	mu     sync.Mutex
	stamp  string
	blocks []Block
	meta   openCodeMeta
	edits  []EditEntry
	used   time.Time
}

var openCodeCache = struct {
	sync.Mutex
	m map[string]*openCodeConv
}{m: map[string]*openCodeConv{}}

// readOpenCode decodes one OpenCode session from the SQLite database at path.
func readOpenCode(path, sessionID string) ([]Block, openCodeMeta, []EditEntry, error) {
	key := path + "\x00" + sessionID
	openCodeCache.Lock()
	c := openCodeCache.m[key]
	if c == nil {
		c = &openCodeConv{}
		openCodeCache.m[key] = c
		if len(openCodeCache.m) > 64 {
			var oldest string
			var at time.Time
			for k, v := range openCodeCache.m {
				if oldest == "" || v.used.Before(at) {
					oldest, at = k, v.used
				}
			}
			delete(openCodeCache.m, oldest)
		}
	}
	c.used = time.Now()
	openCodeCache.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	stamp := fileStamp(path)
	if stamp == c.stamp && c.blocks != nil {
		return append([]Block(nil), c.blocks...), c.meta, append([]EditEntry(nil), c.edits...), nil
	}
	var blocks []Block
	var meta openCodeMeta
	var edits []EditEntry
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		blocks, meta, edits, err = decodeOpenCode(path, sessionID)
		if err == nil {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if err != nil {
		return nil, openCodeMeta{}, nil, err
	}
	c.stamp, c.blocks, c.meta, c.edits = stamp, blocks, meta, edits
	return append([]Block(nil), blocks...), meta, append([]EditEntry(nil), edits...), nil
}

// listOpenCodeSessions reads session metadata rows from session_v2 (or legacy
// session) for matching a Loom session to an OpenCode session.
func listOpenCodeSessions(path string) ([]openCodeMeta, error) {
	var out []openCodeMeta
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		out, err = decodeOpenCodeSessions(path)
		if err == nil {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	return out, err
}

func decodeOpenCodeSessions(path string) ([]openCodeMeta, error) {
	db, closeDB, err := openSQLite(path)
	if err != nil {
		return nil, err
	}
	defer closeDB()
	return readOpenCodeSessionTable(db)
}

func readOpenCodeSessionTable(db *sqliteDB) ([]openCodeMeta, error) {
	seen := map[string]openCodeMeta{}
	readTable := func(name string) error {
		root, cols, err := db.tableInfo(name)
		if err != nil {
			return err
		}
		return db.walk(root, func(r sqliteRow) bool {
			id := colStr(r, cols, "id")
			if id == "" {
				return true
			}
			m := openCodeMeta{
				ID:           id,
				ParentID:     colStr(r, cols, "parent_id"),
				Directory:    strings.TrimRight(colStr(r, cols, "directory"), "/"),
				Title:        colStr(r, cols, "title"),
				Version:      colStr(r, cols, "version"),
				Model:        parseOpenCodeModelField(colStr(r, cols, "model")),
				TimeCreated:  colInt(r, cols, "time_created"),
				TimeUpdated:  colInt(r, cols, "time_updated"),
				InputTokens:  colInt(r, cols, "tokens_input"),
				OutputTokens: colInt(r, cols, "tokens_output"),
				Cost:         colFloat(r, cols, "cost"),
			}
			if prev, ok := seen[id]; !ok || m.TimeUpdated > prev.TimeUpdated {
				seen[id] = m
			}
			return true
		})
	}
	err2 := readTable("session_v2")
	err1 := readTable("session")
	if err2 != nil && err1 != nil {
		return nil, err2
	}
	out := make([]openCodeMeta, 0, len(seen))
	for _, m := range seen {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TimeUpdated > out[j].TimeUpdated })
	return out, nil
}

func parseOpenCodeModelField(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if raw[0] == '{' {
		var m struct {
			ID      string `json:"id"`
			ModelID string `json:"modelID"`
		}
		if json.Unmarshal([]byte(raw), &m) == nil {
			return firstNonEmpty(m.ID, m.ModelID)
		}
	}
	return raw
}

func msToRFC3339(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339Nano)
}

func decodeOpenCode(path, sessionID string) ([]Block, openCodeMeta, []EditEntry, error) {
	db, closeDB, err := openSQLite(path)
	if err != nil {
		return nil, openCodeMeta{}, nil, err
	}
	defer closeDB()

	var meta openCodeMeta
	if sessions, err := readOpenCodeSessionTable(db); err == nil {
		for _, s := range sessions {
			if s.ID == sessionID {
				meta = s
				break
			}
		}
	}

	blocks, edits, usedV2, err := decodeOpenCodeV2(db, sessionID, &meta)
	if err != nil {
		return nil, openCodeMeta{}, nil, err
	}
	if !usedV2 {
		v1Blocks, v1Edits, err1 := decodeOpenCodeV1(db, sessionID, &meta)
		if err1 == nil && len(v1Blocks) > 0 {
			blocks, edits = v1Blocks, v1Edits
		}
	}
	if blocks == nil {
		blocks = []Block{}
	}
	if edits == nil {
		edits = []EditEntry{}
	}
	return blocks, meta, edits, nil
}

type ocMsgRow struct {
	id          string
	typ         string
	seq         int64
	timeCreated int64
	data        string
}

type ocPartRow struct {
	id          string
	messageID   string
	ordinal     int64
	typ         string
	callID      string
	timeCreated int64
	data        string
}

func decodeOpenCodeV2(db *sqliteDB, sessionID string, meta *openCodeMeta) ([]Block, []EditEntry, bool, error) {
	msgRoot, msgCols, err := db.tableInfo("session_message")
	if err != nil {
		return nil, nil, false, nil
	}
	var msgs []ocMsgRow
	sidCol, ok := msgCols["session_id"]
	if !ok {
		return nil, nil, false, nil
	}
	if err := db.walkColEq(msgRoot, sidCol, sessionID, func(r sqliteRow) bool {
		msgs = append(msgs, ocMsgRow{
			id:          colStr(r, msgCols, "id"),
			typ:         colStr(r, msgCols, "type"),
			seq:         colInt(r, msgCols, "seq"),
			timeCreated: colInt(r, msgCols, "time_created"),
			data:        colStr(r, msgCols, "data"),
		})
		return true
	}); err != nil {
		return nil, nil, false, err
	}
	if len(msgs) == 0 {
		return nil, nil, false, nil
	}
	sort.Slice(msgs, func(i, j int) bool {
		if msgs[i].seq != msgs[j].seq {
			return msgs[i].seq < msgs[j].seq
		}
		if msgs[i].timeCreated != msgs[j].timeCreated {
			return msgs[i].timeCreated < msgs[j].timeCreated
		}
		return msgs[i].id < msgs[j].id
	})

	partsByMsg := map[string][]ocPartRow{}
	if partRoot, partCols, err := db.tableInfo("session_part"); err == nil {
		if psidCol, ok := partCols["session_id"]; ok {
			if err := db.walkColEq(partRoot, psidCol, sessionID, func(r sqliteRow) bool {
				mid := colStr(r, partCols, "message_id")
				partsByMsg[mid] = append(partsByMsg[mid], ocPartRow{
					messageID:   mid,
					ordinal:     colInt(r, partCols, "ordinal"),
					typ:         colStr(r, partCols, "type"),
					callID:      colStr(r, partCols, "call_id"),
					timeCreated: colInt(r, partCols, "time_created"),
					data:        colStr(r, partCols, "data"),
				})
				return true
			}); err != nil {
				return nil, nil, false, err
			}
		}
		for mid := range partsByMsg {
			list := partsByMsg[mid]
			sort.Slice(list, func(i, j int) bool {
				if list[i].ordinal != list[j].ordinal {
					return list[i].ordinal < list[j].ordinal
				}
				return list[i].timeCreated < list[j].timeCreated
			})
			partsByMsg[mid] = list
		}
	}

	var out []Block
	var edits []EditEntry
	turn := 0
	var totalIn, totalOut int64
	var totalCost float64
	for _, m := range msgs {
		var d struct {
			Text    string            `json:"text"`
			Content []json.RawMessage `json:"content"`
			Model   *struct {
				ID      string `json:"id"`
				ModelID string `json:"modelID"`
			} `json:"model"`
			ModelID string          `json:"modelID"`
			Error   json.RawMessage `json:"error"`
			Finish  string          `json:"finish"`
			Outcome string          `json:"outcome"`
			Cost    float64         `json:"cost"`
			Time    struct {
				Created   int64 `json:"created"`
				Completed int64 `json:"completed"`
			} `json:"time"`
			Tokens *struct {
				Input  int64 `json:"input"`
				Output int64 `json:"output"`
			} `json:"tokens"`
		}
		_ = json.Unmarshal([]byte(m.data), &d)
		msgMs := m.timeCreated
		if d.Time.Created > 0 {
			msgMs = d.Time.Created
		}
		ts := msToRFC3339(msgMs)
		if d.Model != nil {
			if mid := firstNonEmpty(d.Model.ID, d.Model.ModelID); mid != "" {
				meta.Model = mid
			}
		} else if d.ModelID != "" {
			meta.Model = d.ModelID
		}
		if d.Tokens != nil {
			totalIn += d.Tokens.Input
			totalOut += d.Tokens.Output
		}
		totalCost += d.Cost
		switch m.typ {
		case "user":
			text := strings.TrimSpace(d.Text)
			if text == "" {
				var texts []string
				for _, pr := range partsByMsg[m.id] {
					if pr.typ == "text" {
						var tp struct {
							Text string `json:"text"`
						}
						if json.Unmarshal([]byte(pr.data), &tp) == nil && strings.TrimSpace(tp.Text) != "" {
							texts = append(texts, tp.Text)
						}
					}
				}
				text = strings.TrimSpace(strings.Join(texts, "\n"))
			}
			if text == "" {
				continue
			}
			turn++
			out = append(out, Block{Kind: "prompt", Label: "Prompt", Role: "user", Text: text, Timestamp: ts, Turn: turn})
		case "compaction":
			out = append(out, Block{Kind: "compact", Label: "Compacted", Role: "system", Text: "Conversation compacted", Timestamp: ts, Turn: turn})
		case "assistant":
			if rows := partsByMsg[m.id]; len(rows) > 0 {
				for _, pr := range rows {
					appendOpenCodePart(&out, &edits, json.RawMessage(pr.data), pr.callID, pr.timeCreated, msgMs, turn)
				}
			} else {
				for _, raw := range d.Content {
					appendOpenCodePart(&out, &edits, raw, "", msgMs, msgMs, turn)
				}
			}
			appendOpenCodeError(&out, d.Error, msgMs, d.Time.Completed, turn)
		}
	}
	if meta.InputTokens == 0 && totalIn > 0 {
		meta.InputTokens = totalIn
	}
	if meta.OutputTokens == 0 && totalOut > 0 {
		meta.OutputTokens = totalOut
	}
	if meta.Cost == 0 {
		meta.Cost = totalCost
	}
	return out, edits, true, nil
}

func decodeOpenCodeV1(db *sqliteDB, sessionID string, meta *openCodeMeta) ([]Block, []EditEntry, error) {
	msgRoot, msgCols, err := db.tableInfo("message")
	if err != nil {
		return nil, nil, err
	}
	var msgs []ocMsgRow
	sidCol, ok := msgCols["session_id"]
	if !ok {
		return nil, nil, nil
	}
	if err := db.walkColEq(msgRoot, sidCol, sessionID, func(r sqliteRow) bool {
		msgs = append(msgs, ocMsgRow{
			id:          colStr(r, msgCols, "id"),
			timeCreated: colInt(r, msgCols, "time_created"),
			data:        colStr(r, msgCols, "data"),
		})
		return true
	}); err != nil {
		return nil, nil, err
	}
	if len(msgs) == 0 {
		return nil, nil, nil
	}
	sort.Slice(msgs, func(i, j int) bool {
		if msgs[i].timeCreated != msgs[j].timeCreated {
			return msgs[i].timeCreated < msgs[j].timeCreated
		}
		return msgs[i].id < msgs[j].id
	})

	partsByMsg := map[string][]ocPartRow{}
	if partRoot, partCols, err := db.tableInfo("part"); err == nil {
		if psidCol, ok := partCols["session_id"]; ok {
			if err := db.walkColEq(partRoot, psidCol, sessionID, func(r sqliteRow) bool {
				mid := colStr(r, partCols, "message_id")
				partsByMsg[mid] = append(partsByMsg[mid], ocPartRow{
					id:          colStr(r, partCols, "id"),
					messageID:   mid,
					timeCreated: colInt(r, partCols, "time_created"),
					data:        colStr(r, partCols, "data"),
				})
				return true
			}); err != nil {
				return nil, nil, err
			}
		}
		for mid := range partsByMsg {
			list := partsByMsg[mid]
			sort.Slice(list, func(i, j int) bool {
				if list[i].timeCreated != list[j].timeCreated {
					return list[i].timeCreated < list[j].timeCreated
				}
				return list[i].id < list[j].id
			})
			partsByMsg[mid] = list
		}
	}

	var out []Block
	var edits []EditEntry
	turn := 0
	for _, m := range msgs {
		var d struct {
			Role    string `json:"role"`
			ModelID string `json:"modelID"`
			Model   *struct {
				ID      string `json:"id"`
				ModelID string `json:"modelID"`
			} `json:"model"`
			Error json.RawMessage `json:"error"`
			Time  struct {
				Created   int64 `json:"created"`
				Completed int64 `json:"completed"`
			} `json:"time"`
		}
		_ = json.Unmarshal([]byte(m.data), &d)
		msgMs := m.timeCreated
		if d.Time.Created > 0 {
			msgMs = d.Time.Created
		}
		ts := msToRFC3339(msgMs)
		if d.ModelID != "" {
			meta.Model = d.ModelID
		} else if d.Model != nil {
			if mid := firstNonEmpty(d.Model.ID, d.Model.ModelID); mid != "" {
				meta.Model = mid
			}
		}
		switch d.Role {
		case "user":
			var texts []string
			for _, pr := range partsByMsg[m.id] {
				var p struct {
					Type      string `json:"type"`
					Text      string `json:"text"`
					Synthetic bool   `json:"synthetic"`
					Ignored   bool   `json:"ignored"`
				}
				if json.Unmarshal([]byte(pr.data), &p) == nil && p.Type == "text" && !p.Synthetic && !p.Ignored {
					if t := strings.TrimSpace(p.Text); t != "" {
						texts = append(texts, t)
					}
				}
			}
			text := strings.TrimSpace(strings.Join(texts, "\n"))
			if text == "" {
				continue
			}
			turn++
			out = append(out, Block{Kind: "prompt", Label: "Prompt", Role: "user", Text: text, Timestamp: ts, Turn: turn})
		case "assistant":
			for _, pr := range partsByMsg[m.id] {
				appendOpenCodePart(&out, &edits, json.RawMessage(pr.data), "", pr.timeCreated, msgMs, turn)
			}
			appendOpenCodeError(&out, d.Error, msgMs, d.Time.Completed, turn)
		}
	}
	return out, edits, nil
}

func appendOpenCodeError(out *[]Block, raw json.RawMessage, createdMs, completedMs int64, turn int) {
	if len(raw) == 0 || string(raw) == "null" {
		return
	}
	kind, msg := parseOpenCodeError(raw)
	tsMs := completedMs
	if tsMs == 0 {
		tsMs = createdMs
	}
	ts := msToRFC3339(tsMs)
	if isOpenCodeAbort(kind, msg) {
		closeRunningTools(*out, turn, "error")
		*out = append(*out, Block{Kind: "prompt", Label: "Prompt", Role: "user", Text: "[Request interrupted by user]", Timestamp: ts, Turn: turn})
		return
	}
	if msg != "" && turn > 0 {
		closeRunningTools(*out, turn, "error")
		*out = append(*out, Block{Kind: "response", Label: "Error", Role: "assistant", Text: "⚠️ " + msg, Timestamp: ts, Turn: turn, Phase: "error"})
	}
}

func closeRunningTools(blocks []Block, turn int, status string) {
	for i := len(blocks) - 1; i >= 0; i-- {
		if blocks[i].Turn < turn {
			break
		}
		if blocks[i].Tool != nil && blocks[i].Tool.Status == "running" {
			t := *blocks[i].Tool
			t.Status = status
			blocks[i].Tool = &t
		}
	}
}

func parseOpenCodeError(raw json.RawMessage) (string, string) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", ""
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return "", strings.TrimSpace(s)
	}
	var e struct {
		Type    string `json:"type"`
		Name    string `json:"name"`
		Message string `json:"message"`
		Data    *struct {
			Message string `json:"message"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return "", ""
	}
	kind := firstNonEmpty(e.Type, e.Name)
	msg := e.Message
	if msg == "" && e.Data != nil {
		msg = e.Data.Message
	}
	if msg == "" {
		msg = kind
	}
	return strings.TrimSpace(kind), strings.TrimSpace(msg)
}

func isOpenCodeAbort(kind, msg string) bool {
	k := strings.ToLower(kind)
	m := strings.ToLower(msg)
	return k == "aborted" || k == "messageabortederror" || m == "aborted" || m == "operation aborted"
}

type openCodePart struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	CallID    string `json:"callID"`
	Name      string `json:"name"`
	Tool      string `json:"tool"`
	Text      string `json:"text"`
	Synthetic bool   `json:"synthetic"`
	Ignored   bool   `json:"ignored"`
	Time      struct {
		Start     int64 `json:"start"`
		End       int64 `json:"end"`
		Created   int64 `json:"created"`
		Ran       int64 `json:"ran"`
		Completed int64 `json:"completed"`
	} `json:"time"`
	State *struct {
		Status   string          `json:"status"`
		Title    string          `json:"title"`
		Input    json.RawMessage `json:"input"`
		Output   string          `json:"output"`
		Content  json.RawMessage `json:"content"`
		Error    json.RawMessage `json:"error"`
		Metadata *struct {
			Output   string `json:"output"`
			Exit     *int   `json:"exit"`
			Diff     string `json:"diff"`
			FilePath string `json:"filepath"`
			Exists   *bool  `json:"exists"`
			FileDiff *struct {
				File      string `json:"file"`
				Patch     string `json:"patch"`
				Additions int    `json:"additions"`
				Deletions int    `json:"deletions"`
			} `json:"filediff"`
			ToolCalls []struct {
				Tool   string `json:"tool"`
				Status string `json:"status"`
			} `json:"toolCalls"`
		} `json:"metadata"`
		Time struct {
			Start int64 `json:"start"`
			End   int64 `json:"end"`
		} `json:"time"`
	} `json:"state"`
}

func appendOpenCodePart(out *[]Block, edits *[]EditEntry, raw json.RawMessage, rowCallID string, partMs, msgMs int64, turn int) {
	var p openCodePart
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	startMs := firstNonZero(p.Time.Start, p.Time.Created, partMs, msgMs)
	if p.State != nil && p.State.Time.Start > 0 && p.Time.Start == 0 && p.Time.Created == 0 {
		startMs = p.State.Time.Start
	}
	ts := msToRFC3339(startMs)
	switch p.Type {
	case "reasoning":
		if t := strings.TrimSpace(p.Text); t != "" && turn > 0 {
			*out = append(*out, Block{Kind: "thinking", Label: "Thinking", Role: "assistant", Text: t, Timestamp: ts, Turn: turn})
		}
	case "text":
		if p.Synthetic || p.Ignored {
			return
		}
		if t := strings.TrimSpace(p.Text); t != "" && turn > 0 {
			*out = append(*out, Block{Kind: "response", Label: "Response", Role: "assistant", Text: t, Timestamp: ts, Turn: turn})
		}
	case "compaction":
		*out = append(*out, Block{Kind: "compact", Label: "Compacted", Role: "system", Text: "Conversation compacted", Timestamp: ts, Turn: turn})
	case "tool":
		if turn == 0 {
			return
		}
		rawName := firstNonEmpty(p.Name, p.Tool)
		if rawName == "" {
			return
		}
		normName := openCodeToolName(rawName)
		id := firstNonEmpty(p.ID, p.CallID, rowCallID)
		status := "running"
		var inputRaw json.RawMessage
		var output, title string
		var exit *int
		var files []string
		if st := p.State; st != nil {
			inputRaw = st.Input
			title = st.Title
			switch strings.ToLower(st.Status) {
			case "completed":
				status = "done"
			case "error":
				status = "error"
			case "pending", "running", "":
				status = "running"
			default:
				status = "done"
			}
			output = openCodeToolOutput(st.Output, st.Content, st.Error)
			if st.Metadata != nil {
				if st.Metadata.Exit != nil {
					code := *st.Metadata.Exit
					exit = &code
					if code != 0 && status == "done" {
						status = "error"
					}
				}
				if output == "" && st.Metadata.Output != "" {
					output = st.Metadata.Output
				}
			}
		}
		summary := openCodeToolSummary(rawName, normName, inputRaw, title, p.State)
		if normName == "Edit" || normName == "Write" || normName == "Read" {
			fp := openCodeFilePath(inputRaw, p.State)
			if fp != "" {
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
		*out = append(*out, Block{
			Kind: "tool", Label: "Tool", Role: "assistant", Text: label, Timestamp: ts, Turn: turn,
			Tool: &ToolBlock{
				ID:      id,
				Name:    normName,
				Summary: summary,
				Input:   clip(string(inputRaw), 4000),
				Output:  clip(output, 4000),
				Status:  status,
				Exit:    exit,
				Files:   files,
				StartMs: startMs,
			},
		})
		if status == "done" && p.State != nil {
			endMs := firstNonZero(p.Time.Completed, p.Time.End, p.State.Time.End, startMs)
			if ent, ok := openCodeEditEntry(id, rawName, normName, endMs, inputRaw, p.State); ok {
				*edits = append(*edits, ent)
			}
		}
	}
}

func openCodeToolName(name string) string {
	switch strings.ToLower(name) {
	case "bash", "shell":
		return "Shell"
	case "read":
		return "Read"
	case "edit", "apply_patch":
		return "Edit"
	case "write":
		return "Write"
	case "glob":
		return "Glob"
	case "grep":
		return "Grep"
	case "webfetch":
		return "WebFetch"
	case "websearch":
		return "WebSearch"
	case "task":
		return "Task"
	case "todowrite":
		return "TodoWrite"
	case "question":
		return "AskUserQuestion"
	default:
		return name
	}
}

func openCodeToolOutput(outStr string, content json.RawMessage, errRaw json.RawMessage) string {
	var parts []string
	if _, msg := parseOpenCodeError(errRaw); msg != "" {
		parts = append(parts, msg)
	}
	if strings.TrimSpace(outStr) != "" {
		parts = append(parts, outStr)
	} else if len(content) > 0 {
		if t := toolResultText(content); strings.TrimSpace(t) != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}

func openCodeToolSummary(rawName, normName string, input json.RawMessage, title string, st *struct {
	Status   string          `json:"status"`
	Title    string          `json:"title"`
	Input    json.RawMessage `json:"input"`
	Output   string          `json:"output"`
	Content  json.RawMessage `json:"content"`
	Error    json.RawMessage `json:"error"`
	Metadata *struct {
		Output   string `json:"output"`
		Exit     *int   `json:"exit"`
		Diff     string `json:"diff"`
		FilePath string `json:"filepath"`
		Exists   *bool  `json:"exists"`
		FileDiff *struct {
			File      string `json:"file"`
			Patch     string `json:"patch"`
			Additions int    `json:"additions"`
			Deletions int    `json:"deletions"`
		} `json:"filediff"`
		ToolCalls []struct {
			Tool   string `json:"tool"`
			Status string `json:"status"`
		} `json:"toolCalls"`
	} `json:"metadata"`
	Time struct {
		Start int64 `json:"start"`
		End   int64 `json:"end"`
	} `json:"time"`
}) string {
	if strings.EqualFold(rawName, "execute") {
		if st != nil && st.Metadata != nil && len(st.Metadata.ToolCalls) > 0 {
			var names []string
			seen := map[string]bool{}
			for _, tc := range st.Metadata.ToolCalls {
				if tc.Tool != "" && !seen[tc.Tool] {
					seen[tc.Tool] = true
					names = append(names, tc.Tool)
				}
			}
			if len(names) > 2 {
				return clip(names[0]+", "+names[1]+" (+"+itoa(len(names)-2)+")", 200)
			}
			if len(names) > 0 {
				return clip(strings.Join(names, ", "), 200)
			}
		}
		var in struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(input, &in) == nil && strings.TrimSpace(in.Code) != "" {
			for _, line := range strings.Split(in.Code, "\n") {
				if l := strings.TrimSpace(line); l != "" && !strings.HasPrefix(l, "//") {
					return clip(l, 200)
				}
			}
		}
	}
	if s := toolSummary(normName, input); s != "" {
		return s
	}
	return clip(strings.TrimSpace(title), 200)
}

func openCodeFilePath(input json.RawMessage, st *struct {
	Status   string          `json:"status"`
	Title    string          `json:"title"`
	Input    json.RawMessage `json:"input"`
	Output   string          `json:"output"`
	Content  json.RawMessage `json:"content"`
	Error    json.RawMessage `json:"error"`
	Metadata *struct {
		Output   string `json:"output"`
		Exit     *int   `json:"exit"`
		Diff     string `json:"diff"`
		FilePath string `json:"filepath"`
		Exists   *bool  `json:"exists"`
		FileDiff *struct {
			File      string `json:"file"`
			Patch     string `json:"patch"`
			Additions int    `json:"additions"`
			Deletions int    `json:"deletions"`
		} `json:"filediff"`
		ToolCalls []struct {
			Tool   string `json:"tool"`
			Status string `json:"status"`
		} `json:"toolCalls"`
	} `json:"metadata"`
	Time struct {
		Start int64 `json:"start"`
		End   int64 `json:"end"`
	} `json:"time"`
}) string {
	var in struct {
		FilePath  string `json:"filePath"`
		FilePath2 string `json:"file_path"`
		Path      string `json:"path"`
	}
	if json.Unmarshal(input, &in) == nil {
		if fp := firstNonEmpty(in.FilePath, in.FilePath2, in.Path); fp != "" {
			return fp
		}
	}
	if st != nil && st.Metadata != nil {
		if st.Metadata.FileDiff != nil && st.Metadata.FileDiff.File != "" {
			return st.Metadata.FileDiff.File
		}
		if st.Metadata.FilePath != "" {
			return st.Metadata.FilePath
		}
	}
	return ""
}

func openCodeEditEntry(id, rawName, normName string, ts int64, input json.RawMessage, st *struct {
	Status   string          `json:"status"`
	Title    string          `json:"title"`
	Input    json.RawMessage `json:"input"`
	Output   string          `json:"output"`
	Content  json.RawMessage `json:"content"`
	Error    json.RawMessage `json:"error"`
	Metadata *struct {
		Output   string `json:"output"`
		Exit     *int   `json:"exit"`
		Diff     string `json:"diff"`
		FilePath string `json:"filepath"`
		Exists   *bool  `json:"exists"`
		FileDiff *struct {
			File      string `json:"file"`
			Patch     string `json:"patch"`
			Additions int    `json:"additions"`
			Deletions int    `json:"deletions"`
		} `json:"filediff"`
		ToolCalls []struct {
			Tool   string `json:"tool"`
			Status string `json:"status"`
		} `json:"toolCalls"`
	} `json:"metadata"`
	Time struct {
		Start int64 `json:"start"`
		End   int64 `json:"end"`
	} `json:"time"`
}) (EditEntry, bool) {
	switch strings.ToLower(rawName) {
	case "edit", "apply_patch":
		fp := openCodeFilePath(input, st)
		patch := ""
		added, removed := 0, 0
		if st.Metadata != nil {
			if st.Metadata.FileDiff != nil {
				patch = st.Metadata.FileDiff.Patch
				added = st.Metadata.FileDiff.Additions
				removed = st.Metadata.FileDiff.Deletions
				if fp == "" {
					fp = st.Metadata.FileDiff.File
				}
			}
			if patch == "" {
				patch = st.Metadata.Diff
			}
		}
		if fp == "" || patch == "" {
			return EditEntry{}, false
		}
		if added == 0 && removed == 0 {
			added, removed = countUnifiedDiff(patch)
		}
		return EditEntry{ID: id, TS: ts, Path: fp, Tool: normName, Added: added, Removed: removed, diff: patch}, true
	case "write":
		var in struct {
			FilePath  string `json:"filePath"`
			FilePath2 string `json:"file_path"`
			Path      string `json:"path"`
			Content   string `json:"content"`
		}
		if json.Unmarshal(input, &in) != nil {
			return EditEntry{}, false
		}
		fp := firstNonEmpty(in.FilePath, in.FilePath2, in.Path)
		if fp == "" && st.Metadata != nil {
			fp = st.Metadata.FilePath
		}
		if fp == "" {
			return EditEntry{}, false
		}
		created := true
		if st.Metadata != nil && st.Metadata.Exists != nil {
			created = !*st.Metadata.Exists
		}
		diff, added := createdFileDiff(in.Content)
		return EditEntry{ID: id, TS: ts, Path: fp, Tool: normName, Added: added, Created: created, diff: diff}, true
	}
	return EditEntry{}, false
}

func countUnifiedDiff(diff string) (added, removed int) {
	for _, x := range strings.Split(diff, "\n") {
		if strings.HasPrefix(x, "+") && !strings.HasPrefix(x, "+++") {
			added++
		} else if strings.HasPrefix(x, "-") && !strings.HasPrefix(x, "---") {
			removed++
		}
	}
	return added, removed
}

func createdFileDiff(content string) (string, int) {
	if content == "" {
		return "", 0
	}
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	var b strings.Builder
	fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", len(lines))
	for _, x := range lines {
		b.WriteString("+" + x + "\n")
	}
	return b.String(), len(lines)
}

func firstNonZero(vals ...int64) int64 {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}

func (e *Engine) claimedOpenCodeSessions(except string) map[string]bool {
	out := map[string]bool{}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for id, rs := range e.sessions {
		if id == except {
			continue
		}
		rs.mu.Lock()
		if rs.s.Mode == "opencode" && rs.s.PID != nil && rs.s.ResumeSessionID != "" {
			out[rs.s.ResumeSessionID] = true
		}
		rs.mu.Unlock()
	}
	return out
}

// trackOpenCode matches a Loom session to its row in OpenCode's database:
// the resumed session id, else an unclaimed top-level session in the same
// working directory updated after launch.
func (e *Engine) trackOpenCode(rs *runtimeSession) {
	dbPath := openCodeDBPath()
	if _, err := os.Stat(dbPath); err != nil {
		return
	}
	rs.mu.Lock()
	s := *rs.s
	start := rs.startAt
	lp, lpAt := rs.lastPrompt, rs.lastPromptAt
	screen := rs.screenHead
	rs.mu.Unlock()

	if screen == "+ New session" {
		if s.TranscriptPath != "" {
			e.setOpenCodeConversation(rs, "", openCodeMeta{})
		}
		return
	}
	if strings.HasPrefix(lp, "/") {
		lp = ""
	}
	wd := strings.TrimRight(s.WorkingDir, "/")
	paneCwd := strings.TrimRight(s.PaneCwd, "/")
	var sessions []openCodeMeta
	claimed := e.claimedOpenCodeSessions(s.ID)
	if screen != "" && screen != "New session" {
		// Native tabs can be switched without sending another prompt. The
		// selected tab takes precedence over recently written conversations.
		if s.ResumeSessionID != "" {
			if _, meta, _, err := readOpenCode(dbPath, s.ResumeSessionID); err == nil && openCodeTitleMatches(meta.Title, screen) {
				e.setOpenCodeConversation(rs, dbPath, meta)
				return
			}
		}
		sessions, _ = listOpenCodeSessions(dbPath)
		if sid := openCodeOnScreen(sessions, claimed, wd, paneCwd, screen); sid != "" {
			if _, meta, _, err := readOpenCode(dbPath, sid); err == nil {
				e.setOpenCodeConversation(rs, dbPath, meta)
				return
			}
		}
	}
	if s.ResumeSessionID != "" {
		stale := false
		if lp != "" && time.Since(lpAt) > 8*time.Second {
			if b, _, _, err := readOpenCode(dbPath, s.ResumeSessionID); err == nil && !holdsPrompt(b, lp) {
				stale = true
			}
		}
		if !stale {
			if _, meta, _, err := readOpenCode(dbPath, s.ResumeSessionID); err == nil && meta.ID != "" {
				e.setOpenCodeConversation(rs, dbPath, meta)
				return
			}
		}
	}
	if start.IsZero() {
		start = time.UnixMilli(s.CreatedAt)
	}
	if sessions == nil {
		sessions, _ = listOpenCodeSessions(dbPath)
	}
	sinceMs := start.Add(-5 * time.Second).UnixMilli()
	var cands []string
	for _, oc := range sessions {
		if oc.ParentID != "" || claimed[oc.ID] {
			continue
		}
		if oc.TimeUpdated < sinceMs {
			continue
		}
		if oc.Directory != wd && (paneCwd == "" || oc.Directory != paneCwd) {
			continue
		}
		cands = append(cands, oc.ID)
	}
	read := func(sid string) []Block { b, _, _, _ := readOpenCode(dbPath, sid); return b }
	var best string
	if screen == "" {
		best = pickConversation(cands, read, lp, s.Adopted == "", start)
	} else if lp != "" {
		for _, sid := range cands {
			if holdsPrompt(read(sid), lp) {
				best = sid
				break
			}
		}
	}
	if best != "" {
		if _, meta, _, err := readOpenCode(dbPath, best); err == nil {
			e.setOpenCodeConversation(rs, dbPath, meta)
		}
	}
}

// openCodeActiveTab reads the bold title in the native tab strip. Inactive
// titles are dim. The active status dot is also bold on some themes.
func openCodeActiveTab(styled string) string {
	line := strings.SplitN(styled, "\n", 2)[0]
	if !strings.HasSuffix(strings.TrimSpace(anyEscRe.ReplaceAllString(line, "")), "+") &&
		!strings.Contains(line, "New session") {
		return ""
	}
	var title strings.Builder
	for _, c := range styledLine(line) {
		if c.bold {
			title.WriteRune(c.r)
		} else if title.Len() > 0 {
			title.WriteByte(' ')
		}
	}
	selected := strings.Join(strings.Fields(title.String()), " ")
	if selected == "+ New session" {
		return selected
	}
	return strings.TrimLeftFunc(selected, func(r rune) bool {
		return r == ' ' || r == '+' || r == '•' || (r >= '⠀' && r <= '⣿')
	})
}

func openCodeTitleMatches(title, tab string) bool {
	title, tab = strings.Join(strings.Fields(title), " "), strings.TrimSpace(tab)
	if tab == "" {
		return false
	}
	return title == tab || (len([]rune(tab)) >= 16 && strings.HasPrefix(title, strings.TrimSuffix(tab, "…")))
}

func openCodeOnScreen(sessions []openCodeMeta, claimed map[string]bool, wd, paneCwd, tab string) string {
	best := ""
	for _, oc := range sessions {
		if oc.ParentID != "" || claimed[oc.ID] || (oc.Directory != wd && (paneCwd == "" || oc.Directory != paneCwd)) {
			continue
		}
		if openCodeTitleMatches(oc.Title, tab) {
			if best != "" {
				return "" // A title alone cannot distinguish these tabs.
			}
			best = oc.ID
		}
	}
	return best
}

func (e *Engine) setOpenCodeConversation(rs *runtimeSession, path string, meta openCodeMeta) {
	rs.mu.Lock()
	changed := rs.s.ResumeSessionID != meta.ID || rs.s.TranscriptPath != path
	if changed {
		rs.s.ResumeSessionID, rs.s.TranscriptPath = meta.ID, path
		rs.s.Launch.ResumeID = meta.ID
		rs.s.InputTokens, rs.s.OutputTokens, rs.s.TotalCost = 0, 0, 0
		rs.commands = nil
	}
	rs.mu.Unlock()
	e.applyOpenCodeMeta(rs, meta)
	if changed {
		e.publishUpdate(rs)
	}
}

func (e *Engine) applyOpenCodeMeta(rs *runtimeSession, meta openCodeMeta) {
	rs.mu.Lock()
	changed := false
	liveModel := rs.s.PID != nil && rs.s.Controls != nil && rs.s.Controls.Model != ""
	if !liveModel && meta.Model != "" && (rs.s.DisplayModel == nil || rs.s.DisplayModel.Model != meta.Model) {
		rs.s.DisplayModel = &DisplayModel{Model: meta.Model, Source: "transcript"}
		changed = true
	}
	if meta.Version != "" && rs.s.CLIVersion != meta.Version {
		rs.s.CLIVersion = meta.Version
		changed = true
	}
	if meta.InputTokens > 0 || meta.OutputTokens > 0 {
		if meta.InputTokens != rs.s.InputTokens || meta.OutputTokens != rs.s.OutputTokens {
			rs.s.InputTokens, rs.s.OutputTokens = meta.InputTokens, meta.OutputTokens
			changed = true
		}
	}
	if meta.Cost > 0 && meta.Cost != rs.s.TotalCost {
		rs.s.TotalCost = meta.Cost
		changed = true
	}
	rs.mu.Unlock()
	if changed {
		e.publishUpdate(rs)
	}
}

func (e *Engine) openCodeConversation(rs *runtimeSession) ([]Block, error) {
	rs.mu.Lock()
	path, sid := rs.s.TranscriptPath, rs.s.ResumeSessionID
	rs.mu.Unlock()
	if path == "" || sid == "" {
		e.trackOpenCode(rs)
		rs.mu.Lock()
		path, sid = rs.s.TranscriptPath, rs.s.ResumeSessionID
		rs.mu.Unlock()
	}
	if path == "" || sid == "" {
		return []Block{}, nil
	}
	blocks, meta, _, err := readOpenCode(path, sid)
	if err != nil {
		return []Block{}, nil
	}
	e.applyOpenCodeMeta(rs, meta)
	return blocks, nil
}
