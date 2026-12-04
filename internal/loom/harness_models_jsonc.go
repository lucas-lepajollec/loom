package loom

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// stripJSONC removes // line comments, /* */ block comments, and trailing
// commas outside string literals so standard encoding/json can parse JSONC.
func stripJSONC(src []byte) []byte {
	src = bytes.TrimPrefix(src, []byte{0xEF, 0xBB, 0xBF})
	// First pass: strip comments while preserving string literals verbatim.
	var noComments bytes.Buffer
	noComments.Grow(len(src))
	inStr := false
	escaped := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inStr {
			noComments.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			noComments.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				i += 2
				for i < len(src) && src[i] != '\n' {
					i++
				}
				if i < len(src) {
					noComments.WriteByte('\n')
				}
				continue
			}
			if src[i+1] == '*' {
				i += 2
				for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
					if src[i] == '\n' {
						noComments.WriteByte('\n')
					}
					i++
				}
				if i+1 < len(src) {
					i++ // skip '/'
				} else {
					break
				}
				continue
			}
		}
		noComments.WriteByte(c)
	}

	// Second pass: remove trailing commas before '}' or ']'.
	b := noComments.Bytes()
	var out bytes.Buffer
	out.Grow(len(b))
	inStr = false
	escaped = false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inStr {
			out.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out.WriteByte(c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\r' || b[j] == '\n') {
				j++
			}
			if j < len(b) && (b[j] == '}' || b[j] == ']') {
				continue
			}
		}
		out.WriteByte(c)
	}
	return out.Bytes()
}

func parseJSONCObject(src []byte) (map[string]json.RawMessage, error) {
	stripped := bytes.TrimSpace(stripJSONC(src))
	if len(stripped) == 0 {
		return map[string]json.RawMessage{}, nil
	}
	if stripped[0] != '{' {
		return nil, errors.New("configuration root must be a JSON object")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(stripped, &obj); err != nil {
		return nil, fmt.Errorf("invalid JSON/JSONC: %w", err)
	}
	if obj == nil {
		return nil, errors.New("configuration root must be a JSON object")
	}
	return obj, nil
}

type jsoncTokKind int

const (
	tokPunct jsoncTokKind = iota
	tokString
	tokAtom
)

type jsoncToken struct {
	kind  jsoncTokKind
	start int
	end   int
	text  string
}

func lexJSONC(src []byte) ([]jsoncToken, error) {
	var toks []jsoncToken
	n := len(src)
	i := 0
	if bytes.HasPrefix(src, []byte{0xEF, 0xBB, 0xBF}) {
		i = 3
	}
	for i < n {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i++
			continue
		}
		if c == '/' && i+1 < n {
			if src[i+1] == '/' {
				i += 2
				for i < n && src[i] != '\n' {
					i++
				}
				continue
			}
			if src[i+1] == '*' {
				i += 2
				closed := false
				for i+1 < n {
					if src[i] == '*' && src[i+1] == '/' {
						i += 2
						closed = true
						break
					}
					i++
				}
				if !closed {
					return nil, errors.New("unterminated block comment in JSONC")
				}
				continue
			}
		}
		switch c {
		case '{', '}', '[', ']', ':', ',':
			toks = append(toks, jsoncToken{kind: tokPunct, start: i, end: i + 1, text: string(c)})
			i++
		case '"':
			start := i
			i++
			escaped := false
			closed := false
			for i < n {
				ch := src[i]
				if escaped {
					escaped = false
				} else if ch == '\\' {
					escaped = true
				} else if ch == '"' {
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, errors.New("unterminated string literal in JSONC")
			}
			var decoded string
			if err := json.Unmarshal(src[start:i], &decoded); err != nil {
				return nil, fmt.Errorf("invalid JSON string: %w", err)
			}
			toks = append(toks, jsoncToken{kind: tokString, start: start, end: i, text: decoded})
		default:
			start := i
			for i < n {
				ch := src[i]
				if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' ||
					ch == '{' || ch == '}' || ch == '[' || ch == ']' ||
					ch == ':' || ch == ',' || ch == '"' || ch == '/' {
					break
				}
				i++
			}
			if i == start {
				return nil, fmt.Errorf("unexpected character %q in JSONC", c)
			}
			toks = append(toks, jsoncToken{kind: tokAtom, start: start, end: i, text: string(src[start:i])})
		}
	}
	return toks, nil
}

type jsoncMember struct {
	key        string
	keyTok     jsoncToken
	valStart   int // byte offset of value start
	valEnd     int // byte offset of value end
	valTokIdx  int // index of first token of value
	nextTokIdx int // index of token after value (before optional comma)
	commaPos   int // byte offset of trailing comma, or -1
}

type jsoncObject struct {
	openPos  int
	closePos int
	members  []jsoncMember
}

func skipJSONCValue(toks []jsoncToken, idx int) (endByte int, nextIdx int, err error) {
	if idx >= len(toks) {
		return 0, 0, errors.New("unexpected end of JSONC value")
	}
	t := toks[idx]
	if t.kind == tokString || t.kind == tokAtom {
		return t.end, idx + 1, nil
	}
	if t.kind == tokPunct && (t.text == "{" || t.text == "[") {
		depth := 1
		i := idx + 1
		for i < len(toks) && depth > 0 {
			if toks[i].kind == tokPunct {
				switch toks[i].text {
				case "{", "[":
					depth++
				case "}", "]":
					depth--
				}
			}
			if depth == 0 {
				return toks[i].end, i + 1, nil
			}
			i++
		}
		return 0, 0, errors.New("unclosed JSONC container")
	}
	return 0, 0, fmt.Errorf("unexpected token %q in JSONC", t.text)
}

func parseJSONCObjectSpan(toks []jsoncToken, openIdx int) (jsoncObject, error) {
	if openIdx >= len(toks) || toks[openIdx].kind != tokPunct || toks[openIdx].text != "{" {
		return jsoncObject{}, errors.New("expected JSON object")
	}
	obj := jsoncObject{openPos: toks[openIdx].start}
	i := openIdx + 1
	for i < len(toks) {
		if toks[i].kind == tokPunct && toks[i].text == "}" {
			obj.closePos = toks[i].start
			return obj, nil
		}
		if toks[i].kind != tokString {
			return jsoncObject{}, fmt.Errorf("expected object key, got %q", toks[i].text)
		}
		keyTok := toks[i]
		i++
		if i >= len(toks) || toks[i].kind != tokPunct || toks[i].text != ":" {
			return jsoncObject{}, errors.New("expected ':' after object key")
		}
		i++
		if i >= len(toks) {
			return jsoncObject{}, errors.New("missing value for key " + keyTok.text)
		}
		valTokIdx := i
		valStart := toks[i].start
		valEnd, nextIdx, err := skipJSONCValue(toks, i)
		if err != nil {
			return jsoncObject{}, err
		}
		commaPos := -1
		i = nextIdx
		if i < len(toks) && toks[i].kind == tokPunct && toks[i].text == "," {
			commaPos = toks[i].start
			i++
		}
		obj.members = append(obj.members, jsoncMember{
			key:        keyTok.text,
			keyTok:     keyTok,
			valStart:   valStart,
			valEnd:     valEnd,
			valTokIdx:  valTokIdx,
			nextTokIdx: nextIdx,
			commaPos:   commaPos,
		})
	}
	return jsoncObject{}, errors.New("unterminated JSON object")
}

func lineIndentAt(src []byte, pos int) string {
	lineStart := pos
	for lineStart > 0 && src[lineStart-1] != '\n' {
		lineStart--
	}
	end := lineStart
	for end < len(src) && (src[end] == ' ' || src[end] == '\t') {
		end++
	}
	return string(src[lineStart:end])
}

func detectIndentUnit(src []byte, obj jsoncObject, baseIndent string) string {
	if len(obj.members) > 0 {
		mIndent := lineIndentAt(src, obj.members[0].keyTok.start)
		if len(mIndent) > len(baseIndent) && strings.HasPrefix(mIndent, baseIndent) {
			return mIndent[len(baseIndent):]
		}
	}
	return "  "
}

func formatJSONIndented(value any, baseIndent, unit string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent(baseIndent, unit)
	if err := enc.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func encodeJSONString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}

// jsoncSetObjectMember sets key=value inside the object span, preserving all
// comments and unrelated keys.
func jsoncSetObjectMember(src []byte, obj jsoncObject, key string, value any) ([]byte, error) {
	baseIndent := lineIndentAt(src, obj.closePos)
	unit := detectIndentUnit(src, obj, baseIndent)
	memberIndent := baseIndent + unit

	// Update existing member in place.
	for _, m := range obj.members {
		if m.key == key {
			kIndent := lineIndentAt(src, m.keyTok.start)
			formatted, err := formatJSONIndented(value, kIndent, unit)
			if err != nil {
				return nil, err
			}
			var out bytes.Buffer
			out.Grow(len(src) + len(formatted))
			out.Write(src[:m.valStart])
			out.Write(formatted)
			out.Write(src[m.valEnd:])
			return out.Bytes(), nil
		}
	}

	// Insert new member before closing brace.
	formatted, err := formatJSONIndented(value, memberIndent, unit)
	if err != nil {
		return nil, err
	}
	entry := memberIndent + encodeJSONString(key) + ": " + string(formatted)

	if len(obj.members) == 0 {
		var out bytes.Buffer
		out.Grow(len(src) + len(entry) + 16)
		// Preserve any comments between '{' and '}'.
		inner := src[obj.openPos+1 : obj.closePos]
		out.Write(src[:obj.openPos+1])
		if len(bytes.TrimSpace(inner)) == 0 {
			out.WriteString("\n")
			out.WriteString(entry)
			out.WriteString("\n")
			out.WriteString(baseIndent)
		} else {
			trimmedRight := bytes.TrimRight(inner, " \t")
			out.Write(trimmedRight)
			if len(trimmedRight) > 0 && trimmedRight[len(trimmedRight)-1] != '\n' {
				out.WriteByte('\n')
			}
			out.WriteString(entry)
			out.WriteString("\n")
			out.WriteString(baseIndent)
		}
		out.Write(src[obj.closePos:])
		return out.Bytes(), nil
	}

	last := obj.members[len(obj.members)-1]
	// Insert right before closing brace, adding a comma after the previous
	// member's value if it did not already have one.
	closeLineStart := obj.closePos
	for closeLineStart > obj.openPos+1 && (src[closeLineStart-1] == ' ' || src[closeLineStart-1] == '\t') {
		closeLineStart--
	}

	var out bytes.Buffer
	out.Grow(len(src) + len(entry) + 16)
	if last.commaPos == -1 {
		out.Write(src[:last.valEnd])
		out.WriteByte(',')
		between := src[last.valEnd:closeLineStart]
		out.Write(between)
		if len(between) == 0 || between[len(between)-1] != '\n' {
			out.WriteByte('\n')
		}
	} else {
		between := src[last.valEnd:closeLineStart]
		out.Write(src[:closeLineStart])
		if len(between) == 0 || between[len(between)-1] != '\n' {
			out.WriteByte('\n')
		}
	}
	out.WriteString(entry)
	out.WriteByte('\n')
	out.WriteString(baseIndent)
	out.Write(src[obj.closePos:])
	return out.Bytes(), nil
}

// jsoncDeleteObjectMember deletes key from the object span, preserving all
// comments and unrelated keys.
func jsoncDeleteObjectMember(src []byte, obj jsoncObject, key string) ([]byte, bool) {
	idx := -1
	for i, m := range obj.members {
		if m.key == key {
			idx = i
			break
		}
	}
	if idx == -1 {
		return src, false
	}
	m := obj.members[idx]

	// Determine start of the member's own line if nothing else precedes key on that line.
	delStart := m.keyTok.start
	lineStart := delStart
	for lineStart > 0 && src[lineStart-1] != '\n' {
		lineStart--
	}
	onlyWSBeforeKey := true
	for i := lineStart; i < m.keyTok.start; i++ {
		if src[i] != ' ' && src[i] != '\t' {
			onlyWSBeforeKey = false
			break
		}
	}
	if onlyWSBeforeKey && lineStart > obj.openPos {
		delStart = lineStart
	}

	// Case 1: member has a trailing comma (not the last member, or trailing comma in JSONC).
	if m.commaPos != -1 {
		delEnd := m.commaPos + 1
		// Consume trailing horizontal spaces and one newline if the line ends cleanly.
		j := delEnd
		for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
			j++
		}
		if j < len(src) && src[j] == '\r' {
			j++
		}
		if j < len(src) && src[j] == '\n' && onlyWSBeforeKey {
			delEnd = j + 1
		}
		var out bytes.Buffer
		out.Write(src[:delStart])
		out.Write(src[delEnd:])
		return out.Bytes(), true
	}

	// Case 2: last member without trailing comma.
	delEnd := m.valEnd
	j := delEnd
	for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
		j++
	}
	if j < len(src) && src[j] == '\r' {
		j++
	}
	if j < len(src) && src[j] == '\n' && onlyWSBeforeKey {
		delEnd = j + 1
	}

	var out bytes.Buffer
	if idx > 0 && obj.members[idx-1].commaPos != -1 {
		prevComma := obj.members[idx-1].commaPos
		out.Write(src[:prevComma])
		out.Write(src[prevComma+1 : delStart])
		out.Write(src[delEnd:])
	} else {
		out.Write(src[:delStart])
		out.Write(src[delEnd:])
	}
	return out.Bytes(), true
}

// jsoncSetNestedObjectKey sets root[sectionKey][entryKey] = value while
// preserving JSONC comments and all unrelated fields.
func jsoncSetNestedObjectKey(src []byte, sectionKey, entryKey string, value any) ([]byte, error) {
	if _, err := parseJSONCObject(src); err != nil {
		return nil, err
	}
	toks, err := lexJSONC(src)
	if err != nil {
		return nil, err
	}
	if len(toks) == 0 {
		return nil, errors.New("empty JSON/JSONC document")
	}
	root, err := parseJSONCObjectSpan(toks, 0)
	if err != nil {
		return nil, err
	}

	var out []byte
	var secMember *jsoncMember
	for i := range root.members {
		if root.members[i].key == sectionKey {
			secMember = &root.members[i]
			break
		}
	}
	if secMember != nil {
		if toks[secMember.valTokIdx].kind != tokPunct || toks[secMember.valTokIdx].text != "{" {
			return nil, fmt.Errorf("config key %q is not a JSON object", sectionKey)
		}
		secObj, err := parseJSONCObjectSpan(toks, secMember.valTokIdx)
		if err != nil {
			return nil, err
		}
		out, err = jsoncSetObjectMember(src, secObj, entryKey, value)
		if err != nil {
			return nil, err
		}
	} else {
		out, err = jsoncSetObjectMember(src, root, sectionKey, map[string]any{entryKey: value})
		if err != nil {
			return nil, err
		}
	}

	// Validate the edited document before returning.
	if _, err := parseJSONCObject(out); err != nil {
		return nil, fmt.Errorf("refusing to write invalid JSON/JSONC after merge: %w", err)
	}
	return out, nil
}

// jsoncDeleteNestedObjectKey removes root[sectionKey][entryKey] while
// preserving JSONC comments and all unrelated fields.
func jsoncDeleteNestedObjectKey(src []byte, sectionKey, entryKey string) ([]byte, bool, error) {
	if _, err := parseJSONCObject(src); err != nil {
		return nil, false, err
	}
	toks, err := lexJSONC(src)
	if err != nil {
		return nil, false, err
	}
	if len(toks) == 0 {
		return src, false, nil
	}
	root, err := parseJSONCObjectSpan(toks, 0)
	if err != nil {
		return nil, false, err
	}
	var secMember *jsoncMember
	for i := range root.members {
		if root.members[i].key == sectionKey {
			secMember = &root.members[i]
			break
		}
	}
	if secMember == nil {
		return src, false, nil
	}
	if toks[secMember.valTokIdx].kind != tokPunct || toks[secMember.valTokIdx].text != "{" {
		return nil, false, fmt.Errorf("config key %q is not a JSON object", sectionKey)
	}
	secObj, err := parseJSONCObjectSpan(toks, secMember.valTokIdx)
	if err != nil {
		return nil, false, err
	}
	out, changed := jsoncDeleteObjectMember(src, secObj, entryKey)
	if !changed {
		return src, false, nil
	}
	if _, err := parseJSONCObject(out); err != nil {
		return nil, false, fmt.Errorf("refusing to write invalid JSON/JSONC after remove: %w", err)
	}
	return out, true, nil
}
