package agentengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeLines(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func kinds(blocks []Block) string {
	var k []string
	for _, b := range blocks {
		k = append(k, b.Kind)
	}
	return strings.Join(k, ",")
}

func TestClaudeTranscript(t *testing.T) {
	p := writeLines(t,
		`{"type":"user","timestamp":"2026-12-02T10:00:00Z","message":{"content":"<system-reminder>hidden</system-reminder>"}}`,
		`{"type":"user","timestamp":"2026-12-02T10:00:01Z","message":{"content":"Fix the bug"}}`,
		`{"type":"assistant","timestamp":"2026-12-02T10:00:02Z","message":{"content":[{"type":"thinking","thinking":"","signature":"x"}]}}`,
		`{"type":"assistant","timestamp":"2026-12-02T10:00:03Z","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test ./..."}}]}}`,
		`{"type":"user","timestamp":"2026-12-02T10:00:04Z","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}`,
		`{"type":"assistant","isSidechain":true,"timestamp":"2026-12-02T10:00:05Z","message":{"content":[{"type":"text","text":"subagent text"}]}}`,
		`{"type":"attachment","attachment":{"type":"queued_command","prompt":"also update docs","commandMode":"prompt","origin":{"kind":"human"}},"timestamp":"2026-12-02T10:00:06Z"}`,
		`{"type":"assistant","timestamp":"2026-12-02T10:00:07Z","message":{"content":[{"type":"text","text":"Done."}]}}`,
		`{"type":"assistant","timestamp":"2026-12-02T10:00:08Z","message":{"content":[{"type":"text","text":"Done."}]}}`,
		`{"type":"user","timestamp":"2026-12-02T10:00:09Z","message":{"content":"Fix the bug"}}`,
		`{"broken json`,
	)
	blocks, err := readTranscript(p, newClaudeParser)
	if err != nil {
		t.Fatal(err)
	}
	if got := kinds(blocks); got != "prompt,tool,prompt,response,prompt" {
		t.Fatalf("kinds = %s", got)
	}
	if blocks[1].Tool == nil || blocks[1].Tool.Status != "done" || blocks[1].Tool.Output != "ok" || blocks[1].Tool.Summary != "go test ./..." {
		t.Fatalf("tool = %+v", blocks[1].Tool)
	}
	if !blocks[2].Queued || blocks[2].Turn != 1 {
		t.Fatalf("queued prompt joins the running turn: %+v", blocks[2])
	}
	if blocks[4].Turn != 2 {
		t.Fatalf("a prompt repeated after an answer is a new turn: %+v", blocks[4])
	}
	// Appending to the file is read incrementally from where it stopped.
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"type":"assistant","timestamp":"2026-12-02T10:01:00Z","message":{"content":[{"type":"text","text":"Second answer"}]}}` + "\n")
	f.Close()
	blocks, _ = readTranscript(p, newClaudeParser)
	if text, _ := lastAnswer(blocks); text != "Second answer" {
		t.Fatalf("last answer = %q", text)
	}
}

func TestCodexRolloutModernAndErrors(t *testing.T) {
	p := writeLines(t,
		`{"timestamp":"2026-12-02T10:00:00Z","type":"session_meta","payload":{"id":"th-1","cwd":"/w","cli_version":"0.172.0","timestamp":"2026-12-02T10:00:00Z"}}`,
		`{"timestamp":"2026-12-02T10:00:00Z","type":"turn_context","payload":{"model":"gpt-x","collaboration_mode":{"settings":{"reasoning_effort":"low"}}}}`,
		`{"timestamp":"2026-12-02T10:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>x</environment_context>"}]}}`,
		`{"timestamp":"2026-12-02T10:00:01Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"List files"}]}}}`,
		`{"timestamp":"2026-12-02T10:00:02Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"c1","command":["/bin/bash","-lc","ls -la"],"aggregated_output":"a\nb","exit_code":0}}}`,
		`{"timestamp":"2026-12-02T10:00:03Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"FileChange","id":"f1","changes":{"/w/a.go":{"type":"update","unified_diff":"@@ -1 +1 @@\n-a\n+b\n"}}}}}`,
		`{"timestamp":"2026-12-02T10:00:04Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"text","text":"Two files."}],"phase":"final_answer"}}}`,
		`{"timestamp":"2026-12-02T10:00:05Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"Again"}]}}}`,
		`{"timestamp":"2026-12-02T10:00:06Z","type":"event_msg","payload":{"type":"task_complete","error":{"message":"You've hit your usage limit."}}}`,
	)
	blocks, err := readTranscript(p, newCodexParser)
	if err != nil {
		t.Fatal(err)
	}
	if got := kinds(blocks); got != "prompt,tool,tool,response,prompt,response" {
		t.Fatalf("kinds = %s", got)
	}
	if blocks[1].Tool.Summary != "ls -la" || blocks[2].Tool.Files[0] != "/w/a.go" {
		t.Fatalf("tools = %+v %+v", blocks[1].Tool, blocks[2].Tool)
	}
	if last := blocks[5]; last.Phase != "error" || !strings.Contains(last.Text, "usage limit") || last.Turn != 2 {
		t.Fatalf("error block = %+v", last)
	}
	c := cachedParser(p, "blocks")
	if m := c.parser.(*codexParser).meta; m.ID != "th-1" || m.Model != "gpt-x" || m.Version != "0.172.0" {
		t.Fatalf("meta = %+v", m)
	}
}

func TestCodexRolloutLegacy(t *testing.T) {
	p := writeLines(t,
		`{"type":"event_msg","payload":{"type":"user_message","message":"hello"}}`,
		`{"type":"event_msg","payload":{"type":"agent_message","message":"hi"}}`,
	)
	blocks, _ := readTranscript(p, newCodexParser)
	if kinds(blocks) != "prompt,response" {
		t.Fatalf("kinds = %s", kinds(blocks))
	}
}

func TestEditsFromClaudeAndCodex(t *testing.T) {
	p := writeLines(t,
		`{"type":"assistant","timestamp":"2026-12-02T10:00:00Z","message":{"content":[{"type":"tool_use","id":"e1","name":"Edit","input":{}}]}}`,
		`{"type":"user","timestamp":"2026-12-02T10:00:01Z","message":{"content":[{"type":"tool_result","tool_use_id":"e1","content":"ok"}]},"toolUseResult":{"filePath":"/w/x.go","type":"update","structuredPatch":[{"oldStart":1,"oldLines":2,"newStart":1,"newLines":3,"lines":[" a","-b","+c","+d"]}]}}`,
		`{"type":"assistant","timestamp":"2026-12-02T10:00:02Z","message":{"content":[{"type":"tool_use","id":"e2","name":"Write","input":{}}]}}`,
		`{"type":"user","timestamp":"2026-12-02T10:00:03Z","message":{"content":[{"type":"tool_result","tool_use_id":"e2","content":"ok"}]},"toolUseResult":{"filePath":"/w/new.md","type":"create","content":"one\ntwo\n","structuredPatch":[]}}`,
		`{"timestamp":"2026-12-02T10:00:04Z","type":"event_msg","payload":{"type":"item_completed","completed_at_ms":5,"item":{"type":"FileChange","id":"f","changes":{"/w/y.go":{"type":"update","unified_diff":"@@ -1 +1 @@\n-a\n+b\n"}}}}}`,
	)
	if _, err := readTranscriptKind(p, "edits", newEditsParser); err != nil {
		t.Fatal(err)
	}
	e := cachedParser(p, "edits").parser.(*editsParser).entries
	if len(e) != 3 {
		t.Fatalf("entries = %d", len(e))
	}
	if e[0].Added != 2 || e[0].Removed != 1 || e[0].Created {
		t.Fatalf("edit = %+v", e[0])
	}
	if !e[1].Created || e[1].Added != 2 || !strings.Contains(e[1].diff, "+two") {
		t.Fatalf("create = %+v", e[1])
	}
	if e[2].Added != 1 || e[2].Removed != 1 || e[2].Path != "/w/y.go" {
		t.Fatalf("codex = %+v", e[2])
	}
}

func TestCompactBlocksKeepsRecentToolDetail(t *testing.T) {
	var blocks []Block
	for turn := 1; turn <= 50; turn++ {
		blocks = append(blocks, Block{Kind: "prompt", Turn: turn, Text: "p"},
			Block{Kind: "tool", Turn: turn, Text: strings.Repeat("x", 500), Tool: &ToolBlock{Name: "Bash", Output: strings.Repeat("o", 5000)}},
			Block{Kind: "response", Turn: turn, Text: "r"})
	}
	out := compactBlocks(blocks, 40)
	tools := 0
	for _, b := range out {
		if b.Tool != nil {
			tools++
			if len(b.Tool.Output) > 1600 || len(b.Text) > 250 {
				t.Fatal("tool detail not clipped")
			}
		}
	}
	if tools != 40 || len(out) != 50*2+40 {
		t.Fatalf("tools=%d len=%d", tools, len(out))
	}
	if blocks[1].Tool.Output == "" || len(blocks[1].Tool.Output) != 5000 {
		t.Fatal("compactBlocks must not modify the cached blocks")
	}
}

func TestToolSummary(t *testing.T) {
	cases := []struct{ tool, in, want string }{
		{"Bash", `{"command":"ls\n-la"}`, "ls -la"},
		{"Shell", `{"command":"go test ./..."}`, "go test ./..."},
		{"run_command", `{"CommandLine":"npm test"}`, "npm test"},
		{"Edit", `{"file_path":"/a/b.go"}`, "/a/b.go"},
		{"Read", `{"filePath":"/a/c.go"}`, "/a/c.go"},
		{"Read", `{"Path":"/x"}`, "/x"},
		{"WebSearch", `{"query":"go 1.26"}`, "go 1.26"},
	}
	for _, c := range cases {
		if got := toolSummary(c.tool, []byte(c.in)); got != c.want {
			t.Errorf("%s %s = %q, want %q", c.tool, c.in, got, c.want)
		}
	}
}

func TestPickConversation(t *testing.T) {
	start := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	convs := map[string][]Block{
		"a": {{Kind: "prompt", Text: "old work", Timestamp: "2026-12-02T09:00:00Z"}},
		"b": {{Kind: "prompt", Text: "Fix   the\nbug please", Timestamp: "2026-12-02T10:00:05Z"}},
		"c": {{Kind: "prompt", Text: "other pane", Timestamp: "2026-12-02T10:00:02Z"}},
	}
	read := func(p string) []Block { return convs[p] }
	if got := pickConversation([]string{"a", "b", "c"}, read, "Fix the bug please", false, start); got != "b" {
		t.Fatalf("by prompt = %q", got)
	}
	if got := pickConversation([]string{"a", "b", "c"}, read, "", false, start); got != "" {
		t.Fatalf("an adopted session with several candidates must stay unassigned, got %q", got)
	}
	if got := pickConversation([]string{"a", "b", "c"}, read, "", true, start); got != "c" {
		t.Fatalf("fresh session = %q", got)
	}
	if got := pickConversation([]string{"a"}, read, "", false, start); got != "a" {
		t.Fatalf("single candidate = %q", got)
	}
}

func TestThinkingBlocks(t *testing.T) {
	p := writeLines(t,
		`{"type":"user","timestamp":"2026-12-02T10:00:01Z","message":{"content":"Plan it"}}`,
		`{"type":"assistant","timestamp":"2026-12-02T10:00:02Z","message":{"content":[{"type":"thinking","thinking":"Check the tests first."},{"type":"text","text":"Done."}]}}`,
	)
	blocks, err := readTranscript(p, newClaudeParser)
	if err != nil {
		t.Fatal(err)
	}
	if got := kinds(blocks); got != "prompt,thinking,response" || blocks[1].Text != "Check the tests first." {
		t.Fatalf("claude kinds = %s %+v", got, blocks)
	}
	p = writeLines(t,
		`{"timestamp":"2026-12-02T10:00:01Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"Plan it"}]}}}`,
		`{"timestamp":"2026-12-02T10:00:02Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"Reasoning","summary_text":[]}}}`,
		`{"timestamp":"2026-12-02T10:00:03Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"Reasoning","summary_text":["Read the config."]}}}`,
	)
	blocks, err = readTranscript(p, newCodexParser)
	if err != nil {
		t.Fatal(err)
	}
	if got := kinds(blocks); got != "prompt,thinking" || blocks[1].Text != "Read the config." {
		t.Fatalf("codex kinds = %s %+v", got, blocks)
	}
}
