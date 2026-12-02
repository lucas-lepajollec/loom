package nativeagent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lucas-lepajollec/loom/internal/loom/store"
)

// Only metadata needed by navigation leaves the conversation route.
type Summary struct {
	StartedAt  int64 `json:"startedAt,omitempty"`
	FinishedAt int64 `json:"finishedAt,omitempty"`
	FailedAt   int64 `json:"failedAt,omitempty"`

	State    string `json:"state"`
	Updated  int64  `json:"updated"`
	Pending  int    `json:"pending"`
	Notice   string `json:"notice,omitempty"`
	NoticeAt int64  `json:"noticeAt,omitempty"`
}
type Row struct {
	Pinned bool `json:"pinned,omitempty"`
	Session
	Summary
}

// Display preferences belong to the session owner, including after the worker
// exits. Keep the original creation metadata intact for idempotent retries.
type displayPrefs struct {
	Name   string `json:"name,omitempty"`
	Pinned bool   `json:"pinned,omitempty"`
}

func displaySettings(root, id string) (displayPrefs, error) {
	var prefs displayPrefs
	b, err := os.ReadFile(filepath.Join(root, id, "display.json"))
	if os.IsNotExist(err) {
		return prefs, nil
	}
	if err != nil {
		return prefs, err
	}
	err = json.Unmarshal(b, &prefs)
	return prefs, err
}

func SetDisplay(root, id string, a Action) error {
	launchLock.Lock()
	defer launchLock.Unlock()
	if _, err := Read(root, id); err != nil {
		return err
	}
	prefs, err := displaySettings(root, id)
	if err != nil {
		return err
	}
	switch a.Kind {
	case "rename":
		name := strings.TrimSpace(a.Text)
		if name == "" || utf8.RuneCountInString(name) > 160 || strings.ContainsAny(name, "\x00\r\n") {
			return errors.New("invalid session name")
		}
		prefs.Name = name
	case "pin", "unpin":
		prefs.Pinned = a.Kind == "pin"
	default:
		return errors.New("unknown session preference")
	}
	b, err := json.Marshal(prefs)
	if err != nil {
		return err
	}
	return store.WriteFileAtomic(filepath.Join(root, id, "display.json"), b, 0600)
}

func Overview(ctx context.Context, root string) ([]Row, error) {
	sessions, e := List(root)
	if e != nil {
		return nil, e
	}
	rows := make([]Row, 0, len(sessions))
	if len(sessions) == 0 {
		return rows, nil
	}
	raw, _ := tmux(ctx, root, "list-sessions", "-F", "#{session_name}")
	live := map[string]bool{}
	for _, id := range strings.Fields(string(raw)) {
		live[id] = true
	}
	for _, session := range sessions {
		var s Summary
		if data, err := os.ReadFile(filepath.Join(root, session.ID, "summary.json")); err == nil {
			_ = json.Unmarshal(data, &s)
		}
		if !live[session.ID] {
			s.State = "stopped"
			s.Pending = 0
		} else if s.State == "" {
			s.State = "starting"
		}
		prefs, err := displaySettings(root, session.ID)
		if err != nil {
			return nil, err
		}
		if prefs.Name != "" {
			session.Name = prefs.Name
		}
		rows = append(rows, Row{Session: session, Summary: s, Pinned: prefs.Pinned})
	}
	return rows, nil
}
func (s *Summary) observe(dir string, e Event) error {
	now := time.Now().UnixMilli()
	switch e.Kind {
	case "request":
		s.Pending++
	case "resolved":
		if s.Pending > 0 {
			s.Pending--
		}
	case "end":
		if e.Text != "interrupted" && e.Text != "cancelled" {
			s.FinishedAt = now
		}
		s.Pending = 0
	case "error":
		s.FailedAt = now
		s.Pending = 0
	case "terminal":
		s.Pending = 0
	case "state":
		s.State = e.Key
		if e.Key == "working" {
			s.StartedAt = now
		}
		if e.Key == "starting" || e.Key == "stopped" {
			s.Pending = 0
		}
	case "diagnostic":
		s.Notice = e.Text
		s.NoticeAt = now
	default:
		return nil
	}
	s.Updated = now
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return store.WriteFileAtomic(filepath.Join(dir, "summary.json"), raw, 0600)
}

// Current reads the status of exactly one session, including exits while Loom was offline.
func Current(ctx context.Context, root, id string) (Summary, error) {
	var s Summary
	if _, err := Read(root, id); err != nil {
		return s, err
	}
	data, err := os.ReadFile(filepath.Join(root, id, "summary.json"))
	if err == nil {
		if err = json.Unmarshal(data, &s); err != nil {
			return s, err
		}
	} else if !os.IsNotExist(err) {
		return s, err
	}
	_, err = tmux(ctx, root, "has-session", "-t", "="+id)
	if ctx.Err() != nil {
		return s, ctx.Err()
	}
	if err != nil {
		s.State = "stopped"
		s.Pending = 0
	} else if s.State == "" {
		s.State = "starting"
	}
	return s, nil
}
