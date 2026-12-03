package agentengine

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// enrichScreenRequest completes a dialog read off the screen with what the
// CLI wrote in its own files: every part of a Codex question, the plan a
// Codex session asks to implement.
func (e *Engine) enrichScreenRequest(rs *runtimeSession, p *Profile, it *Approval) {
	if p.ID != "codex" || (it.Kind != "question" && it.Kind != "plan") {
		return
	}
	s := rs.snapshot()
	if s.TranscriptPath == "" {
		return
	}
	switch it.Kind {
	case "question":
		if qs := codexPendingQuestions(s.TranscriptPath); len(qs) > 0 {
			it.Questions = qs
			it.Message = qs[0].Question
		}
	case "plan":
		if blocks, err := readTranscript(s.TranscriptPath, newCodexParser); err == nil {
			for i := len(blocks) - 1; i >= 0; i-- {
				if blocks[i].Kind == "plan" {
					it.Plan = blocks[i].Text
					break
				}
				if blocks[i].Kind == "prompt" {
					break
				}
			}
		}
	}
}

// codexPendingQuestions returns the questions of the last request_user_input
// call of a rollout that has no answer yet.
func codexPendingQuestions(path string) []Question {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	const window = 512 << 10
	off := st.Size() - window
	if off < 0 {
		off = 0
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil
	}
	data, _ := io.ReadAll(f)
	var pending []Question
	callID := ""
	for _, line := range bytes.Split(data, []byte("\n")) {
		if !bytes.Contains(line, []byte("request_user_input")) && (callID == "" || !bytes.Contains(line, []byte(callID))) {
			continue
		}
		var e struct {
			Type    string `json:"type"`
			Payload struct {
				Type      string `json:"type"`
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
				CallID    string `json:"call_id"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &e) != nil || e.Type != "response_item" {
			continue
		}
		switch e.Payload.Type {
		case "function_call":
			if e.Payload.Name == "request_user_input" {
				pending, callID = questionsFrom([]byte(e.Payload.Arguments)), e.Payload.CallID
			}
		case "function_call_output":
			if callID != "" && e.Payload.CallID == callID {
				pending, callID = nil, ""
			}
		}
	}
	return pending
}

// ---------- Antigravity plan review ----------

// raiseArtifactReview turns Antigravity's "N artifact · /artifact to review"
// into a plan card: the plan in Markdown, Approve and Reject.
func (e *Engine) raiseArtifactReview(rs *runtimeSession) {
	s := rs.snapshot()
	if a := e.approval.forSession(s.ID); a != nil && a.Kind != "idle" {
		return
	}
	plan, name := "", ""
	if s.ResumeSessionID != "" {
		plan, name = antigravityPlan(filepath.Join(antigravityDir(), "brain", s.ResumeSessionID))
	}
	e.approval.put(&Approval{SessionID: s.ID, Kind: "plan", Source: "artifact", Message: name, Plan: plan,
		Options: []ApprovalOption{{N: 1, Label: "Approve"}, {N: 2, Label: "Reject", Text: true}}})
	rs.signal("blocked")
}

// antigravityPlan reads the artifact awaiting review: the implementation
// plan when there is one, else the newest Markdown artifact.
func antigravityPlan(dir string) (string, string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", ""
	}
	type cand struct {
		name string
		at   time.Time
	}
	var list []cand
	for _, en := range entries {
		if en.IsDir() || !strings.HasSuffix(en.Name(), ".md") {
			continue
		}
		if info, err := en.Info(); err == nil {
			list = append(list, cand{en.Name(), info.ModTime()})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if (list[i].name == "implementation_plan.md") != (list[j].name == "implementation_plan.md") {
			return list[i].name == "implementation_plan.md"
		}
		return list[i].at.After(list[j].at)
	})
	if len(list) == 0 {
		return "", ""
	}
	b, err := os.ReadFile(filepath.Join(dir, list[0].name))
	if err != nil {
		return "", list[0].name
	}
	return clip(string(b), 20000), list[0].name
}

// reviewArtifacts opens /artifact and approves (or rejects) every artifact
// waiting for review. A rejection's reason is sent as the next message.
func (rs *runtimeSession) reviewArtifacts(approve bool, reason string) error {
	rs.typeText("/artifact")
	rs.keys("Enter")
	if _, ok := rs.waitFrame(3*time.Second, func(f string) bool { return strings.Contains(f, "Action required") }); !ok {
		return &apiError{409, "CONFLICT", "Nothing is waiting for review"}
	}
	for i := 0; i < 8; i++ {
		f := rs.frame()
		if !strings.Contains(bottom(f, 12), "Action required") {
			break
		}
		if approve {
			rs.keys("y")
		} else {
			rs.keys("n")
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !approve && strings.TrimSpace(reason) != "" {
		if _, ok := rs.waitFrame(3*time.Second, func(f string) bool {
			p := profileFor("antigravity")
			return p.PromptMarker.MatchString(bottom(f, 6)) && !strings.Contains(f, "Action required")
		}); ok {
			_, err := rs.input(oneLine(reason)+"\r", true)
			return err
		}
	}
	return nil
}
