package loom

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// knownTextExts lists extensions that may arrive encoded in Windows-1252 /
// Latin-1 (e.g. KeePass or Excel CSV exports on French/European systems) and
// should be decoded to UTF-8 rather than dropped as binary.
var knownTextExts = map[string]bool{
	".csv": true, ".tsv": true, ".txt": true, ".md": true, ".markdown": true,
	".json": true, ".jsonl": true, ".xml": true, ".yaml": true, ".yml": true,
	".toml": true, ".ini": true, ".cfg": true, ".conf": true, ".log": true,
	".html": true, ".htm": true, ".css": true, ".js": true, ".ts": true,
	".py": true, ".go": true, ".sql": true, ".sh": true, ".env": true,
}

// win1252Extra maps Windows-1252 bytes 0x80..0x9F to their Unicode runes.
var win1252Extra = [32]rune{
	0x20AC, 0x0081, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x008D, 0x017D, 0x008F,
	0x0090, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x009D, 0x017E, 0x0178,
}

func isKnownTextExt(name string) bool {
	return knownTextExts[strings.ToLower(filepath.Ext(name))]
}

// decodeAttachedText turns a non-image file prefix into valid UTF-8 text.
// Supports UTF-8 (with or without BOM), UTF-16 LE/BE with BOM, and
// Windows-1252/Latin-1 fallback for known text/CSV extensions.
func decodeAttachedText(data []byte, name string, truncatedRead bool) (string, bool) {
	if imageMime(name) != "" {
		return "", false
	}
	// UTF-16 LE / BE BOM (common in Excel/Windows exports).
	if len(data) >= 2 && ((data[0] == 0xFF && data[1] == 0xFE) || (data[0] == 0xFE && data[1] == 0xFF)) {
		le := data[0] == 0xFF
		raw := data[2:]
		if len(raw)%2 == 1 {
			raw = raw[:len(raw)-1]
		}
		u16 := make([]uint16, len(raw)/2)
		for i := range u16 {
			if le {
				u16[i] = binary.LittleEndian.Uint16(raw[2*i:])
			} else {
				u16[i] = binary.BigEndian.Uint16(raw[2*i:])
			}
		}
		return string(utf16.Decode(u16)), true
	}
	// Strip UTF-8 BOM if present.
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	// If we stopped reading mid-file, trim up to 3 trailing bytes of a split rune.
	if truncatedRead {
		for cut := 0; cut < 3 && len(data) > 0 && !utf8.Valid(data); cut++ {
			data = data[:len(data)-1]
		}
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return "", false
	}
	if utf8.Valid(data) {
		return string(data), true
	}
	if !isKnownTextExt(name) {
		return "", false
	}
	var b strings.Builder
	b.Grow(len(data) * 2)
	for _, c := range data {
		switch {
		case c < 0x80:
			b.WriteByte(c)
		case c < 0xA0:
			b.WriteRune(win1252Extra[c-0x80])
		default:
			b.WriteRune(rune(c))
		}
	}
	return b.String(), true
}

func readFileBounded(path string, maxBytes int) ([]byte, int64, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, 0, false, err
	}
	limit := int64(maxBytes)
	if limit < 0 {
		limit = 0
	}
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return nil, st.Size(), false, err
	}
	return data, st.Size(), st.Size() > int64(len(data)), nil
}

// formatInlineAttachments reads each file from dir and formats text files inside
// <loom-file> blocks up to budget bytes total, marking binary files as omitted.
func formatInlineAttachments(dir string, files []attachInfo, budget int) (string, error) {
	var b strings.Builder
	for _, f := range files {
		readCap := budget + 4096
		if readCap < 8192 {
			readCap = 8192
		}
		raw, totalSize, truncatedRead, err := readFileBounded(filepath.Join(dir, f.Name), readCap)
		if err != nil {
			return "", err
		}
		text, ok := decodeAttachedText(raw, f.Name, truncatedRead)
		if !ok {
			fmt.Fprintf(&b, "\n\n<loom-file name=%q size=\"%d\" omitted=\"binary\" />", f.Name, totalSize)
			continue
		}
		note := ""
		room := budget - len(f.Name) - 64
		if room < 0 {
			room = 0
		}
		if len(text) > room {
			cut := room
			for cut > 0 && !utf8.RuneStart(text[cut]) {
				cut--
			}
			note = fmt.Sprintf(" truncated=\"%d of %d bytes\"", cut, totalSize)
			text = text[:cut]
		} else if truncatedRead {
			note = fmt.Sprintf(" truncated=\"%d of %d bytes\"", len(text), totalSize)
		}
		fmt.Fprintf(&b, "\n\n<loom-file name=%q%s>\n%s\n</loom-file>", f.Name, note, text)
		budget -= len(text) + len(f.Name) + 64
	}
	return b.String(), nil
}

// Files attached to a cloud or agent discussion. A cloud model has no file
// tools, so text files travel inside the message; an agent reads them itself
// from Loom's upload folder. Preview and send build the same text, so the
// prepared context revision stays identical.
func composeTurnText(s RuntimeSession, text string, names []string) (string, error) {
	if len(names) == 0 {
		return text, nil
	}
	files := attachFiles(names)
	if len(files) == 0 {
		return "", errors.New("attached files are no longer available; attach them again")
	}
	dir, err := uploadsDir()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(text) == "" {
		text = "Read the attached file."
		if len(files) > 1 {
			text = "Read the attached files."
		}
	}
	budget := maxMessageBytes - len(text) - 512
	inlined, err := formatInlineAttachments(dir, files, budget)
	if err != nil {
		return "", err
	}
	return text + inlined, nil
}
