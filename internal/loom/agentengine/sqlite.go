package agentengine

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"strings"
)

// A minimal read-only SQLite reader: enough to list the rows of one table
// of a database another process is writing in WAL mode, without a SQLite
// library. It reads the main file, applies the committed frames of the
// -wal file over it, then walks the table's b-tree.

type sqliteDB struct {
	pageSize int
	usable   int
	pages    func(n uint32) ([]byte, error)
}

var errSQLite = errors.New("sqlite: unreadable database")

func openSQLite(path string) (*sqliteDB, func(), error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	hdr := make([]byte, 100)
	if _, err := io.ReadFull(f, hdr); err != nil || string(hdr[:15]) != "SQLite format 3" {
		f.Close()
		return nil, nil, errSQLite
	}
	ps := int(binary.BigEndian.Uint16(hdr[16:18]))
	if ps == 1 {
		ps = 65536
	}
	if ps < 512 || ps&(ps-1) != 0 {
		f.Close()
		return nil, nil, errSQLite
	}
	db := &sqliteDB{pageSize: ps, usable: ps - int(hdr[20])}
	wal := readWAL(path+"-wal", ps)
	db.pages = func(n uint32) ([]byte, error) {
		if n == 0 {
			return nil, errSQLite
		}
		if p, ok := wal[n]; ok {
			return p, nil
		}
		buf := make([]byte, ps)
		if _, err := f.ReadAt(buf, int64(n-1)*int64(ps)); err != nil {
			return nil, err
		}
		return buf, nil
	}
	return db, func() { f.Close() }, nil
}

// readWAL returns the newest committed image of each page in the WAL.
func readWAL(path string, pageSize int) map[uint32][]byte {
	b, err := os.ReadFile(path)
	if err != nil || len(b) < 32 {
		return nil
	}
	magic := binary.BigEndian.Uint32(b[0:4])
	if magic != 0x377f0682 && magic != 0x377f0683 {
		return nil
	}
	if int(binary.BigEndian.Uint32(b[8:12])) != pageSize {
		return nil
	}
	salt1, salt2 := binary.BigEndian.Uint32(b[16:20]), binary.BigEndian.Uint32(b[20:24])
	out := map[uint32][]byte{}
	pending := map[uint32][]byte{}
	frame := 24 + pageSize
	for off := 32; off+frame <= len(b); off += frame {
		fh := b[off : off+24]
		if binary.BigEndian.Uint32(fh[8:12]) != salt1 || binary.BigEndian.Uint32(fh[12:16]) != salt2 {
			break
		}
		pg := binary.BigEndian.Uint32(fh[0:4])
		pending[pg] = b[off+24 : off+frame]
		if binary.BigEndian.Uint32(fh[4:8]) != 0 { // commit frame
			for k, v := range pending {
				out[k] = v
			}
			pending = map[uint32][]byte{}
		}
	}
	return out
}

func sqliteVarint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < 9 && i < len(b); i++ {
		if i == 8 {
			return v<<8 | uint64(b[i]), 9
		}
		v = v<<7 | uint64(b[i]&0x7f)
		if b[i] < 0x80 {
			return v, i + 1
		}
	}
	return v, 0
}

// sqliteRow is one table row: its rowid and decoded column values
// (int64, float64, []byte, string or nil).
type sqliteRow struct {
	RowID int64
	Cols  []any
}

// tableRoot finds a table's root page in sqlite_master.
func (db *sqliteDB) tableRoot(name string) (uint32, error) {
	root, _, err := db.tableInfo(name)
	return root, err
}

// tableInfo finds a table's root page and maps lowercase column names to their
// 0-based positions by reading its CREATE TABLE statement in sqlite_master.
func (db *sqliteDB) tableInfo(name string) (uint32, map[string]int, error) {
	var root uint32
	var ddl string
	err := db.walk(1, func(r sqliteRow) bool {
		if len(r.Cols) >= 5 {
			typ, _ := r.Cols[0].(string)
			tbl, _ := r.Cols[2].(string)
			if typ == "table" && strings.EqualFold(tbl, name) {
				if n, ok := r.Cols[3].(int64); ok {
					root = uint32(n)
					ddl, _ = r.Cols[4].(string)
					return false
				}
			}
		}
		return true
	})
	if err != nil {
		return 0, nil, err
	}
	if root == 0 {
		return 0, nil, errors.New("sqlite: no table " + name)
	}
	return root, parseCreateTableCols(ddl), nil
}

// parseCreateTableCols extracts column names in declaration order from a
// CREATE TABLE statement.
func parseCreateTableCols(ddl string) map[string]int {
	cols := map[string]int{}
	start := strings.IndexByte(ddl, '(')
	end := strings.LastIndexByte(ddl, ')')
	if start < 0 || end <= start {
		return cols
	}
	body := ddl[start+1 : end]
	var parts []string
	depth := 0
	var quote byte
	segStart := 0
	for i := 0; i < len(body); i++ {
		c := body[i]
		if quote != 0 {
			if (quote == '[' && c == ']') || (quote != '[' && c == quote) {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`', '[':
			quote = c
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, body[segStart:i])
				segStart = i + 1
			}
		}
	}
	parts = append(parts, body[segStart:])
	idx := 0
	for _, raw := range parts {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		name := firstSQLIdent(s)
		if name == "" {
			continue
		}
		switch strings.ToUpper(name) {
		case "CONSTRAINT", "PRIMARY", "FOREIGN", "UNIQUE", "CHECK":
			continue
		}
		cols[strings.ToLower(name)] = idx
		idx++
	}
	return cols
}

func firstSQLIdent(s string) string {
	if s == "" {
		return ""
	}
	switch s[0] {
	case '`', '"':
		q := s[0]
		if end := strings.IndexByte(s[1:], q); end >= 0 {
			return s[1 : 1+end]
		}
	case '[':
		if end := strings.IndexByte(s[1:], ']'); end >= 0 {
			return s[1 : 1+end]
		}
	}
	i := 0
	for i < len(s) && s[i] != ' ' && s[i] != '\t' && s[i] != '\n' && s[i] != '\r' && s[i] != '(' && s[i] != ',' {
		i++
	}
	return s[:i]
}

func colStr(r sqliteRow, cols map[string]int, name string) string {
	i, ok := cols[name]
	if !ok || i >= len(r.Cols) {
		return ""
	}
	s, _ := r.Cols[i].(string)
	return s
}

func colInt(r sqliteRow, cols map[string]int, name string) int64 {
	i, ok := cols[name]
	if !ok || i >= len(r.Cols) {
		return 0
	}
	n, _ := r.Cols[i].(int64)
	return n
}

func colFloat(r sqliteRow, cols map[string]int, name string) float64 {
	i, ok := cols[name]
	if !ok || i >= len(r.Cols) {
		return 0
	}
	switch v := r.Cols[i].(type) {
	case float64:
		return v
	case int64:
		return float64(v)
	}
	return 0
}

// walk visits the rows of the table b-tree rooted at page in rowid order.
func (db *sqliteDB) walk(page uint32, fn func(sqliteRow) bool) error {
	return db.walkMatch(page, -1, "", fn)
}

// walkColEq visits rows whose string column at colIdx equals want, skipping
// overflow pages for non-matching rows when colIdx fits in the local payload.
func (db *sqliteDB) walkColEq(page uint32, colIdx int, want string, fn func(sqliteRow) bool) error {
	return db.walkMatch(page, colIdx, want, fn)
}

func (db *sqliteDB) walkMatch(page uint32, matchCol int, matchVal string, fn func(sqliteRow) bool) error {
	var visit func(page uint32, depth int) (bool, error)
	visit = func(page uint32, depth int) (bool, error) {
		if depth > 40 {
			return false, errSQLite
		}
		p, err := db.pages(page)
		if err != nil {
			return false, err
		}
		h := 0
		if page == 1 {
			h = 100
		}
		if h+8 > len(p) {
			return false, errSQLite
		}
		kind := p[h]
		n := int(binary.BigEndian.Uint16(p[h+3 : h+5]))
		switch kind {
		case 0x0d: // table leaf
			cells := h + 8
			for i := 0; i < n; i++ {
				if cells+2*i+2 > len(p) {
					return false, errSQLite
				}
				off := int(binary.BigEndian.Uint16(p[cells+2*i:]))
				row, matched, err := db.leafCell(p, off, matchCol, matchVal)
				if err != nil {
					return false, err
				}
				if !matched {
					continue
				}
				if !fn(row) {
					return false, nil
				}
			}
		case 0x05: // table interior
			cells := h + 12
			for i := 0; i < n; i++ {
				if cells+2*i+2 > len(p) {
					return false, errSQLite
				}
				off := int(binary.BigEndian.Uint16(p[cells+2*i:]))
				if off+4 > len(p) {
					return false, errSQLite
				}
				child := binary.BigEndian.Uint32(p[off:])
				if more, err := visit(child, depth+1); err != nil || !more {
					return more, err
				}
			}
			right := binary.BigEndian.Uint32(p[h+8:])
			return visit(right, depth+1)
		default:
			return false, errSQLite
		}
		return true, nil
	}
	_, err := visit(page, 0)
	return err
}

func (db *sqliteDB) leafCell(p []byte, off, matchCol int, matchVal string) (sqliteRow, bool, error) {
	if off >= len(p) {
		return sqliteRow{}, false, errSQLite
	}
	size, n1 := sqliteVarint(p[off:])
	rowid, n2 := sqliteVarint(p[off+n1:])
	if n1 == 0 || n2 == 0 {
		return sqliteRow{}, false, errSQLite
	}
	start := off + n1 + n2
	P := int(size)
	U := db.usable
	X := U - 35
	local := P
	if P > X {
		M := ((U-12)*32/255 - 23)
		K := M + (P-M)%(U-4)
		if K <= X {
			local = K
		} else {
			local = M
		}
	}
	if start+local > len(p) {
		return sqliteRow{}, false, errSQLite
	}
	if matchCol >= 0 {
		if val, ok := peekRecordString(p[start:start+local], matchCol); ok && val != matchVal {
			return sqliteRow{}, false, nil
		}
	}
	payload := make([]byte, 0, P)
	payload = append(payload, p[start:start+local]...)
	if local < P {
		if start+local+4 > len(p) {
			return sqliteRow{}, false, errSQLite
		}
		next := binary.BigEndian.Uint32(p[start+local:])
		for len(payload) < P && next != 0 {
			op, err := db.pages(next)
			if err != nil {
				return sqliteRow{}, false, err
			}
			next = binary.BigEndian.Uint32(op[0:4])
			take := U - 4
			if rem := P - len(payload); rem < take {
				take = rem
			}
			payload = append(payload, op[4:4+take]...)
		}
		if len(payload) < P {
			return sqliteRow{}, false, errSQLite
		}
	}
	cols, err := decodeRecord(payload)
	if err != nil {
		return sqliteRow{}, false, err
	}
	if matchCol >= 0 {
		if matchCol >= len(cols) {
			return sqliteRow{}, false, nil
		}
		if s, _ := cols[matchCol].(string); s != matchVal {
			return sqliteRow{}, false, nil
		}
	}
	return sqliteRow{RowID: int64(rowid), Cols: cols}, true, nil
}

// peekRecordString reads string column target from a possibly truncated local
// payload without following overflow pages. ok is false if the column extends
// past b.
func peekRecordString(b []byte, target int) (string, bool) {
	hs, n := sqliteVarint(b)
	if n == 0 || int(hs) > len(b) {
		return "", false
	}
	pos := int(hs)
	idx := 0
	for i := n; i < int(hs); idx++ {
		t, k := sqliteVarint(b[i:])
		if k == 0 {
			return "", false
		}
		i += k
		var size int
		switch {
		case t == 0, t == 8, t == 9:
			size = 0
		case t >= 1 && t <= 4:
			size = int(t)
		case t == 5:
			size = 6
		case t == 6, t == 7:
			size = 8
		case t >= 12:
			size = int(t-12) / 2
		default:
			return "", false
		}
		if pos+size > len(b) {
			return "", false
		}
		if idx == target {
			if t >= 13 && t%2 == 1 {
				return string(b[pos : pos+size]), true
			}
			return "", true
		}
		pos += size
	}
	return "", true
}

func decodeRecord(b []byte) ([]any, error) {
	hs, n := sqliteVarint(b)
	if n == 0 || int(hs) > len(b) {
		return nil, errSQLite
	}
	var types []uint64
	for i := n; i < int(hs); {
		t, k := sqliteVarint(b[i:])
		if k == 0 {
			return nil, errSQLite
		}
		types = append(types, t)
		i += k
	}
	pos := int(hs)
	out := make([]any, len(types))
	for i, t := range types {
		var size int
		switch {
		case t == 0, t == 8, t == 9:
			size = 0
		case t >= 1 && t <= 4:
			size = int(t)
		case t == 5:
			size = 6
		case t == 6, t == 7:
			size = 8
		case t >= 12:
			size = int(t-12) / 2
		default:
			return nil, errSQLite
		}
		if pos+size > len(b) {
			return nil, errSQLite
		}
		v := b[pos : pos+size]
		switch {
		case t == 0:
			out[i] = nil
		case t == 8:
			out[i] = int64(0)
		case t == 9:
			out[i] = int64(1)
		case t >= 1 && t <= 6:
			var x int64
			for _, c := range v {
				x = x<<8 | int64(c)
			}
			shift := uint(64 - 8*size)
			out[i] = x << shift >> shift
		case t == 7:
			out[i] = math.Float64frombits(binary.BigEndian.Uint64(v))
		case t >= 12 && t%2 == 0:
			out[i] = append([]byte(nil), v...)
		default:
			out[i] = string(v)
		}
		pos += size
	}
	return out, nil
}
