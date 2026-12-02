package loom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/nativeagent"
	"github.com/lucas-lepajollec/loom/internal/loom/policy"
	"github.com/lucas-lepajollec/loom/internal/loom/store"
	bolt "go.etcd.io/bbolt"
)

type nativeJob struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Agent         string `json:"agentType"`
	Dir           string `json:"workingDir"`
	PromptMode    string `json:"promptMode"`
	Prompt        string `json:"promptText,omitempty"`
	File          string `json:"promptFilePath,omitempty"`
	InputMode     string `json:"inputMode"`
	Command       string `json:"launchCommand,omitempty"`
	Notes         string `json:"notes,omitempty"`
	Type          string `json:"scheduleType"`
	RunAt         int64  `json:"runAt,omitempty"`
	Minutes       int    `json:"intervalMinutes,omitempty"`
	Daily         string `json:"dailyTime,omitempty"`
	Weekly        string `json:"weeklyTime,omitempty"`
	Days          []int  `json:"weeklyDays,omitempty"`
	Zone          string `json:"timezone,omitempty"`
	Enabled       bool   `json:"enabled"`
	Concurrency   string `json:"concurrencyPolicy"`
	ClosePrevious bool   `json:"autoClosePreviousSession"`
	Next          int64  `json:"nextRunAt"`
	Last          int64  `json:"lastRunAt"`
	LastStatus    string `json:"lastStatus,omitempty"`
	Completed     bool   `json:"completedOnce,omitempty"`
}
type nativeRun struct {
	ID       string `json:"id"`
	Job      string `json:"cronJobId"`
	Agent    string `json:"agent,omitempty"`
	Session  string `json:"sessionId"`
	Name     string `json:"sessionName"`
	Started  int64  `json:"startedAt"`
	Finished int64  `json:"finishedAt,omitempty"`
	Status   string `json:"status"`
	Error    string `json:"errorMessage,omitempty"`
	Trigger  string `json:"triggerType"`
}
type scheduleData struct {
	Jobs map[string]nativeJob
	Runs []nativeRun
}

func scheduleTx(write bool, fn func(*scheduleData) error) error {
	tx := store.View
	if write {
		tx = store.Update
	}
	return tx(dbPath(), "native_agent_schedule", func(b *bolt.Bucket) error {
		d := scheduleData{Jobs: map[string]nativeJob{}, Runs: []nativeRun{}}
		const key = "agent-schedule-v1"
		if b != nil {
			if raw := b.Get([]byte(key)); len(raw) > 0 {
				if e := json.Unmarshal(raw, &d); e != nil {
					return e
				}
			}
		}
		if e := fn(&d); e != nil {
			return e
		}
		if !write {
			return nil
		}
		raw, e := json.Marshal(d)
		if e != nil {
			return e
		}
		return b.Put([]byte(key), raw)
	})
}
func (j nativeJob) next(now time.Time) (int64, error) {
	zone := time.Local
	if j.Zone != "" {
		var e error
		zone, e = time.LoadLocation(j.Zone)
		if e != nil {
			return 0, e
		}
	}
	now = now.In(zone)
	switch j.Type {
	case "once":
		if j.RunAt <= 0 {
			return 0, errors.New("invalid run time")
		}
		return j.RunAt, nil
	case "interval":
		if j.Minutes < 1 || j.Minutes > 525600 {
			return 0, errors.New("invalid interval")
		}
		return now.Add(time.Duration(j.Minutes) * time.Minute).UnixMilli(), nil
	case "daily", "weekly":
		clock := j.Daily
		if j.Type == "weekly" {
			clock = j.Weekly
			if len(j.Days) == 0 {
				return 0, errors.New("select a weekday")
			}
			for _, d := range j.Days {
				if d < 0 || d > 6 {
					return 0, errors.New("invalid weekday")
				}
			}
		}
		at, e := time.Parse("15:04", clock)
		if e != nil {
			return 0, e
		}
		for offset := 0; offset <= 8; offset++ {
			d := now.AddDate(0, 0, offset)
			candidate := time.Date(d.Year(), d.Month(), d.Day(), at.Hour(), at.Minute(), 0, 0, zone)
			if candidate.Hour() != at.Hour() || candidate.Minute() != at.Minute() {
				continue
			}
			if candidate.After(now) && (j.Type == "daily" || slices.Contains(j.Days, int(candidate.Weekday()))) {
				return candidate.UnixMilli(), nil
			}
		}
	}
	return 0, errors.New("invalid schedule")
}
func (j nativeJob) validate() error {
	if j.Name == "" || len(j.Name) > 256 || !filepath.IsAbs(j.Dir) {
		return errors.New("name and absolute working directory required")
	}
	switch j.Agent {
	case "claude", "codex", "antigravity", "shell":
	default:
		return errors.New("scheduled input unavailable for this CLI")
	}
	if j.Agent != "shell" && j.Command != "" {
		return errors.New("launch command requires a shell job")
	}
	if j.PromptMode == "inline_text" {
		if strings.TrimSpace(j.Prompt) == "" || len(j.Prompt) > 65536 {
			return errors.New("invalid prompt")
		}
	} else if j.PromptMode != "prompt_file_path" || j.File == "" {
		return errors.New("invalid prompt source")
	}
	if j.Concurrency != "warn_only" && j.Concurrency != "skip_if_same_agent_running" {
		return errors.New("invalid concurrency policy")
	}
	_, e := j.next(time.Now())
	return e
}
func (j nativeJob) prompt() (string, error) {
	if j.PromptMode == "inline_text" {
		return j.Prompt, nil
	}
	path := j.File
	if filepath.IsAbs(path) {
		var e error
		path, e = filepath.Rel(j.Dir, path)
		if e != nil {
			return "", e
		}
	}
	root, e := os.OpenRoot(j.Dir)
	if e != nil {
		return "", e
	}
	defer root.Close()
	f, e := root.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 65537))
	if e != nil {
		return "", e
	}
	if len(b) > 65536 || strings.TrimSpace(string(b)) == "" {
		return "", errors.New("invalid prompt file")
	}
	return string(b), nil
}

// Claim the due instant and publish its run in one Bolt transaction. A restart
// keeps the interrupted record for inspection without reissuing a shell command.
func reserveNativeRun(id, trigger string, now time.Time) (nativeJob, nativeRun, error) {
	var j nativeJob
	var run nativeRun
	err := scheduleTx(true, func(d *scheduleData) error {
		var ok bool
		j, ok = d.Jobs[id]
		if !ok {
			return errors.New("unknown job")
		}
		if trigger == "scheduled" {
			if !j.Enabled || j.Next == 0 || j.Next > now.UnixMilli() {
				return errors.New("job no longer due")
			}
			if j.Type == "once" {
				j.Enabled = false
				j.Completed = true
				j.Next = 0
			} else {
				next, e := j.next(now)
				if e != nil {
					return e
				}
				j.Next = next
			}
		}
		run = nativeRun{ID: nativeagent.NewID(), Job: id, Agent: j.Agent, Session: nativeagent.NewID(), Name: j.Name, Started: now.UnixMilli(), Status: "created", Trigger: trigger}
		if trigger == "scheduled" && j.Concurrency == "skip_if_same_agent_running" {
			for _, prior := range d.Runs {
				if prior.Status == "created" && prior.Agent == j.Agent {
					run.Status = "skipped"
					run.Error = "another launch of this CLI is in progress"
					run.Finished = now.UnixMilli()
					if trigger == "scheduled" && j.Type == "once" {
						j.Completed = false
						j.Enabled = true
						j.Next = now.Add(time.Minute).UnixMilli()
					}
					break
				}
			}
		}
		j.Last = run.Started
		j.LastStatus = run.Status
		d.Jobs[id] = j
		d.Runs = append([]nativeRun{run}, d.Runs...)
		if len(d.Runs) > 2000 {
			d.Runs = d.Runs[:2000]
		}
		return nil
	})
	return j, run, err
}
func finishNativeRun(run nativeRun, status string, err error) error {
	return scheduleTx(true, func(d *scheduleData) error {
		for i, r := range d.Runs {
			if r.ID != run.ID || r.Status != "created" {
				continue
			}
			r.Status = status
			r.Finished = time.Now().UnixMilli()
			if err != nil {
				r.Error = err.Error()
			}
			d.Runs[i] = r
			break
		}
		if j, ok := d.Jobs[run.Job]; ok && j.Last == run.Started {
			j.LastStatus = status
			if status == "skipped" && run.Trigger == "scheduled" && j.Type == "once" && j.Completed {
				j.Completed = false
				j.Enabled = true
				j.Next = time.Now().Add(time.Minute).UnixMilli()
			}
			d.Jobs[j.ID] = j
		}
		return nil
	})
}
func executeNativeJob(ctx context.Context, j nativeJob, run nativeRun) (string, error) {
	text, e := j.prompt()
	if e != nil {
		return "failed", e
	}
	detail := text
	if j.Command != "" {
		detail = j.Command + "\n" + text
	}
	in := policy.Input{Subject: "codeman.session", MachineID: "local", Workdir: j.Dir, Command: j.Agent, Detail: j.Name, Fallback: policy.Allow}
	if e = workspaceSessions.authorizePolicy(ctx, in, false); e != nil {
		return "failed", e
	}
	if j.Agent == "shell" {
		in.Subject = "node.terminal"
		in.Command = detail
		if e = workspaceSessions.authorizePolicy(ctx, in, false); e != nil {
			return "failed", e
		}
	}
	previous := map[string]bool{}
	if e = scheduleTx(false, func(d *scheduleData) error {
		for _, r := range d.Runs {
			if r.Job == j.ID && r.ID != run.ID {
				previous[r.Session] = true
			}
		}
		return nil
	}); e != nil {
		return "failed", e
	}
	rows, e := nativeagent.Overview(ctx, nativeRoot())
	if e != nil {
		return "failed", e
	}
	var closeIDs []string
	for _, row := range rows {
		if row.Provider != j.Agent || row.State == "stopped" || row.State == "failed" {
			continue
		}
		if (!previous[row.ID] || !j.ClosePrevious || j.Type == "once") && run.Trigger == "scheduled" && j.Concurrency == "skip_if_same_agent_running" {
			return "skipped", errors.New("another session of this CLI is running")
		}
		if previous[row.ID] && j.ClosePrevious && j.Type != "once" {
			if row.State == "working" || row.Pending > 0 {
				return "skipped", errors.New("previous run is still active")
			}
			closeIDs = append(closeIDs, row.ID)
		}
	}
	for _, id := range closeIDs {
		if err := nativeagent.Send(ctx, nativeRoot(), id, nativeagent.Action{ID: nativeagent.NewID(), Kind: "close"}); err != nil {
			return "failed", err
		}
	}
	s, e := nativeagent.Create(ctx, nativeRoot(), nativeagent.Session{ID: run.Session, Provider: j.Agent, Dir: j.Dir, Name: j.Name})
	if e != nil {
		return "failed", e
	}
	action := nativeagent.Action{ID: run.ID, Kind: "send", Text: text}
	if j.Agent == "shell" {
		action.Kind = "shell-input"
		action.Text = detail
	}
	timer := time.NewTicker(250 * time.Millisecond)
	defer timer.Stop()
	deadline := time.NewTimer(45 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case <-ctx.Done():
			return "failed", ctx.Err()
		case <-deadline.C:
			return "failed", errors.New("CLI did not become ready")
		case <-timer.C:
			e = nativeagent.Send(ctx, nativeRoot(), s.ID, action)
			if e == nil {
				return "prompt_sent", nil
			}
			if e.Error() != "session controller unavailable" && e.Error() != "CLI is not ready" {
				return "failed", e
			}
		}
	}
}
func nativeScheduler(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			var due []string
			var stale []nativeRun
			err := scheduleTx(false, func(d *scheduleData) error {
				for _, r := range d.Runs {
					if r.Status == "created" && now.Sub(time.UnixMilli(r.Started)) > 5*time.Minute {
						stale = append(stale, r)
					}
				}
				for id, j := range d.Jobs {
					if j.Enabled && j.Next > 0 && j.Next <= now.UnixMilli() {
						due = append(due, id)
					}
				}
				return nil
			})
			if err != nil {
				continue
			}
			for _, r := range stale {
				_ = finishNativeRun(r, "failed", errors.New("launch interrupted; inspect the session before retrying"))
			}
			sort.Strings(due)
			for _, id := range due {
				j, r, e := reserveNativeRun(id, "scheduled", now)
				if e == nil {
					go runNativeJob(ctx, j, r)
				}
			}
		}
	}
}
func runNativeJob(ctx context.Context, j nativeJob, r nativeRun) {
	if r.Status != "created" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	status, e := executeNativeJob(ctx, j, r)
	if err := finishNativeRun(r, status, e); err != nil {
		fmt.Fprintln(os.Stderr, "native schedule state:", err)
	}
}
