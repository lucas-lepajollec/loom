package nativeagent

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

type TranscriptImport struct {
	Session     Session `json:"session"`
	Events      int     `json:"events"`
	Unsupported int     `json:"unsupported"`
}

type transcriptReader struct {
	session     Session
	identity    string
	events      []Event
	unsupported int
}

func (t *transcriptReader) identify(provider, id, dir string) error {
	if !validID.MatchString(id) {
		return errors.New("invalid native conversation ID")
	}
	if t.identity != "" && (t.identity != id || t.session.Provider != provider) {
		return errors.New("file contains multiple conversations")
	}
	t.identity = id
	t.session.Provider = provider
	if t.session.Dir == "" {
		t.session.Dir = dir
	}
	return nil
}

func (t *transcriptReader) add(kind, text string) {
	if text != "" {
		t.events = append(t.events, Event{Kind: kind, Text: text})
	}
}

func (t *transcriptReader) message(role string, content any) {
	switch role {
	case "user", "assistant":
	default:
		return
	}
	if s, ok := content.(string); ok {
		t.add(role, s)
		return
	}
	for _, v := range arr(content) {
		b := obj(v)
		switch str(b["type"]) {
		case "input_text", "output_text", "text":
			t.add(role, str(b["text"]))
		case "thinking":
			t.add("thought", str(b["thinking"]))
		case "tool_use":
			t.events = append(t.events, Event{Kind: "tool", Key: str(b["id"]), Title: str(b["name"]), Text: description(b["input"])})
		case "tool_result":
			t.events = append(t.events, Event{Kind: "tool", Key: str(b["tool_use_id"]), Text: transcriptToolOutput(b["content"])})
		case "image", "input_image":
			t.add("attachment", "image")
			t.unsupported++
		default:
			t.unsupported++
		}
	}
}

// A nested image is represented by its type. Raw binary data is never needed
// to restore a conversation's text or tool history.
func transcriptToolOutput(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var pieces []string
		for _, c := range v {
			block := obj(c)
			if text := str(block["text"]); text != "" {
				pieces = append(pieces, text)
			} else if kind := str(block["type"]); kind != "" {
				pieces = append(pieces, "["+kind+"]")
			}
		}
		return strings.Join(pieces, "\n")
	default:
		return description(content)
	}
}

func (t *transcriptReader) record(m frame) error {
	typ := str(m["type"])
	payload := obj(m["payload"])
	if t.session.Created == 0 {
		if at, err := time.Parse(time.RFC3339Nano, str(m["timestamp"])); err == nil {
			t.session.Created = at.UnixMilli()
		}
	}
	switch {
	case typ == "session_meta":
		return t.identify("codex", str(payload["id"]), str(payload["cwd"]))
	case (typ == "user" || typ == "assistant") && str(m["sessionId"]) != "":
		if err := t.identify("claude", str(m["sessionId"]), str(m["cwd"])); err != nil {
			return err
		}
		msg := obj(m["message"])
		t.message(typ, msg["content"])
	case typ == "response_item":
		if t.session.Provider != "codex" {
			return errors.New("missing Codex session metadata")
		}
		switch str(payload["type"]) {
		case "message":
			t.message(str(payload["role"]), payload["content"])
		case "function_call", "custom_tool_call":
			args := str(payload["arguments"])
			if args == "" {
				args = str(payload["input"])
			}
			t.events = append(t.events, Event{Kind: "tool", Key: str(payload["call_id"]), Title: str(payload["name"]), Text: args})
		case "function_call_output", "custom_tool_call_output":
			t.events = append(t.events, Event{Kind: "tool", Key: str(payload["call_id"]), Text: transcriptToolOutput(payload["output"])})
		case "reasoning":
			for _, r := range arr(payload["summary"]) {
				t.add("thought", str(obj(r)["text"]))
			}
		default:
			t.unsupported++
		}
	case typ == "event_msg" || typ == "turn_context" || typ == "file-history-snapshot" || typ == "queue-operation":
		// Codex event_msg mirrors response items. These records and local CLI
		// bookkeeping do not add another user/assistant turn.
	default:
		t.unsupported++
	}
	return nil
}

// ImportCLITranscript consumes a user-selected JSONL stream and publishes the
// archive only after validating the whole file and its upstream identity.
func ImportCLITranscript(root string, r io.Reader) (TranscriptImport, error) {
	var t transcriptReader
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 64<<10), 16<<20)
	for line := 1; scan.Scan(); line++ {
		b := scan.Bytes()
		if len(b) == 0 {
			continue
		}
		var record frame
		if err := json.Unmarshal(b, &record); err != nil || record == nil {
			return TranscriptImport{}, fmt.Errorf("invalid JSONL at line %d", line)
		}
		if err := t.record(record); err != nil {
			return TranscriptImport{}, fmt.Errorf("line %d: %w", line, err)
		}
	}
	if err := scan.Err(); err != nil {
		return TranscriptImport{}, err
	}
	if t.identity == "" || len(t.events) == 0 {
		return TranscriptImport{}, errors.New("no supported Claude Code or Codex conversation in file")
	}
	if t.session.Created == 0 {
		t.session.Created = time.Now().UnixMilli()
	}
	s, err := ImportSnapshot(root, "cli-jsonl/"+t.session.Provider, t.identity, t.session, t.events)
	return TranscriptImport{Session: s, Events: len(t.events), Unsupported: t.unsupported}, err
}
