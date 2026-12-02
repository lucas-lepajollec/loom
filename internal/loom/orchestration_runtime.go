package loom

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/nativeagent"
	"github.com/lucas-lepajollec/loom/internal/loom/policy"
)

func nativeSessionInfo(s nativeagent.Session) codemanSessionInfo {
	return codemanSessionInfo{ID: s.ID, Name: s.Name, Mode: s.Provider, WorkingDir: s.Dir, CreatedAt: s.Created}
}

// Select the session owner once. A temporary outage must never create a second
// worker on another backend for an already registered parent.
func orchestrationNative(id string) bool {
	if node, ok := orchGetNode(id); ok && node.Runtime != "" {
		return node.Runtime == "loom"
	}
	if id != "" {
		_, err := nativeagent.Read(nativeRoot(), id)
		return err == nil
	}
	return savedCodemanConfig() == nil
}

func orchestrationSessions(ctx context.Context) ([]codemanSessionInfo, bool) {
	sampled := time.Now().Unix()
	var list []codemanSessionInfo
	observed := map[string]bool{}
	if savedCodemanConfig() != nil {
		if legacy, err := codemanListSessions(ctx); err == nil {
			list = legacy
			observed["codeman"] = true
		}
	}
	rows, err := nativeagent.Overview(ctx, nativeRoot())
	if err == nil && ctx.Err() == nil {
		observed["loom"] = true
		for _, row := range rows {
			if row.Archive || row.State == "stopped" {
				continue
			}
			info := nativeSessionInfo(row.Session)
			info.Status = row.State
			info.IsWorking = row.State == "working"
			info.LastActivityAt = row.Updated
			list = append(list, info)
		}
	}
	if len(observed) == 0 {
		return nil, false
	}
	live := map[string]bool{}
	for _, s := range list {
		live[s.ID] = true
	}
	for id, n := range orchAllNodes() {
		owner := n.Runtime
		if owner == "" {
			owner = "codeman"
		}
		if !observed[owner] {
			live[id] = true
		}
	}
	orchSyncWithLive(live, sampled)
	return list, true
}

func startNativeSubagent(ctx context.Context, id string, args subagentSpawnArgs, req codemanCreateSessionReq) error {
	_, err := nativeagent.Create(ctx, nativeRoot(), nativeagent.Session{ID: id, Provider: req.Mode, Dir: req.WorkingDir, Name: req.Name, Model: args.Model, Effort: args.Effort})
	return err
}

func authorizeNativeSubagent(ctx context.Context, dir, cli string) error {
	return workspaceSessions.authorizePolicy(ctx, policy.Input{Subject: "codeman.session", MachineID: "local", Workdir: dir, Command: cli, Fallback: policy.Allow}, false)
}

func orchestrationAction(ctx context.Context, id, kind string) error {
	if orchestrationNative(id) {
		if kind == "close" {
			s, err := nativeagent.Current(ctx, nativeRoot(), id)
			if err != nil {
				return err
			}
			if s.State == "stopped" {
				return nil
			}
		}
		return nativeagent.Send(ctx, nativeRoot(), id, nativeagent.Action{ID: nativeagent.NewID(), Kind: kind})
	}
	if kind == "interrupt" {
		return codemanInterruptSession(ctx, id)
	}
	return codemanDeleteSession(ctx, id, true)
}

func orchestrationWait(ctx context.Context, id, cli string, timeout int) (*codemanWaitResponse, error) {
	if !orchestrationNative(id) {
		return codemanWaitSession(ctx, id, codemanWaitSignals(cli), timeout, false)
	}
	timeout = min(max(timeout, 1), 600000)
	timer := time.NewTimer(time.Duration(timeout) * time.Millisecond)
	defer timer.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var result codemanWaitResponse
	for {
		current, err := nativeagent.Current(ctx, nativeRoot(), id)
		if err != nil {
			return nil, err
		}
		result.Status = current.State
		switch {
		case current.Pending > 0:
			result.Wait.Signal = "blocked"
		case current.State == "ready":
			result.Wait.Signal = "idle"
		case current.State == "failed" || current.State == "stopped":
			result.Wait.Signal = "exit"
			result.Wait.Ended = true
		case current.State == "terminal":
			result.Wait.Signal = "terminal"
		}
		if result.Wait.Signal != "" {
			return &result, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			result.Wait.TimedOut = true
			return &result, nil
		case <-tick.C:
		}
	}
}

func orchestrationSend(ctx context.Context, id, text string, wait bool, timeout int) (*codemanWaitResponse, error) {
	if !orchestrationNative(id) {
		return codemanSendPrompt(ctx, id, text, wait, timeout)
	}
	err := nativeagent.Send(ctx, nativeRoot(), id, nativeagent.Action{ID: nativeagent.NewID(), Kind: "send", Text: text})
	if err != nil {
		return nil, err
	}
	if wait {
		return orchestrationWait(ctx, id, "", timeout)
	}
	return &codemanWaitResponse{Status: "working", Delivered: ptr(true)}, nil
}

// Keep MCP reads bounded and join deltas by upstream item. An empty last
// answer during a running turn must not leak the preceding turn's response.
func nativeWorkerTranscript(ctx context.Context, id string, limit int) ([]codemanTranscriptMsg, string, error) {
	if limit <= 0 || limit > 120 {
		limit = 40
	}
	var messages []codemanTranscriptMsg
	var last string
	items := map[string]int{}
	trim := func(s string) string {
		if len(s) <= 16000 {
			return s
		}
		return strings.ToValidUTF8(s[:16000], "") + "…"
	}
	appendMsg := func(m codemanTranscriptMsg) {
		if len(messages) == limit {
			messages = messages[1:]
			for k, index := range items {
				if index == 0 {
					delete(items, k)
				} else {
					items[k] = index - 1
				}
			}
		}
		messages = append(messages, m)
	}
	err := nativeagent.VisitEvents(ctx, nativeRoot(), id, func(e nativeagent.Event) {
		switch e.Kind {
		case "user":
			clear(items)
			last = ""
			appendMsg(codemanTranscriptMsg{Role: "user", Kind: "prompt", Text: trim(e.Text)})
		case "assistant":
			last = trim(e.Text)
			appendMsg(codemanTranscriptMsg{Role: "assistant", Kind: "response", Text: last})
		case "replace", "delta":
			i, ok := items[e.Key]
			if !ok {
				appendMsg(codemanTranscriptMsg{Role: "assistant", Kind: "response"})
				i = len(messages) - 1
				items[e.Key] = i
			}
			value := e.Text
			if e.Kind == "delta" {
				value = messages[i].Text + value
			}
			last = trim(value)
			messages[i].Text = last
		case "tool", "diff", "plan", "error":
			appendMsg(codemanTranscriptMsg{Kind: e.Kind, Label: e.Title, Text: trim(e.Text)})
		}
	})
	return messages, last, err
}

func nativeInitialSend(ctx context.Context, id, text string) error {
	ready, err := orchestrationWait(ctx, id, "", 25000)
	if err != nil {
		return err
	}
	if ready.Wait.Signal != "idle" {
		return errors.New("native worker did not become ready")
	}
	_, err = orchestrationSend(ctx, id, text, false, 0)
	return err
}
