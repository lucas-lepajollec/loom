package agentengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenCodeDatabase(t *testing.T) {
	path := filepath.Join("testdata", "opencode.sqlite")

	// 1. OpenCode 2.4.2 session (session_v2 + session_message + session_part)
	blocks, meta, edits, err := decodeOpenCode(path, "ses_v2_main")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Model != "model-b" || meta.Version != "2.4.2" || meta.Directory != "/w/project" {
		t.Fatalf("meta = %+v", meta)
	}
	wantKinds := "prompt,thinking,tool,tool,tool,tool,response,prompt,tool,tool,response,prompt,tool"
	if got := kinds(blocks); got != wantKinds {
		t.Fatalf("v2 kinds = %s, want %s", got, wantKinds)
	}
	if blocks[1].Text != "Inspect the file first." {
		t.Fatalf("thinking = %+v", blocks[1])
	}
	if blocks[2].Tool.Name != "Shell" || blocks[2].Tool.Summary != "go test ./..." || blocks[2].Tool.Output != "ok" || blocks[2].Tool.Status != "done" {
		t.Fatalf("shell tool = %+v", blocks[2].Tool)
	}
	if blocks[3].Tool.Name != "Read" || blocks[3].Tool.Summary != "/w/project/main.go" || len(blocks[3].Tool.Files) != 1 {
		t.Fatalf("read tool = %+v", blocks[3].Tool)
	}
	if blocks[4].Tool.Name != "Edit" || blocks[4].Tool.Summary != "/w/project/main.go" {
		t.Fatalf("edit tool = %+v", blocks[4].Tool)
	}
	if blocks[5].Tool.Name != "execute" || blocks[5].Tool.Summary != "srv.status" || blocks[5].Tool.Output != "ready" {
		t.Fatalf("execute tool = %+v", blocks[5].Tool)
	}
	if blocks[6].Text != "Updated greeting in main.go." {
		t.Fatalf("response = %+v", blocks[6])
	}
	if blocks[9].Tool.Status != "error" || blocks[9].Tool.Exit == nil || *blocks[9].Tool.Exit != 1 || !strings.Contains(blocks[9].Tool.Output, "lint failed") {
		t.Fatalf("failed shell = %+v", blocks[9].Tool)
	}
	if blocks[10].Phase != "error" || !strings.Contains(blocks[10].Text, "rate limit reached") {
		t.Fatalf("error block = %+v", blocks[10])
	}
	if blocks[12].Tool.Status != "running" || blocks[12].Tool.Summary != "go build ./..." {
		t.Fatalf("running tool = %+v", blocks[12].Tool)
	}
	if len(edits) != 2 {
		t.Fatalf("edits = %d, want 2", len(edits))
	}
	if edits[0].Path != "/w/project/main.go" || edits[0].Added != 1 || edits[0].Removed != 1 || edits[0].Created {
		t.Fatalf("edit[0] = %+v", edits[0])
	}
	if edits[1].Path != "/w/project/notes.txt" || edits[1].Added != 2 || !edits[1].Created || !strings.Contains(edits[1].diff, "+two") {
		t.Fatalf("edit[1] = %+v", edits[1])
	}

	// 2. Migrated session with inline content, compaction and user abort
	migBlocks, migMeta, _, err := decodeOpenCode(path, "ses_v2_migrated")
	if err != nil {
		t.Fatal(err)
	}
	if migMeta.Model != "model-legacy" {
		t.Fatalf("migrated model = %q", migMeta.Model)
	}
	if got := kinds(migBlocks); got != "prompt,thinking,tool,response,compact,prompt,thinking,prompt" {
		t.Fatalf("migrated kinds = %s", got)
	}
	if last := migBlocks[len(migBlocks)-1]; last.Text != "[Request interrupted by user]" {
		t.Fatalf("abort block = %+v", last)
	}

	// 3. Legacy OpenCode 1.x fallback (session/message/part)
	v1Blocks, v1Meta, _, err := decodeOpenCode(path, "ses_v1_only")
	if err != nil {
		t.Fatal(err)
	}
	if v1Meta.Model != "model-v1" || kinds(v1Blocks) != "prompt,tool,response" {
		t.Fatalf("v1 = %+v kinds=%s", v1Meta, kinds(v1Blocks))
	}
	if v1Blocks[1].Tool.Summary != "echo hi" || v1Blocks[1].Tool.Output != "hi" || v1Blocks[2].Text != "Hi from v1." {
		t.Fatalf("v1 blocks = %+v", v1Blocks)
	}
}

func TestOpenCodeWALAndEngineTracking(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "opencode.db")
	baseBytes, err := os.ReadFile(filepath.Join("testdata", "opencode.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath, baseBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_DB_PATH", dbPath)

	e := newTestEngine(t)
	s, err := e.Create(CreateOptions{WorkingDir: tmp, Mode: "opencode"})
	if err != nil {
		t.Fatal(err)
	}
	// Point session workingDir & startAt to match fixture /w/project.
	rs := e.get(s.ID)
	rs.mu.Lock()
	rs.s.WorkingDir = "/w/project"
	rs.startAt = time.UnixMilli(1796300000000)
	rs.mu.Unlock()

	blocks, err := e.Conversation(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 13 {
		t.Fatalf("blocks = %d, want 13", len(blocks))
	}
	gotSess, _ := e.Session(s.ID)
	if gotSess.ResumeSessionID != "ses_v2_main" {
		t.Fatalf("matched session = %q, want ses_v2_main (must skip subagent ses_v2_child)", gotSess.ResumeSessionID)
	}
	if gotSess.DisplayModel == nil || gotSess.DisplayModel.Model != "model-b" || gotSess.DisplayModel.Source != "transcript" {
		t.Fatalf("displayModel = %+v", gotSess.DisplayModel)
	}
	active := e.ActiveTools(s.ID)
	if len(active) != 1 || active[0]["id"] != "call_running_1" || active[0]["command"] != "go build ./..." {
		t.Fatalf("activeTools = %+v", active)
	}
	edits, err := e.Edits(s.ID)
	if err != nil || len(edits) != 2 || edits[0].RelPath != "main.go" || edits[1].RelPath != "notes.txt" {
		t.Fatalf("edits = %+v err=%v", edits, err)
	}
	diff, trunc, err := e.EditDiff(s.ID, "call_edit_1")
	if err != nil || trunc || !strings.Contains(diff, "+hello") {
		t.Fatalf("diff = %q trunc=%v err=%v", diff, trunc, err)
	}

	// Simulate the DB growing in WAL mode during a turn: tool completes and final answer appears.
	walMain, err := os.ReadFile(filepath.Join("testdata", "opencode-wal.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	walLog, err := os.ReadFile(filepath.Join("testdata", "opencode-wal.sqlite-wal"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath, walMain, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath+"-wal", walLog, 0o600); err != nil {
		t.Fatal(err)
	}
	blocks, err = e.Conversation(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 14 {
		t.Fatalf("after WAL growth blocks = %d, want 14", len(blocks))
	}
	if text, _ := lastAnswer(blocks); text != "Build succeeded." {
		t.Fatalf("last answer after WAL = %q", text)
	}
	if active := e.ActiveTools(s.ID); len(active) != 0 {
		t.Fatalf("activeTools after WAL = %+v", active)
	}

	// Verify /clis advertises conversation support for opencode and pi.
	var hasOC, hasPi bool
	for _, cli := range e.CLIs() {
		if cli.ID == "opencode" {
			hasOC = cli.Conversation && cli.Transcript == "opencode-db"
		}
		if cli.ID == "pi" {
			hasPi = cli.Conversation && cli.Transcript == "pi-jsonl"
		}
	}
	if !hasOC || !hasPi {
		t.Fatalf("CLIs conversation flags: opencode=%v pi=%v", hasOC, hasPi)
	}
}

func TestPiTranscriptAndIncrementalGrowth(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "pi-session.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "2026-12-03T10-00-00-000Z_pi-sess-1.jsonl")
	if err := os.WriteFile(p, fixture, 0o600); err != nil {
		t.Fatal(err)
	}

	blocks, err := readTranscript(p, newPiParser)
	if err != nil {
		t.Fatal(err)
	}
	wantKinds := "command,prompt,thinking,tool,tool,tool,tool,response,compact,prompt,response,prompt,tool,prompt"
	if got := kinds(blocks); got != wantKinds {
		t.Fatalf("pi kinds = %s, want %s", got, wantKinds)
	}
	if blocks[0].Text != "! git status -s" || blocks[0].Tool.Output != "M main.go" {
		t.Fatalf("bashExecution = %+v", blocks[0])
	}
	if blocks[2].Text != "Read main.go first." {
		t.Fatalf("thinking = %+v", blocks[2])
	}
	if blocks[3].Tool.Name != "Read" || blocks[3].Tool.Summary != "main.go" || blocks[3].Tool.Status != "done" {
		t.Fatalf("read tool = %+v", blocks[3].Tool)
	}
	if blocks[4].Tool.Name != "Bash" || blocks[4].Tool.Summary != "go vet ./..." || blocks[4].Tool.Output != "ok" {
		t.Fatalf("bash tool = %+v", blocks[4].Tool)
	}
	if blocks[7].Text != "Updated main.go and created notes.txt." {
		t.Fatalf("response = %+v", blocks[7])
	}
	if blocks[10].Phase != "error" || !strings.Contains(blocks[10].Text, "upstream unavailable") {
		t.Fatalf("error = %+v", blocks[10])
	}
	if blocks[12].Tool.Status != "error" || blocks[13].Text != "[Request interrupted by user]" {
		t.Fatalf("aborted = %+v %+v", blocks[12].Tool, blocks[13])
	}
	c := cachedParser(p, "blocks")
	if c == nil || c.parser.(*piParser).model != "model-beta" {
		t.Fatalf("model = %+v", c)
	}

	// Edits from Pi JSONL
	if _, err := readTranscriptKind(p, "edits", newEditsParser); err != nil {
		t.Fatal(err)
	}
	edits := cachedParser(p, "edits").parser.(*editsParser).entries
	if len(edits) != 2 {
		t.Fatalf("pi edits = %d, want 2", len(edits))
	}
	if edits[0].Path != "main.go" || edits[0].Added != 1 || edits[0].Removed != 1 || edits[0].Created {
		t.Fatalf("pi edit[0] = %+v", edits[0])
	}
	if edits[1].Path != "notes.txt" || edits[1].Added != 2 || !edits[1].Created || !strings.Contains(edits[1].diff, "+second") {
		t.Fatalf("pi edit[1] = %+v", edits[1])
	}

	// Growing file during a turn: toolCall appears as running, then toolResult finishes it.
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"type":"message","id":"e18","parentId":"e17","timestamp":"2026-12-03T10:01:00.000Z","message":{"role":"user","content":[{"type":"text","text":"Check version"}]}}` + "\n")
	f.WriteString(`{"type":"message","id":"e19","parentId":"e18","timestamp":"2026-12-03T10:01:01.000Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"tc_live","name":"bash","arguments":{"command":"go version"}}],"model":"model-gamma","stopReason":"toolUse"}}` + "\n")
	f.Close()

	blocks, err = readTranscript(p, newPiParser)
	if err != nil {
		t.Fatal(err)
	}
	if last := blocks[len(blocks)-1]; last.Tool == nil || last.Tool.ID != "tc_live" || last.Tool.Status != "running" {
		t.Fatalf("live running tool = %+v", last)
	}
	f, _ = os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"type":"message","id":"e20","parentId":"e19","timestamp":"2026-12-03T10:01:02.000Z","message":{"role":"toolResult","toolCallId":"tc_live","toolName":"bash","content":[{"type":"text","text":"go1.26"}],"isError":false}}` + "\n")
	f.WriteString(`{"type":"message","id":"e21","parentId":"e20","timestamp":"2026-12-03T10:01:03.000Z","message":{"role":"assistant","content":[{"type":"text","text":"Go 1.26."}],"model":"model-gamma","stopReason":"stop"}}` + "\n")
	f.Close()

	blocks, _ = readTranscript(p, newPiParser)
	if text, _ := lastAnswer(blocks); text != "Go 1.26." {
		t.Fatalf("last answer after append = %q", text)
	}
	if blocks[len(blocks)-2].Tool.Status != "done" || blocks[len(blocks)-2].Tool.Output != "go1.26" {
		t.Fatalf("finished tool = %+v", blocks[len(blocks)-2].Tool)
	}
	if c.parser.(*piParser).model != "model-gamma" {
		t.Fatalf("updated model = %q", c.parser.(*piParser).model)
	}
}

func TestPiEngineTracking(t *testing.T) {
	sessRoot := t.TempDir()
	workDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", sessRoot)

	slugDir := filepath.Join(sessRoot, piSlug(workDir))
	if err := os.MkdirAll(slugDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "pi-session.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	content := strings.ReplaceAll(string(fixture), `"/w/project"`, `"`+filepath.ToSlash(workDir)+`"`)
	// Append an active running tool call so ActiveTools is exercised too.
	content += `{"type":"message","id":"e18","parentId":"e17","timestamp":"2026-12-03T10:01:00.000Z","message":{"role":"user","content":[{"type":"text","text":"Run check"}]}}` + "\n"
	content += `{"type":"message","id":"e19","parentId":"e18","timestamp":"2026-12-03T10:01:01.000Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"tc_run","name":"bash","arguments":{"command":"go test ./..."}}],"model":"model-beta","stopReason":"toolUse"}}` + "\n"
	sessFile := filepath.Join(slugDir, "2026-12-03T10-00-00-000Z_pi-sess-1.jsonl")
	if err := os.WriteFile(sessFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	e := newTestEngine(t)
	s, err := e.Create(CreateOptions{WorkingDir: workDir, Mode: "pi"})
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := e.Conversation(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 16 {
		t.Fatalf("blocks = %d, want 16", len(blocks))
	}
	gotSess, _ := e.Session(s.ID)
	if gotSess.ResumeSessionID != "pi-sess-1" || gotSess.TranscriptPath != sessFile {
		t.Fatalf("tracked = %q %q", gotSess.ResumeSessionID, gotSess.TranscriptPath)
	}
	if gotSess.DisplayModel == nil || gotSess.DisplayModel.Model != "model-beta" || gotSess.DisplayModel.Source != "transcript" {
		t.Fatalf("displayModel = %+v", gotSess.DisplayModel)
	}
	active := e.ActiveTools(s.ID)
	if len(active) != 1 || active[0]["id"] != "tc_run" || active[0]["command"] != "go test ./..." {
		t.Fatalf("activeTools = %+v", active)
	}
	edits, err := e.Edits(s.ID)
	if err != nil || len(edits) != 2 || edits[0].RelPath != "main.go" || edits[1].RelPath != "notes.txt" {
		t.Fatalf("edits = %+v err=%v", edits, err)
	}
	diff, trunc, err := e.EditDiff(s.ID, "tc_edit")
	if err != nil || trunc || !strings.Contains(diff, "+hello") {
		t.Fatalf("diff = %q trunc=%v err=%v", diff, trunc, err)
	}
}

func TestOpenCodeOnScreen(t *testing.T) {
	sessions := []openCodeMeta{
		{ID: "a", Directory: "/w", Title: "Streaming sources for the reader", TimeUpdated: 10},
		{ID: "b", Directory: "/w", Title: "Catalog extensions in two languages", TimeUpdated: 20},
		{ID: "c", Directory: "/w", Title: "Catalog extensions in two languages", ParentID: "b", TimeUpdated: 30},
		{ID: "d", Directory: "/other", Title: "Catalog extensions in two languages", TimeUpdated: 40},
	}
	frame := "   \x1b[1mStreaming sources for th\x1b[0m    Catalog extensions in two  +\n  body"
	tab := openCodeActiveTab(frame)
	if got := openCodeOnScreen(sessions, nil, "/w", "", tab); got != "a" {
		t.Fatalf("got %q, want the active tab a", got)
	}
	if got := openCodeOnScreen(sessions, map[string]bool{"a": true}, "/w", "", tab); got != "" {
		t.Fatalf("claimed: got %q, want no match", got)
	}
	if got := openCodeOnScreen(sessions, nil, "/w", "", "  Ask anything"); got != "" {
		t.Fatalf("no title: got %q", got)
	}
}

func TestOpenCodeReopenedHistoryKeepsEveryTurn(t *testing.T) {
	path, err := filepath.Abs(filepath.Join("testdata", "opencode-history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_DB_PATH", path)
	e := newTestEngine(t)
	rs := newRuntimeSession(e, &Session{
		ID: "fixture", WorkingDir: "/fixture/project", Mode: "opencode",
		ResumeSessionID: "ses_recent", TranscriptPath: path, Status: "idle",
	})
	e.mu.Lock()
	e.sessions["fixture"] = rs
	e.mu.Unlock()
	recent, err := e.Conversation("fixture")
	if err != nil || len(recent) != 2 {
		t.Fatalf("recent conversation: got %d blocks, error %v", len(recent), err)
	}

	rs.mu.Lock()
	rs.screenHead = openCodeActiveTab(" Recent conversation    \x1b[1mOlder conversation\x1b[0m   +\n")
	rs.mu.Unlock()
	e.trackOpenCode(rs)
	blocks, err := e.Conversation("fixture")
	if err != nil || kinds(compactBlocks(blocks, 40)) != "prompt,response,prompt,response,prompt,response" {
		t.Fatalf("reopened conversation: got %s, error %v", kinds(blocks), err)
	}
	if blocks[0].Text != "Prompt 1" || blocks[5].Text != "Answer 3" {
		t.Fatalf("unexpected first and last blocks: %v, %v", blocks[0], blocks[5])
	}
	if got := rs.snapshot(); got.ResumeSessionID != "ses_archive" || got.TotalCost != 0.25 {
		t.Fatalf("reopened session metadata: %+v", got)
	}
	tasks, err := e.BackgroundTasks("fixture")
	if err != nil || len(tasks) != 2 || tasks[0].Kind != "shell" || tasks[1].Kind != "agent" {
		t.Fatalf("running jobs: %v, error %v", tasks, err)
	}
}

func TestNativeHistoryRowsCarryExactIDs(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("CODEX_HOME", dir)
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", dir)
	path, err := filepath.Abs(filepath.Join("testdata", "opencode-history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_DB_PATH", path)
	data := `{"type":"session","id":"pi-older","cwd":"/fixture/project","version":3}
{"type":"message","message":{"role":"user","content":[{"type":"text","text":"Earlier Pi prompt"}]}}
`
	if err := os.WriteFile(filepath.Join(dir, "pi-older.jsonl"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	e := newTestEngine(t)
	want := map[string]string{"ses_archive": "opencode", "ses_recent": "opencode", "pi-older": "pi"}
	for _, row := range e.scanHistory() {
		if row.Mode != want[row.ResumeID] || row.ResumeID != row.SessionID {
			t.Fatalf("unexpected history row: %+v", row)
		}
		delete(want, row.ResumeID)
	}
	if len(want) != 0 {
		t.Fatalf("missing history entries: %v", want)
	}
}

func TestOpenCodeControlsOnHomeScreen(t *testing.T) {
	frame := "\n  logo\n\n            ┃  Ask anything\n            ┃\n            ┃  Build · Some Model 1017 Provider · high      \n            ╹▀▀▀▀▀▀▀▀\n            ~/w      shift+tab agents\n" + strings.Repeat("\n", 11) + "  status line    2.4.2\n"
	c := readOpenCodeControls(frame)
	if c.Mode != "build" || c.Effort != "high" || c.Model == "" {
		t.Fatalf("got %+v", c)
	}
}
