package agentengine

import (
	"encoding/json"
	"os"
	"testing"
)

// LOOM_REAL_TRANSCRIPT=<file> LOOM_REAL_KIND=claude|codex runs the parsers on
// a real transcript and reports counts only (no content).
func TestRealTranscript(t *testing.T) {
	path := os.Getenv("LOOM_REAL_TRANSCRIPT")
	if path == "" {
		t.Skip("set LOOM_REAL_TRANSCRIPT")
	}
	mk := newClaudeParser
	if os.Getenv("LOOM_REAL_KIND") == "codex" {
		mk = newCodexParser
	}
	blocks, err := readTranscript(path, mk)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	running := 0
	for _, b := range blocks {
		counts[b.Kind]++
		if b.Tool != nil && b.Tool.Status == "running" {
			running++
		}
	}
	edits, _ := readTranscriptKind(path, "edits", newEditsParser)
	_ = edits
	c := cachedParser(path, "edits")
	t.Logf("blocks=%d %v running-tools=%d edits=%d", len(blocks), counts, running, len(c.parser.(*editsParser).entries))
}

func TestRealTranscriptSize(t *testing.T) {
	path := os.Getenv("LOOM_REAL_TRANSCRIPT")
	if path == "" {
		t.Skip("set LOOM_REAL_TRANSCRIPT")
	}
	blocks, _ := readTranscript(path, newClaudeParser)
	full, _ := json.Marshal(blocks)
	lite, _ := json.Marshal(compactBlocks(blocks, 40))
	t.Logf("full=%dKB compact=%dKB", len(full)/1024, len(lite)/1024)
}

func TestRealAntigravity(t *testing.T) {
	dir := os.Getenv("LOOM_REAL_AGY_DIR")
	if dir == "" {
		t.Skip("set LOOM_REAL_AGY_DIR")
	}
	ents, _ := os.ReadDir(dir)
	for _, en := range ents {
		if len(en.Name()) < 4 || en.Name()[len(en.Name())-3:] != ".db" {
			continue
		}
		p := dir + "/" + en.Name()
		blocks, unknown, err := readAntigravity(p)
		counts := map[string]int{}
		running := 0
		for _, b := range blocks {
			counts[b.Kind]++
			if b.Tool != nil && b.Tool.Status == "running" {
				running++
			}
		}
		t.Logf("%s ws=%q err=%v blocks=%d %v running=%d unknown=%v", en.Name()[:8], agyWorkspace(p), err, len(blocks), counts, running, unknown)
	}
}
