package nativeagent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tmux starts the test binary as the same worker subcommand used in production.
// A renamed copy acts as an offline CLI and speaks on real stdin/stdout pipes.
func TestMain(m *testing.M) {
	if len(os.Args) == 4 && os.Args[1] == "native-agent-worker" {
		if e := Worker(os.Args[2], os.Args[3]); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if filepath.Base(os.Args[0]) == "claude" {
		mockClaude()
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func mockClaude() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("2.1.333")
		return
	}
	enc := json.NewEncoder(os.Stdout)
	scan := bufio.NewScanner(os.Stdin)
	if len(os.Args) > 1 && os.Args[1] != "-p" {
		fmt.Println("native terminal attached")
		scan.Scan()
		return
	}
	for scan.Scan() {
		var m frame
		if json.Unmarshal(scan.Bytes(), &m) != nil {
			return
		}
		switch m["type"] {
		case "control_request":
			enc.Encode(frame{"type": "control_response", "response": frame{"request_id": m["request_id"], "subtype": "success", "response": frame{"models": []frame{{"value": "synthetic", "displayName": "Synthetic model"}}}}})
		case "user":
			enc.Encode(frame{"type": "system", "subtype": "init", "session_id": m["session_id"]})
			enc.Encode(frame{"type": "control_request", "request_id": "permission-1", "request": frame{"subtype": "can_use_tool", "tool_name": "Read", "input": frame{"path": "fixture"}}})
		case "control_response":
			enc.Encode(frame{"type": "assistant", "message": frame{"content": []frame{{"type": "text", "text": "fixture answer"}}}})
			enc.Encode(frame{"type": "result", "subtype": "success"})
		}
	}
}
func waitEvent(t *testing.T, root, id string, kind, key string) Event {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	var last Page
	for time.Now().Before(deadline) {
		var e error
		last, e = History(context.Background(), root, id, 0)
		if e != nil {
			t.Fatal(e)
		}
		for _, event := range last.Events {
			if event.Kind == kind && (key == "" || event.Key == key) {
				return event
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("missing %s/%s in %#v", kind, key, last)
	return Event{}
}
func TestTmuxConversationSurvivesClientReconnect(t *testing.T) {
	if !Available() {
		t.Skip("requires tmux")
	}
	tmp := t.TempDir()
	root := filepath.Join(tmp, "state")
	bin := filepath.Join(tmp, "bin")
	if e := os.Mkdir(bin, 0700); e != nil {
		t.Fatal(e)
	}
	exe, _ := os.Executable()
	if e := os.Symlink(exe, filepath.Join(bin, "claude")); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := context.Background()
	s, e := Create(ctx, root, Session{ID: NewID(), Dir: tmp, Provider: "claude"})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { tmux(ctx, root, "kill-server") }) // fresh socket derived from t.TempDir()
	waitEvent(t, root, s.ID, "state", "ready")
	retry, e := Create(ctx, root, s)
	if e != nil || retry.ID != s.ID {
		t.Fatal(retry, e)
	}
	action := Action{ID: NewID(), Kind: "send", Text: "first line\nsecond line"}
	if e = Send(ctx, root, s.ID, action); e != nil {
		t.Fatal(e)
	}
	if e = Send(ctx, root, s.ID, action); e != nil {
		t.Fatal(e)
	}
	q := waitEvent(t, root, s.ID, "request", "")
	if e = Send(ctx, root, s.ID, Action{ID: NewID(), Kind: "answer", Key: q.Key, Text: "deny"}); e != nil {
		t.Fatal(e)
	}
	waitEvent(t, root, s.ID, "end", "")
	if e = Send(ctx, root, s.ID, Action{ID: NewID(), Kind: "answer", Key: q.Key, Text: "allow"}); e == nil {
		t.Fatal("stale answer")
	}
	page, e := History(ctx, root, s.ID, 0)
	if e != nil || !page.Live {
		t.Fatal(page, e)
	}
	users := 0
	for _, event := range page.Events {
		if event.Kind == "user" {
			users++
			if event.Text != action.Text {
				t.Fatal(event)
			}
		}
	}
	if users != 1 {
		t.Fatal(users)
	}
	if e = Send(ctx, root, s.ID, Action{ID: NewID(), Kind: "terminal"}); e != nil {
		t.Fatal(e)
	}
	waitEvent(t, root, s.ID, "state", "terminal")
	if _, e = tmux(ctx, root, "resize-window", "-t", "="+s.ID, "-x", "90", "-y", "28"); e != nil {
		t.Fatal(e)
	}
	// The worker enters terminal mode before the child paints its first frame.
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, err := tmux(ctx, root, "capture-pane", "-p", "-t", s.ID+":0.0")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "native terminal attached") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("terminal did not render")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if e = Send(ctx, root, s.ID, Action{ID: NewID(), Kind: "close"}); e != nil {
		t.Fatal(e)
	}
	waitEvent(t, root, s.ID, "state", "stopped")
	later, e := History(ctx, root, s.ID, page.Cursor)
	if e != nil || len(later.Events) == 0 {
		t.Fatal(later, e)
	}
	if _, e = Read(root, "../escape"); e == nil {
		t.Fatal("invalid id")
	}
}
func TestAdapterContracts(t *testing.T) {
	for _, provider := range []string{"claude", "codex", "antigravity"} {
		t.Run(provider, func(t *testing.T) {
			var frames []frame
			var events []Event
			p := newProtocol(Session{ID: NewID(), Dir: t.TempDir(), Provider: provider}, func(e Event) { events = append(events, e) }, func(m frame) error { frames = append(frames, m); return nil })
			if e := p.initialize(); e != nil {
				t.Fatal(e)
			}
			recv := func(raw string) {
				t.Helper()
				var m frame
				dec := json.NewDecoder(strings.NewReader(raw))
				dec.UseNumber()
				if e := dec.Decode(&m); e != nil {
					t.Fatal(e)
				}
				if e := p.receive(m); e != nil {
					t.Fatal(e)
				}
			}
			switch provider {
			case "claude":
				recv(`{"type":"control_response","response":{"request_id":"1","subtype":"success","response":{}}}`)
			case "codex":
				recv(`{"id":1,"result":{}}`)
				recv(`{"id":3,"result":{"thread":{"id":"fixture"}}}`)
			case "antigravity":
				recv(`{"id":1,"result":{"protocolVersion":1}}`)
				recv(`{"id":2,"result":{"sessionId":"fixture"}}`)
			}
			if p.state != "ready" {
				t.Fatal(p.state)
			}
			if e := p.action(Action{Kind: "send", Text: "hello"}); e != nil {
				t.Fatal(e)
			}
			var choice string
			switch provider {
			case "claude":
				recv(`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Edit","input":{"file_path":"demo"}}}`)
				choice = "deny"
			case "codex":
				recv(`{"id":9007199254740993,"method":"item/fileChange/requestApproval","params":{}}`)
				choice = "decline"
			case "antigravity":
				recv(`{"id":"r1","method":"session/request_permission","params":{"options":[{"optionId":"n","name":"Decline"}],"toolCall":{"title":"edit"}}}`)
				choice = "n"
			}
			if len(p.pending) != 1 {
				t.Fatal(p.pending)
			}
			for k := range p.pending {
				if e := p.action(Action{Kind: "answer", Key: k, Text: "unexpected"}); e == nil {
					t.Fatal("invalid choice")
				}
				if e := p.action(Action{Kind: "answer", Key: k, Text: choice}); e != nil {
					t.Fatal(e)
				}
			}
			if provider == "codex" && fmt.Sprint(frames[len(frames)-1]["id"]) != "9007199254740993" {
				t.Fatal("RPC id lost precision")
			}
			switch provider {
			case "claude":
				recv(`{"type":"result","subtype":"success"}`)
			case "codex":
				recv(`{"method":"turn/completed","params":{"turn":{"status":"completed"}}}`)
			case "antigravity":
				recv(`{"id":3,"result":{"stopReason":"end_turn"}}`)
			}
			if p.state != "ready" || len(events) == 0 {
				t.Fatal(events)
			}
		})
	}
}

func TestAntigravityRestoresOnlyOfferedSettingsBeforeAcceptingPrompts(t *testing.T) {
	for _, reject := range []bool{false, true} {
		var sent []frame
		p := newProtocol(Session{Provider: "antigravity", Model: "B", mode: "review"}, func(Event) {}, func(m frame) error { sent = append(sent, m); return nil })
		p.nativeID = "thread"
		settings := frame{"modes": frame{"currentModeId": "normal", "availableModes": []any{frame{"id": "review", "name": "Review"}}}, "configOptions": []any{frame{"id": "model", "category": "model", "currentValue": "A", "options": []any{frame{"value": "B", "name": "B"}}}}}
		if err := p.agyResponse("session/load", settings); err != nil {
			t.Fatal(err)
		}
		if len(sent) != 1 || sent[0]["method"] != "session/set_mode" || p.state != "starting" {
			t.Fatal(sent, p.state)
		}
		if err := p.action(Action{Kind: "send", Text: "hello"}); err == nil {
			t.Fatal("turn started before settings were restored")
		}
		reply := frame{"id": 1, "result": frame{}}
		if reject {
			reply = frame{"id": 1, "error": frame{"message": "refused"}}
		}
		if err := p.receive(reply); err != nil {
			t.Fatal(err)
		}
		if reject {
			if p.state != "failed" || len(sent) != 1 {
				t.Fatal(p.state, sent)
			}
			continue
		}
		if len(sent) != 2 || sent[1]["method"] != "session/set_config_option" || obj(sent[1]["params"])["value"] != "B" {
			t.Fatal(sent)
		}
		if err := p.receive(frame{"id": 2, "result": frame{}}); err != nil || p.state != "ready" {
			t.Fatal(p.state, err)
		}
	}
}

func TestServiceFindsUserCLI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	dir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	name := "loom-user-cli-fixture"
	want := filepath.Join(dir, name)
	if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	got, err := executable(name)
	if err != nil || got != want {
		t.Fatal(got, err)
	}
	for _, entry := range privateEnv() {
		if strings.HasPrefix(entry, "PATH=") {
			for _, d := range filepath.SplitList(strings.TrimPrefix(entry, "PATH=")) {
				if d == dir {
					return
				}
			}
		}
	}
	t.Fatal("CLI child cannot find its user-installed dependencies")
}
