package loom

import (
	"net/http"
	"net/url"
	"regexp"

	"github.com/lucas-lepajollec/loom/internal/loom/nativeagent"
)

var legacyImportID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func handleNativeImport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var input struct {
		SessionID string `json:"sessionId"`
	}
	if !decodeNative(w, r, &input) {
		return
	}
	if !legacyImportID.MatchString(input.SessionID) {
		nativeError(w, 400, "invalid source session ID")
		return
	}
	cfg := savedCodemanConfig()
	if cfg == nil {
		nativeError(w, 409, "no Codeman connection")
		return
	}
	s, e := codemanGetSession(r.Context(), input.SessionID)
	if e != nil || s.ID != input.SessionID {
		nativeError(w, 502, "source session unavailable")
		return
	}
	var transcript struct {
		Messages []codemanTranscriptMsg `json:"messages"`
		Text     string                 `json:"text"`
	}
	if e = codemanAPIRequest(r.Context(), http.MethodGet, "/sessions/"+url.PathEscape(s.ID)+"/last-response?context=full", nil, nil, &transcript); e != nil {
		nativeError(w, 502, "source transcript unavailable")
		return
	}
	// The orchestrator's bounded transcript reader truncates blocks for model context.
	// A user archive preserves every block returned by the source API.
	var events []nativeagent.Event
	for _, m := range transcript.Messages {
		kind := "progress"
		switch m.Kind {
		case "prompt":
			kind = "user"
		case "response":
			kind = "assistant"
		case "tool":
			kind = "tool"
		default:
			if m.Role == "assistant" || m.Role == "user" {
				kind = m.Role
			}
		}
		events = append(events, nativeagent.Event{Kind: kind, Text: m.Text})
	}
	if len(events) == 0 && transcript.Text != "" {
		events = append(events, nativeagent.Event{Kind: "assistant", Text: transcript.Text})
	}
	row, e := nativeagent.ImportSnapshot(nativeRoot(), cfg.URL+"\x00"+cfg.Username, s.ID, nativeagent.Session{Name: s.Name, Provider: s.Mode, Dir: s.WorkingDir, Created: s.CreatedAt}, events)
	if e != nil {
		nativeError(w, 409, e.Error())
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "session": row, "events": len(events)})
}

func handleNativeTranscript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	input := http.MaxBytesReader(w, r.Body, 64<<20)
	defer input.Close()
	result, err := nativeagent.ImportCLITranscript(nativeRoot(), input)
	if err != nil {
		nativeError(w, 400, err.Error())
		return
	}
	sendJSON(w, 200, result)
}
