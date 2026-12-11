package loom

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComposeTurnTextPerRoute(t *testing.T) {
	testHome(t)
	dir, err := uploadsDir()
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("notes.md", []byte("# Notes\nhello"))
	write("pic.png", []byte{0x89, 'P', 'N', 'G', 0xff, 0x00})
	write("big.txt", []byte(strings.Repeat("é", maxMessageBytes)))

	cloud := RuntimeSession{RuntimeID: "openai-compatible"}
	got, err := composeTurnText(cloud, "Résume", []string{"notes.md", "pic.png"})
	if err != nil || !strings.Contains(got, "<loom-file name=\"notes.md\">\n# Notes\nhello\n</loom-file>") || !strings.Contains(got, `omitted="binary"`) {
		t.Fatalf("cloud inline: %v\n%s", err, got)
	}
	got, err = composeTurnText(cloud, "Lis", []string{"big.txt"})
	if err != nil || len(got) > maxMessageBytes || !strings.Contains(got, "truncated=") {
		t.Fatalf("cloud truncation: %v len=%d", err, len(got))
	}
	if _, err := composeTurnText(cloud, "x", []string{"missing.txt"}); err == nil {
		t.Fatal("missing upload accepted")
	}
	if got, _ := composeTurnText(cloud, "same", nil); got != "same" {
		t.Fatal("text without files changed")
	}
}

func TestDiscussionTitleIgnoresAttachedFiles(t *testing.T) {
	if got := discussionTitle("Résume ce fichier\n\n<loom-file name=\"a.md\">\nx\n</loom-file>"); strings.Contains(got, "loom-file") || !strings.HasPrefix(got, "Résume") {
		t.Fatal(got)
	}
}

func TestLocalUserMessageContentInlinesCSVAndEncodings(t *testing.T) {
	testHome(t)
	dir, err := uploadsDir()
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) attachInfo {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
		return attachInfo{Name: name, Path: "uploads/" + name, Size: int64(len(data))}
	}

	// UTF-8 with BOM (classic Bitwarden / Excel UTF-8 CSV export).
	utf8BOM := append([]byte{0xEF, 0xBB, 0xBF}, []byte("Title,Username,Password\nGitHub,lucas,secret\n")...)
	fUTF8 := write("keepass.csv", utf8BOM)

	// Windows-1252 / Latin-1 CSV with French accents & euro sign (0xE9=é, 0xE0=à, 0x80=€).
	win1252 := []byte{'s', 'i', 't', 'e', ',', 'n', 'o', 't', 'e', '\n', 'I', 'm', 'p', 0xF4, 't', 's', ',', 0xE9, 0xE0, 0x80, '\n'}
	fWin := write("latin.csv", win1252)

	// UTF-16 LE with BOM ("a,b\n").
	utf16LE := []byte{0xFF, 0xFE, 'a', 0, ',', 0, 'b', 0, '\n', 0}
	fU16 := write("excel.csv", utf16LE)

	// Binary file must still be omitted.
	fBin := write("archive.bin", []byte{0x50, 0x4B, 0x03, 0x04, 0x00, 0xFF})

	got, ok := userMessageContent([]attachInfo{fUTF8, fWin, fU16, fBin}, "Trie mes mots de passe").(string)
	if !ok {
		t.Fatalf("expected string content, got %T", got)
	}
	for _, want := range []string{
		"Trie mes mots de passe",
		`<loom-file name="keepass.csv">`,
		"Title,Username,Password\nGitHub,lucas,secret",
		`<loom-file name="latin.csv">`,
		"Impôts,éà€",
		`<loom-file name="excel.csv">`,
		"a,b",
		`<loom-file name="archive.bin" size="6" omitted="binary" />`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\xef\xbb\xbf") {
		t.Fatalf("UTF-8 BOM should be stripped:\n%s", got)
	}
}

func TestCloudToolsOnlyRunEnabledTools(t *testing.T) {
	ctx := t.Context()
	if _, err := (cloudTools{web: false, mcp: false}).Execute(ctx, "web_search", map[string]any{"query": "x"}); err == nil {
		t.Fatal("disabled web_search ran")
	}
	if _, err := (cloudTools{web: true}).Execute(ctx, "mcp__srv__tool", nil); err == nil {
		t.Fatal("MCP tool ran while MCP is off")
	}
	defs := (cloudTools{web: true}).Definitions().([]Tool)
	if len(defs) != 1 || defs[0].Function.Name != "web_search" {
		t.Fatalf("definitions: %+v", defs)
	}
}
