package agentengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CronJob is a scheduled launch: a session of one CLI in one folder, given a
// prompt, once or on a schedule.
type CronJob struct {
	ID                       string  `json:"id"`
	Name                     string  `json:"name"`
	AgentType                string  `json:"agentType"`
	WorkingDir               string  `json:"workingDir"`
	LaunchCommand            string  `json:"launchCommand,omitempty"`
	PromptMode               string  `json:"promptMode"`
	PromptText               string  `json:"promptText,omitempty"`
	PromptFilePath           string  `json:"promptFilePath,omitempty"`
	InputMode                string  `json:"inputMode"`
	ScheduleType             string  `json:"scheduleType"`
	RunAt                    *int64  `json:"runAt,omitempty"`
	IntervalMinutes          *int    `json:"intervalMinutes,omitempty"`
	DailyTime                string  `json:"dailyTime,omitempty"`
	WeeklyDays               []int   `json:"weeklyDays,omitempty"`
	WeeklyTime               string  `json:"weeklyTime,omitempty"`
	Enabled                  bool    `json:"enabled"`
	ConcurrencyPolicy        string  `json:"concurrencyPolicy"`
	AutoClosePreviousSession *bool   `json:"autoClosePreviousSession,omitempty"`
	Notes                    string  `json:"notes,omitempty"`
	CreatedAt                int64   `json:"createdAt"`
	UpdatedAt                int64   `json:"updatedAt"`
	LastRunAt                *int64  `json:"lastRunAt"`
	NextRunAt                *int64  `json:"nextRunAt"`
	LastStatus               *string `json:"lastStatus"`
	LastDueKey               *string `json:"lastDueKey"`
	CompletedOnce            bool    `json:"completedOnce,omitempty"`
	LastSessionID            string  `json:"lastSessionId,omitempty"`
	Source                   string  `json:"source,omitempty"`
}

// CronRun is one launch of a job.
type CronRun struct {
	ID           string  `json:"id"`
	CronJobID    string  `json:"cronJobId"`
	SessionID    *string `json:"sessionId"`
	SessionName  *string `json:"sessionName"`
	StartedAt    int64   `json:"startedAt"`
	FinishedAt   *int64  `json:"finishedAt"`
	Status       string  `json:"status"`
	ErrorMessage string  `json:"errorMessage,omitempty"`
	TriggerType  string  `json:"triggerType"`
}

type cronState struct {
	e    *Engine
	mu   sync.Mutex
	jobs map[string]*CronJob
	runs []*CronRun
}

func newCronState(e *Engine) *cronState { return &cronState{e: e, jobs: map[string]*CronJob{}} }

func (c *cronState) restore(jobs []*CronJob, runs []*CronRun) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, j := range jobs {
		if j != nil && j.ID != "" {
			c.jobs[j.ID] = j
		}
	}
	c.runs = runs
}

func (c *cronState) snapshot() ([]*CronJob, []*CronRun) {
	c.mu.Lock()
	defer c.mu.Unlock()
	jobs := make([]*CronJob, 0, len(c.jobs))
	for _, j := range c.jobs {
		cp := *j
		jobs = append(jobs, &cp)
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].CreatedAt < jobs[j].CreatedAt })
	runs := make([]*CronRun, len(c.runs))
	for i, r := range c.runs {
		cp := *r
		runs[i] = &cp
	}
	return jobs, runs
}

func (c *cronState) list() []*CronJob { j, _ := c.snapshot(); return j }

func (c *cronState) get(id string) (*CronJob, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	j := c.jobs[id]
	if j == nil {
		return nil, false
	}
	cp := *j
	return &cp, true
}

func (c *cronState) runsOf(id string) []*CronRun {
	_, runs := c.snapshot()
	out := []*CronRun{}
	for i := len(runs) - 1; i >= 0; i-- {
		if id == "" || runs[i].CronJobID == id {
			out = append(out, runs[i])
		}
	}
	return out
}

func validateJob(j *CronJob) error {
	j.Name = strings.TrimSpace(j.Name)
	if j.Name == "" || len(j.Name) > 200 {
		return errors.New("name must be 1-200 characters")
	}
	if profileFor(j.AgentType) == nil {
		return fmt.Errorf("unknown agent type %q", j.AgentType)
	}
	dir, err := cleanDir(j.WorkingDir)
	if err != nil {
		return err
	}
	j.WorkingDir = dir
	if j.PromptMode == "" {
		j.PromptMode = "inline_text"
	}
	switch j.PromptMode {
	case "inline_text":
		if strings.TrimSpace(j.PromptText) == "" && !(j.AgentType == "shell" && j.LaunchCommand != "") {
			return errors.New("promptText is required")
		}
	case "prompt_file_path":
		if !filepath.IsAbs(j.PromptFilePath) || !strings.HasPrefix(filepath.Clean(j.PromptFilePath), j.WorkingDir+string(filepath.Separator)) {
			return errors.New("promptFilePath must be an absolute path inside workingDir")
		}
	default:
		return errors.New("promptMode must be inline_text or prompt_file_path")
	}
	if j.InputMode == "" {
		j.InputMode = "paste"
	}
	if j.ConcurrencyPolicy == "" {
		j.ConcurrencyPolicy = "warn_only"
	}
	switch j.ScheduleType {
	case "once":
		if j.RunAt == nil || *j.RunAt <= 0 {
			return errors.New("runAt is required")
		}
	case "interval":
		if j.IntervalMinutes == nil || *j.IntervalMinutes < 1 || *j.IntervalMinutes > 525600 {
			return errors.New("intervalMinutes must be 1-525600")
		}
	case "daily":
		if _, _, ok := hhmm(j.DailyTime); !ok {
			return errors.New("dailyTime must be HH:MM")
		}
	case "weekly":
		if _, _, ok := hhmm(j.WeeklyTime); !ok || len(j.WeeklyDays) == 0 {
			return errors.New("weeklyDays and weeklyTime are required")
		}
		for _, d := range j.WeeklyDays {
			if d < 0 || d > 6 {
				return errors.New("weeklyDays are 0-6")
			}
		}
	default:
		return errors.New("scheduleType must be once, interval, daily or weekly")
	}
	return nil
}

func hhmm(s string) (int, int, bool) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return 0, 0, false
	}
	hi, e1 := strconv.Atoi(h)
	mi, e2 := strconv.Atoi(m)
	if e1 != nil || e2 != nil || hi < 0 || hi > 23 || mi < 0 || mi > 59 {
		return 0, 0, false
	}
	return hi, mi, true
}

// nextRun computes when a job fires next after t, or nil.
func nextRun(j *CronJob, t time.Time) *int64 {
	var at time.Time
	switch j.ScheduleType {
	case "once":
		if j.CompletedOnce || j.RunAt == nil {
			return nil
		}
		v := *j.RunAt
		return &v
	case "interval":
		base := t
		if j.LastRunAt != nil {
			base = time.UnixMilli(*j.LastRunAt)
		} else {
			base = time.UnixMilli(j.UpdatedAt)
		}
		at = base.Add(time.Duration(*j.IntervalMinutes) * time.Minute)
		if at.Before(t) {
			at = t
		}
	case "daily":
		h, m, _ := hhmm(j.DailyTime)
		at = time.Date(t.Year(), t.Month(), t.Day(), h, m, 0, 0, time.Local)
		if !at.After(t) {
			at = at.AddDate(0, 0, 1)
		}
	case "weekly":
		h, m, _ := hhmm(j.WeeklyTime)
		for d := 0; d < 8; d++ {
			c := time.Date(t.Year(), t.Month(), t.Day()+d, h, m, 0, 0, time.Local)
			if !c.After(t) {
				continue
			}
			for _, wd := range j.WeeklyDays {
				if int(c.Weekday()) == wd {
					at = c
					break
				}
			}
			if !at.IsZero() {
				break
			}
		}
	}
	if at.IsZero() {
		return nil
	}
	v := at.UnixMilli()
	return &v
}

func (c *cronState) create(j *CronJob) (*CronJob, error) {
	if err := validateJob(j); err != nil {
		return nil, &apiError{400, "INVALID_INPUT", err.Error()}
	}
	now := time.Now()
	j.ID = newUUID()
	j.CreatedAt, j.UpdatedAt = now.UnixMilli(), now.UnixMilli()
	j.NextRunAt = nil
	if j.Enabled {
		j.NextRunAt = nextRun(j, now)
	}
	c.mu.Lock()
	c.jobs[j.ID] = j
	cp := *j
	c.mu.Unlock()
	c.e.markDirty()
	c.e.bus.publish("cron:jobCreated", map[string]any{"job": cp})
	return &cp, nil
}

func (c *cronState) update(id string, patch func(*CronJob)) (*CronJob, error) {
	c.mu.Lock()
	j := c.jobs[id]
	if j == nil {
		c.mu.Unlock()
		return nil, errNotFound
	}
	next := *j
	c.mu.Unlock()
	patch(&next)
	if err := validateJob(&next); err != nil {
		return nil, &apiError{400, "INVALID_INPUT", err.Error()}
	}
	now := time.Now()
	next.UpdatedAt = now.UnixMilli()
	next.NextRunAt = nil
	if next.Enabled {
		next.NextRunAt = nextRun(&next, now)
	}
	c.mu.Lock()
	c.jobs[id] = &next
	c.mu.Unlock()
	c.e.markDirty()
	c.e.bus.publish("cron:jobUpdated", map[string]any{"job": next})
	return &next, nil
}

func (c *cronState) remove(id string) error {
	c.mu.Lock()
	_, ok := c.jobs[id]
	delete(c.jobs, id)
	c.mu.Unlock()
	if !ok {
		return errNotFound
	}
	c.e.markDirty()
	c.e.bus.publish("cron:jobDeleted", map[string]any{"id": id})
	return nil
}

func (c *cronState) loop() {
	defer c.e.wg.Done()
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-c.e.stop:
			return
		case <-t.C:
		}
		now := time.Now()
		var due []*CronJob
		c.mu.Lock()
		for _, j := range c.jobs {
			if !j.Enabled || j.NextRunAt == nil || *j.NextRunAt > now.UnixMilli() {
				continue
			}
			key := strconv.FormatInt(*j.NextRunAt, 10)
			if j.LastDueKey != nil && *j.LastDueKey == key {
				continue
			}
			j.LastDueKey = &key
			cp := *j
			due = append(due, &cp)
		}
		c.mu.Unlock()
		for _, j := range due {
			go c.fire(j, "scheduled")
		}
	}
}

// fire launches one run of a job.
func (c *cronState) fire(j *CronJob, trigger string) (*CronRun, int) {
	now := time.Now()
	run := &CronRun{ID: newUUID(), CronJobID: j.ID, StartedAt: now.UnixMilli(), Status: "created", TriggerType: trigger}
	active := 0
	for _, s := range c.e.List() {
		if s.Mode == j.AgentType && s.PID != nil && s.Adopted == "" {
			active++
		}
	}
	finishJob := func(status string) {
		c.mu.Lock()
		if cur := c.jobs[j.ID]; cur != nil {
			t := now.UnixMilli()
			cur.LastRunAt = &t
			st := status
			cur.LastStatus = &st
			if cur.ScheduleType == "once" && trigger == "scheduled" {
				cur.CompletedOnce = true
				cur.Enabled = false
			}
			if run.SessionID != nil {
				cur.LastSessionID = *run.SessionID
			}
			cur.NextRunAt = nil
			if cur.Enabled {
				cur.NextRunAt = nextRun(cur, time.Now())
			}
			cp := *cur
			c.mu.Unlock()
			c.e.bus.publish("cron:jobUpdated", map[string]any{"job": cp})
		} else {
			c.mu.Unlock()
		}
		c.e.markDirty()
	}
	c.addRun(run)
	if trigger == "scheduled" && j.ConcurrencyPolicy == "skip_if_same_agent_running" && active > 0 {
		c.setRun(run, "skipped", "an agent of the same type is running")
		finishJob("skipped")
		return run, active
	}
	auto := j.AutoClosePreviousSession == nil || *j.AutoClosePreviousSession
	if auto && j.ScheduleType != "once" && j.LastSessionID != "" {
		_ = c.e.Delete(j.LastSessionID, true)
	}
	s, err := c.e.Create(CreateOptions{WorkingDir: j.WorkingDir, Mode: j.AgentType, Name: j.Name})
	if err != nil {
		c.setRun(run, "failed", err.Error())
		finishJob("failed")
		return run, active
	}
	sid, sname := s.ID, s.Name
	c.mu.Lock()
	run.SessionID, run.SessionName = &sid, &sname
	c.mu.Unlock()
	if err := c.e.StartSession(s.ID, j.AgentType == "shell"); err != nil {
		c.setRun(run, "failed", err.Error())
		finishJob("failed")
		return run, active
	}
	c.setRun(run, "session_started", "")
	finishJob("session_started")
	go func() {
		prompt := j.PromptText
		if j.PromptMode == "prompt_file_path" {
			b, err := os.ReadFile(j.PromptFilePath)
			if err != nil || len(b) > 1<<20 {
				c.setRun(run, "failed", "could not read the prompt file")
				return
			}
			prompt = string(b)
		}
		if j.AgentType == "shell" && j.LaunchCommand != "" {
			prompt = j.LaunchCommand
		}
		if !c.e.waitReady(sid, 90*time.Second) {
			c.setRun(run, "failed", "the session did not become ready")
			return
		}
		rs := c.e.get(sid)
		if rs == nil {
			return
		}
		text := strings.TrimSpace(prompt)
		if j.InputMode != "typed" {
			text = strings.ReplaceAll(text, "\r\n", "\n")
		} else {
			text = strings.Join(strings.Fields(text), " ")
		}
		if ok, err := rs.input(text+"\r", true); err != nil || !ok {
			c.setRun(run, "failed", "the prompt was not delivered")
			return
		}
		c.setRun(run, "prompt_sent", "")
		c.mu.Lock()
		if cur := c.jobs[j.ID]; cur != nil {
			st := "prompt_sent"
			cur.LastStatus = &st
		}
		c.mu.Unlock()
		c.e.markDirty()
	}()
	return run, active
}

func (c *cronState) addRun(r *CronRun) {
	c.mu.Lock()
	c.runs = append(c.runs, r)
	if len(c.runs) > 500 {
		c.runs = c.runs[len(c.runs)-500:]
	}
	cp := *r
	c.mu.Unlock()
	c.e.bus.publish("cron:runCreated", map[string]any{"run": cp})
}

func (c *cronState) setRun(r *CronRun, status, msg string) {
	c.mu.Lock()
	r.Status = status
	r.ErrorMessage = msg
	if status != "created" && status != "session_started" {
		t := time.Now().UnixMilli()
		r.FinishedAt = &t
	}
	cp := *r
	c.mu.Unlock()
	c.e.markDirty()
	c.e.bus.publish("cron:runUpdated", map[string]any{"run": cp})
}

// waitReady waits until a freshly started CLI shows its composer.
func (e *Engine) waitReady(id string, max time.Duration) bool {
	deadline := time.Now().Add(max)
	stable := 0
	for time.Now().Before(deadline) {
		rs := e.get(id)
		if rs == nil {
			return false
		}
		rs.mu.Lock()
		running, name, mode := rs.s.PID != nil, rs.s.MuxName, rs.s.Mode
		rs.mu.Unlock()
		if running {
			p := profileFor(mode)
			text, err := rs.tmux().captureText(name)
			if err == nil {
				tail := bottom(text, 14)
				busy := p != nil && p.WorkingLine != nil && p.WorkingLine.MatchString(tail)
				dialog := strings.Contains(tail, "trust this folder") || strings.Contains(tail, "Do you trust")
				ready := strings.TrimSpace(tail) != "" && !busy && !dialog
				if p != nil && p.PromptMarker != nil {
					ready = ready && p.PromptMarker.MatchString(tail)
				}
				if ready {
					stable++
					if stable >= 2 {
						return true
					}
				} else {
					stable = 0
				}
			}
		}
		time.Sleep(700 * time.Millisecond)
	}
	return false
}
