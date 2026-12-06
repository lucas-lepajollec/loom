package agentengine

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// StartSession runs a session's CLI (or a shell) in its pane.
func (e *Engine) StartSession(id string, shell bool) error {
	rs := e.get(id)
	if rs == nil {
		return errNotFound
	}
	return rs.start(shell)
}

// Rename changes a session's display name.
func (e *Engine) Rename(id, name string) (any, error) {
	rs := e.get(id)
	if rs == nil {
		return nil, errNotFound
	}
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 200 {
		return nil, &apiError{400, "INVALID_INPUT", "name must be 1-200 characters"}
	}
	rs.mu.Lock()
	rs.s.Name, rs.s.NameSource = name, "user"
	rs.mu.Unlock()
	e.publishUpdate(rs)
	s := rs.snapshot()
	return map[string]any{"session": s, "name": name}, nil
}

// Pin keeps a session at the top of the list.
func (e *Engine) Pin(id string, pinned bool) (any, error) {
	rs := e.get(id)
	if rs == nil {
		return nil, errNotFound
	}
	rs.mu.Lock()
	rs.s.Pinned = pinned
	rs.s.PinnedAt = 0
	if pinned {
		rs.s.PinnedAt = time.Now().UnixMilli()
	}
	rs.mu.Unlock()
	e.publishUpdate(rs)
	e.bus.publish("session:orderChanged", map[string]any{"id": id})
	return rs.snapshot(), nil
}

// Toggle switches a per-session option.
func (e *Engine) Toggle(id, field string, enabled bool, threshold int) (any, error) {
	rs := e.get(id)
	if rs == nil {
		return nil, errNotFound
	}
	rs.mu.Lock()
	switch field {
	case "compact":
		rs.s.AutoCompactEnabled = enabled
		if threshold > 0 {
			rs.s.AutoCompactThresh = threshold
		}
	case "clear":
		rs.s.AutoClearEnabled = enabled
		if threshold > 0 {
			rs.s.AutoClearThresh = threshold
		}
	case "resume":
		rs.s.AutoResumeEnabled = enabled
		if !enabled {
			rs.s.AutoResumeAt = nil
		}
	}
	resumeAt := rs.s.AutoResumeAt
	rs.mu.Unlock()
	e.publishUpdate(rs)
	out := map[string]any{"enabled": enabled}
	if field == "resume" {
		out["autoResume"] = map[string]any{"enabled": enabled, "resumeAt": resumeAt}
	}
	return out, nil
}

// Cases lists the folders recently used, as the "cases" the interface
// offers in its folder pickers.
func (e *Engine) Cases() []map[string]any {
	seen := map[string]bool{}
	var out []map[string]any
	for _, s := range e.List() {
		if s.WorkingDir == "" || seen[s.WorkingDir] {
			continue
		}
		seen[s.WorkingDir] = true
		out = append(out, map[string]any{"name": baseName(s.WorkingDir), "path": s.WorkingDir, "location": "local"})
	}
	if d := e.Settings().DefaultDir; d != "" && !seen[d] {
		out = append(out, map[string]any{"name": baseName(d), "path": d, "location": "local"})
	}
	if out == nil {
		out = []map[string]any{}
	}
	return out
}

func baseName(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// ---------- input and waits ----------

var allSignals = map[string]bool{"idle": true, "working": true, "stop": true, "blocked": true, "exit": true}

func (e *Engine) signalsFor(mode string) map[string]bool {
	p := profileFor(mode)
	ok := map[string]bool{"idle": true, "working": true, "exit": true}
	if p != nil && p.Hooks {
		ok["stop"] = true
		ok["blocked"] = true
	}
	if p != nil && (len(p.Dialogs) > 0 || p.ScreenAnswers) {
		ok["blocked"] = true
	}
	if mode == "shell" {
		ok = map[string]bool{"idle": true, "exit": true}
	}
	return ok
}

func parseUntil(raw string, mode string, valid map[string]bool) ([]string, error) {
	explicit := strings.TrimSpace(raw) != "" && raw != "true"
	if !explicit {
		raw = "stop,idle,exit"
	}
	var out []string
	for _, t := range strings.Split(raw, ",") {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if !allSignals[t] {
			return nil, &apiError{400, "INVALID_INPUT", "unknown signal " + t}
		}
		if !valid[t] {
			if explicit {
				return nil, &apiError{400, "INVALID_INPUT", "signal " + t + " is never emitted by mode " + mode}
			}
			continue
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		out = []string{"exit"}
	}
	return out, nil
}

func parseTimeout(raw string, def int) (int, error) {
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, &apiError{400, "INVALID_INPUT", "timeout must be a positive integer"}
	}
	if n < 1000 {
		n = 1000
	}
	if n > 600000 {
		n = 600000
	}
	return n, nil
}

type waitResult struct {
	Signal    *string  `json:"signal"`
	Until     []string `json:"until,omitempty"`
	TimedOut  bool     `json:"timedOut"`
	Immediate bool     `json:"immediate"`
	Ended     bool     `json:"ended"`
	Aborted   bool     `json:"aborted"`
	WaitedMs  int64    `json:"waitedMs"`
	TimeoutMs int      `json:"timeoutMs"`
	Matched   *bool    `json:"matched,omitempty"`
	Match     string   `json:"match,omitempty"`
	Snippet   *string  `json:"snippet,omitempty"`
}

// currentSignal reports a level condition that already holds.
func (rs *runtimeSession) currentSignal(until []string) string {
	rs.mu.Lock()
	running := rs.s.PID != nil
	working := rs.working
	dialog := rs.dialog != ""
	rs.mu.Unlock()
	for _, u := range until {
		switch u {
		case "exit":
			if !running {
				return "exit"
			}
		case "idle":
			if running && !working {
				return "idle"
			}
		case "working":
			if working {
				return "working"
			}
		case "blocked":
			if dialog {
				return "blocked"
			}
		}
	}
	return ""
}

// waitSignal blocks until one of until fires after since (or holds now when
// fresh is false).
func (rs *runtimeSession) waitSignal(r *http.Request, until []string, timeout int, fresh bool, since time.Time) waitResult {
	res := waitResult{Until: until, TimeoutMs: timeout}
	start := time.Now()
	if !fresh {
		if s := rs.currentSignal(until); s != "" {
			res.Signal, res.Immediate = &s, true
			return res
		}
	}
	deadline := time.NewTimer(time.Duration(timeout) * time.Millisecond)
	defer deadline.Stop()
	for {
		rs.mu.Lock()
		ch := rs.changed
		closed := rs.closed
		var hit string
		for _, ev := range rs.signals {
			if ev.at.After(since) {
				for _, u := range until {
					if u == ev.name {
						hit = u
						break
					}
				}
			}
			if hit != "" {
				break
			}
		}
		rs.mu.Unlock()
		if hit != "" {
			res.Signal = &hit
			res.WaitedMs = time.Since(start).Milliseconds()
			return res
		}
		if closed {
			res.Ended = true
			res.WaitedMs = time.Since(start).Milliseconds()
			return res
		}
		select {
		case <-ch:
		case <-deadline.C:
			res.TimedOut = true
			res.WaitedMs = time.Since(start).Milliseconds()
			return res
		case <-r.Context().Done():
			res.Aborted = true
			return res
		}
	}
}

func (e *Engine) handleWait(w http.ResponseWriter, r *http.Request) (any, error) {
	rs := e.get(r.PathValue("id"))
	if rs == nil {
		return nil, errNotFound
	}
	s := rs.snapshot()
	q := r.URL.Query()
	until, err := parseUntil(q.Get("until"), s.Mode, e.signalsFor(s.Mode))
	if err != nil {
		return nil, err
	}
	timeout, err := parseTimeout(q.Get("timeout"), 60000)
	if err != nil {
		return nil, err
	}
	fresh := q.Get("fresh") == "1" || q.Get("fresh") == "true"
	res := rs.waitSignal(r, until, timeout, fresh, time.Now())
	s = rs.snapshot()
	return map[string]any{"sessionId": s.ID, "status": s.Status, "limitPaused": s.AutoResumeAt != nil, "wait": res}, nil
}

func (e *Engine) handleWaitOutput(w http.ResponseWriter, r *http.Request) (any, error) {
	rs := e.get(r.PathValue("id"))
	if rs == nil {
		return nil, errNotFound
	}
	q := r.URL.Query()
	if q.Has("regex") {
		return nil, &apiError{400, "INVALID_INPUT", "regex is not supported: match is literal"}
	}
	match := q.Get("match")
	if n := len([]rune(match)); n < 1 || n > 200 {
		return nil, &apiError{400, "INVALID_INPUT", "match must be 1-200 characters"}
	}
	timeout, err := parseTimeout(q.Get("timeout"), 60000)
	if err != nil {
		return nil, err
	}
	nocase := q.Get("nocase") == "1" || q.Get("nocase") == "true"
	needle := match
	if nocase {
		needle = strings.ToLower(match)
	}
	off := rs.stream.end()
	if q.Get("from") == "buffer" {
		off -= 256 << 10
		if c, err := rs.tmux().capture(context.Background(), rs.snapshot().MuxName, true, 2000); err == nil {
			hay := stripANSI(c.Data)
			if nocase {
				hay = strings.ToLower(hay)
			}
			if i := strings.Index(hay, needle); i >= 0 {
				t := true
				snip := snippet(stripANSI(c.Data), i, len(needle))
				return map[string]any{"sessionId": rs.s.ID, "wait": waitResult{Matched: &t, Match: match, Snippet: &snip, Immediate: true, TimeoutMs: timeout}}, nil
			}
		}
	}
	start := time.Now()
	deadline := time.NewTimer(time.Duration(timeout) * time.Millisecond)
	defer deadline.Stop()
	tick := time.NewTicker(60 * time.Millisecond)
	defer tick.Stop()
	for {
		text := rs.stream.since(off)
		hay := text
		if nocase {
			hay = strings.ToLower(text)
		}
		if i := strings.Index(hay, needle); i >= 0 {
			t := true
			snip := snippet(text, i, len(needle))
			return map[string]any{"sessionId": rs.s.ID, "wait": waitResult{Matched: &t, Match: match, Snippet: &snip, WaitedMs: time.Since(start).Milliseconds(), TimeoutMs: timeout}}, nil
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			f := false
			return map[string]any{"sessionId": rs.s.ID, "wait": waitResult{Matched: &f, Match: match, TimedOut: true, WaitedMs: time.Since(start).Milliseconds(), TimeoutMs: timeout}}, nil
		case <-r.Context().Done():
			return nil, errHandled
		}
	}
}

func snippet(text string, i, n int) string {
	a, b := i-120, i+n+120
	if a < 0 {
		a = 0
	}
	if b > len(text) {
		b = len(text)
	}
	return strings.Join(strings.Fields(text[a:b]), " ")
}

func (e *Engine) handleInput(w http.ResponseWriter, r *http.Request) (any, error) {
	rs := e.get(r.PathValue("id"))
	if rs == nil {
		return nil, errNotFound
	}
	var b struct {
		Input       string `json:"input"`
		UseMux      *bool  `json:"useMux"`
		ClientID    string `json:"clientId"`
		Seq         int64  `json:"seq"`
		Wait        any    `json:"wait"`
		WaitTimeout *int   `json:"waitTimeout"`
	}
	if err := decode(r, &b); err != nil {
		return nil, err
	}
	if len(b.Input) > 1<<20 {
		return nil, &apiError{400, "INVALID_INPUT", "input too large"}
	}
	useMux := b.UseMux == nil || *b.UseMux
	s := rs.snapshot()
	waitRaw := ""
	switch v := b.Wait.(type) {
	case bool:
		if v {
			waitRaw = "true"
		}
	case string:
		waitRaw = v
	}
	var until []string
	timeout := 60000
	if waitRaw != "" {
		var err error
		if until, err = parseUntil(waitRaw, s.Mode, e.signalsFor(s.Mode)); err != nil {
			return nil, err
		}
		if b.WaitTimeout != nil {
			if timeout, err = parseTimeout(strconv.Itoa(*b.WaitTimeout), 60000); err != nil {
				return nil, err
			}
		}
	}
	since := time.Now()
	dup := !rs.shouldApply(b.ClientID, b.Seq)
	delivered := false
	if !dup {
		ok, err := rs.input(b.Input, useMux)
		if err != nil {
			return nil, &apiError{422, "OPERATION_FAILED", err.Error()}
		}
		delivered = ok
		if !ok && b.ClientID != "" {
			rs.mu.Lock()
			if rs.seqs[b.ClientID] == b.Seq {
				rs.seqs[b.ClientID] = b.Seq - 1
			}
			rs.mu.Unlock()
		}
	}
	if waitRaw == "" {
		if !delivered && !dup {
			return map[string]any{"delivered": false, "duplicate": false}, nil
		}
		return map[string]any{}, nil
	}
	out := map[string]any{"delivered": delivered, "duplicate": dup}
	var res waitResult
	switch {
	case !delivered && !dup:
		res = waitResult{Until: until, Ended: true, TimeoutMs: timeout}
	case dup:
		res = rs.waitSignal(r, until, timeout, false, since)
	default:
		res = rs.waitSignal(r, until, timeout, true, since)
	}
	s = rs.snapshot()
	out["wait"], out["status"], out["limitPaused"] = res, s.Status, s.AutoResumeAt != nil
	return out, nil
}

// ---------- cron routes ----------

func (e *Engine) cronRoutes(h func(string, func(http.ResponseWriter, *http.Request) (any, error))) {
	h("GET /api/v1/cron/jobs", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.cron.list(), nil })
	h("POST /api/v1/cron/jobs", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var j CronJob
		if err := decode(r, &j); err != nil {
			return nil, err
		}
		job, err := e.cron.create(&j)
		if err != nil {
			return nil, err
		}
		return map[string]any{"job": job}, nil
	})
	h("GET /api/v1/cron/jobs/{jid}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		j, ok := e.cron.get(r.PathValue("jid"))
		if !ok {
			return nil, errNotFound
		}
		return j, nil
	})
	h("PUT /api/v1/cron/jobs/{jid}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		raw := map[string]any{}
		if err := decode(r, &raw); err != nil {
			return nil, err
		}
		job, err := e.cron.update(r.PathValue("jid"), func(j *CronJob) { mergeJob(j, raw) })
		if err != nil {
			return nil, err
		}
		return map[string]any{"job": job}, nil
	})
	h("PUT /api/v1/cron/jobs/{jid}/enabled", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var b struct {
			Enabled bool `json:"enabled"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		job, err := e.cron.update(r.PathValue("jid"), func(j *CronJob) { j.Enabled = b.Enabled; j.LastDueKey = nil })
		if err != nil {
			return nil, err
		}
		return map[string]any{"job": job}, nil
	})
	h("DELETE /api/v1/cron/jobs/{jid}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]any{}, e.cron.remove(r.PathValue("jid"))
	})
	h("POST /api/v1/cron/jobs/{jid}/run", func(w http.ResponseWriter, r *http.Request) (any, error) {
		j, ok := e.cron.get(r.PathValue("jid"))
		if !ok {
			return nil, errNotFound
		}
		run, active := e.cron.fire(j, "manual_run_now")
		return map[string]any{"run": run, "activeAgents": active}, nil
	})
	h("GET /api/v1/cron/jobs/{jid}/runs", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return e.cron.runsOf(r.PathValue("jid")), nil
	})
	h("GET /api/v1/cron/runs", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.cron.runsOf(""), nil })
}

// mergeJob applies a partial job definition.
func mergeJob(j *CronJob, raw map[string]any) {
	str := func(k string, dst *string) {
		if v, ok := raw[k].(string); ok {
			*dst = v
		}
	}
	str("name", &j.Name)
	str("agentType", &j.AgentType)
	str("workingDir", &j.WorkingDir)
	str("launchCommand", &j.LaunchCommand)
	str("promptMode", &j.PromptMode)
	str("promptText", &j.PromptText)
	str("promptFilePath", &j.PromptFilePath)
	str("inputMode", &j.InputMode)
	str("scheduleType", &j.ScheduleType)
	str("dailyTime", &j.DailyTime)
	str("weeklyTime", &j.WeeklyTime)
	str("concurrencyPolicy", &j.ConcurrencyPolicy)
	str("notes", &j.Notes)
	if v, ok := raw["enabled"].(bool); ok {
		j.Enabled = v
	}
	if v, ok := raw["autoClosePreviousSession"].(bool); ok {
		j.AutoClosePreviousSession = &v
	}
	if v, ok := raw["runAt"].(float64); ok {
		n := int64(v)
		j.RunAt = &n
		j.CompletedOnce = false
	}
	if v, ok := raw["intervalMinutes"].(float64); ok {
		n := int(v)
		j.IntervalMinutes = &n
	}
	if v, ok := raw["weeklyDays"].([]any); ok {
		j.WeeklyDays = nil
		for _, d := range v {
			if f, ok := d.(float64); ok {
				j.WeeklyDays = append(j.WeeklyDays, int(f))
			}
		}
	}
	j.LastDueKey = nil
}
