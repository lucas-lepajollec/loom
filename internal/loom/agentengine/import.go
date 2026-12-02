package agentengine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ImportReport says what an import from Codeman brought over.
type ImportReport struct {
	Sessions int      `json:"sessions"`
	Live     int      `json:"live"`
	Cron     int      `json:"cron"`
	Settings []string `json:"settings"`
	Skipped  []string `json:"skipped,omitempty"`
}

type codemanSessionState struct {
	ID                 string        `json:"id"`
	Mode               string        `json:"mode"`
	Name               string        `json:"name"`
	NameSource         string        `json:"nameSource"`
	WorkingDir         string        `json:"workingDir"`
	CreatedAt          int64         `json:"createdAt"`
	LastActivityAt     int64         `json:"lastActivityAt"`
	ClaudeSessionChain []string      `json:"claudeSessionChain"`
	ClaudeSessionID    string        `json:"claudeSessionId"`
	DisplayModel       *DisplayModel `json:"displayModel"`
	CLIVersion         string        `json:"cliVersion"`
	TotalCost          float64       `json:"totalCost"`
	InputTokens        int64         `json:"inputTokens"`
	OutputTokens       int64         `json:"outputTokens"`
	ContextWindowSize  int64         `json:"contextWindowSize"`
	AutoCompact        bool          `json:"autoCompactEnabled"`
	AutoClear          bool          `json:"autoClearEnabled"`
	AutoResume         bool          `json:"autoResumeEnabled"`
	Pinned             bool          `json:"pinned"`
	PinnedAt           int64         `json:"pinnedAt"`
	ParentSessionID    string        `json:"parentSessionId"`
	LastSubmitAt       int64         `json:"lastSubmitAt"`
	ResumeConversation string        `json:"resumeConversationId"`
	CodexThreadID      string        `json:"codexThreadId"`
}

// ImportCodeman copies Codeman's sessions, schedules and defaults from its
// data folder. Live tmux panes are adopted where they run (same session ids,
// nothing restarted); an import repeated later only adds what is new.
func (e *Engine) ImportCodeman(dir string) (ImportReport, error) {
	return e.importCodeman(dir, "codeman")
}

func (e *Engine) importCodeman(dir, socket string) (ImportReport, error) {
	rep := ImportReport{Settings: []string{}}
	b, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		return rep, errors.New("no Codeman state found in " + dir)
	}
	var st struct {
		Sessions     map[string]json.RawMessage `json:"sessions"`
		SessionOrder []string                   `json:"sessionOrder"`
		CronJobs     json.RawMessage            `json:"cronJobs"`
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return rep, errors.New("Codeman state is unreadable")
	}
	muxNames := map[string]string{}
	if mb, err := os.ReadFile(filepath.Join(dir, "mux-sessions.json")); err == nil {
		var list []struct {
			SessionID string `json:"sessionId"`
			MuxName   string `json:"muxName"`
		}
		if json.Unmarshal(mb, &list) == nil {
			for _, m := range list {
				muxNames[m.SessionID] = m.MuxName
			}
		}
	}
	order := st.SessionOrder
	for id := range st.Sessions {
		if !contains(order, id) {
			order = append(order, id)
		}
	}
	t := e.tmuxFor(socket)
	for _, id := range order {
		raw, ok := st.Sessions[id]
		if !ok {
			continue
		}
		var cs codemanSessionState
		if json.Unmarshal(raw, &cs) != nil || cs.ID == "" {
			continue
		}
		if e.get(cs.ID) != nil {
			continue
		}
		if profileFor(cs.Mode) == nil {
			rep.Skipped = append(rep.Skipped, cs.ID+" ("+cs.Mode+")")
			continue
		}
		mux := muxNames[cs.ID]
		if mux == "" && len(cs.ID) >= 8 {
			mux = "codeman-" + cs.ID[:8]
		}
		s := &Session{
			ID: cs.ID, Mode: cs.Mode, Name: cs.Name, NameSource: cs.NameSource, WorkingDir: cs.WorkingDir,
			CreatedAt: cs.CreatedAt, LastActivityAt: cs.LastActivityAt, Status: "stopped", Engine: "loom",
			Socket: socket, MuxName: mux, Adopted: "codeman", DisplayModel: cs.DisplayModel, CLIVersion: cs.CLIVersion,
			TotalCost: cs.TotalCost, InputTokens: cs.InputTokens, OutputTokens: cs.OutputTokens, ContextWindowSize: cs.ContextWindowSize,
			AutoCompactEnabled: cs.AutoCompact, AutoClearEnabled: cs.AutoClear, AutoResumeEnabled: cs.AutoResume,
			Pinned: cs.Pinned, PinnedAt: cs.PinnedAt, ParentSessionID: cs.ParentSessionID, LastSubmitAt: cs.LastSubmitAt,
		}
		if s.CreatedAt == 0 {
			s.CreatedAt = time.Now().UnixMilli()
		}
		if s.Name == "" {
			s.Name = filepath.Base(s.WorkingDir)
		}
		switch cs.Mode {
		case "claude":
			s.ClaudeSessionID = cs.ClaudeSessionID
			if n := len(cs.ClaudeSessionChain); n > 0 {
				s.ClaudeSessionID = cs.ClaudeSessionChain[n-1]
			}
			if s.ClaudeSessionID == "" {
				s.ClaudeSessionID = cs.ID
			}
		case "codex":
			s.ResumeSessionID = cs.CodexThreadID
		case "antigravity":
			s.ResumeSessionID = cs.ResumeConversation
		}
		s.Launch = LaunchOptions{SessionID: s.ID, ResumeID: resumeIDOf(s)}
		rs := newRuntimeSession(e, s)
		rs.startAt = time.UnixMilli(s.CreatedAt)
		live := false
		if mux != "" && t.hasSession(mux) {
			if p, err := t.pane(mux); err == nil && !p.Dead && p.PID > 0 {
				pid := p.PID
				s.PID, s.Status, s.PaneCwd = &pid, "idle", p.Cwd
				live = true
			}
		}
		e.mu.Lock()
		e.sessions[s.ID] = rs
		e.order = append(e.order, s.ID)
		e.mu.Unlock()
		if live {
			rs.attach()
			rep.Live++
		}
		rep.Sessions++
		e.bus.publish("session:created", rs.snapshot())
	}
	// Schedules keep their definition and state; they run in Loom once
	// Codeman is stopped.
	var jobs []*CronJob
	if len(st.CronJobs) > 0 {
		if st.CronJobs[0] == '[' {
			_ = json.Unmarshal(st.CronJobs, &jobs)
		} else {
			var m map[string]*CronJob
			if json.Unmarshal(st.CronJobs, &m) == nil {
				for _, j := range m {
					jobs = append(jobs, j)
				}
			}
		}
	}
	for _, j := range jobs {
		if j == nil || j.ID == "" {
			continue
		}
		if _, exists := e.cron.get(j.ID); exists {
			continue
		}
		j.Source = "codeman"
		j.LastDueKey = nil
		if j.Enabled {
			j.NextRunAt = nextRun(j, time.Now())
		}
		e.cron.mu.Lock()
		e.cron.jobs[j.ID] = j
		e.cron.mu.Unlock()
		rep.Cron++
	}
	if sb, err := os.ReadFile(filepath.Join(dir, "settings.json")); err == nil {
		var cs map[string]any
		if json.Unmarshal(sb, &cs) == nil {
			patch := map[string]any{}
			for _, k := range []string{"claudeMode", "codexDangerouslyBypassApprovals", "runMode", "autoNameSessions", "lastUsedCase", "defaultWorkingDir"} {
				if v, ok := cs[k]; ok && v != nil {
					if s, isStr := v.(string); isStr && strings.TrimSpace(s) == "" {
						continue
					}
					patch[k] = v
					rep.Settings = append(rep.Settings, k)
				}
			}
			if len(patch) > 0 {
				if _, err := e.PatchSettings(patch); err != nil {
					return rep, err
				}
			}
		}
	}
	e.markDirty()
	e.bus.publish("session:orderChanged", map[string]any{})
	return rep, nil
}
