package loom

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/lucas-lepajollec/loom/internal/loom/nativeagent"
	"github.com/lucas-lepajollec/loom/internal/loom/policy"
)

func registerNativeAgents(api func(string, http.HandlerFunc)) {
	api("/api/agents/native", handleNativeAgents)
	api("/api/machines/{machine}/agents/native", handleRemoteNative)
	api("/api/machines/{machine}/agents/native/{id}", handleRemoteNative)
	api("/api/agents/native/import", handleNativeImport)
	api("/api/agents/native/transcript", handleNativeTranscript)
	api("/api/agents/native/{id}", handleNativeSession)
}

func nativeRoot() string { return filepath.Join(LoomHome(), "agent-sessions") }
func nativeError(w http.ResponseWriter, code int, message string) {
	sendJSON(w, code, map[string]any{"ok": false, "error": message})
}
func nativePolicy(w http.ResponseWriter, r *http.Request, s nativeagent.Session) bool {
	return nativePolicyFor(w, r, s, "local")
}
func nativePolicyFor(w http.ResponseWriter, r *http.Request, s nativeagent.Session, machine string) bool {
	in := policy.Input{Subject: "codeman.session", MachineID: machine, Workdir: s.Dir, Command: s.Provider, Fallback: policy.Allow}
	if err := workspaceSessions.authorizePolicy(r.Context(), in, false); err != nil {
		nativeError(w, 403, err.Error())
		return false
	}
	return true
}
func decodeNative(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 100<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		nativeError(w, 400, "invalid request")
		return false
	}
	return true
}
func handleNativeAgents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case "GET":
		s, e := nativeagent.Overview(r.Context(), nativeRoot())
		if e != nil {
			nativeError(w, 500, e.Error())
			return
		}
		home, _ := os.UserHomeDir()
		sendJSON(w, 200, map[string]any{"ok": true, "available": nativeagent.Available(), "profiles": nativeagent.Profiles(), "sessions": s, "defaultDir": home, "targets": nativeTargets()})
	case "POST":
		var s nativeagent.Session
		if !decodeNative(w, r, &s) {
			return
		}
		if !filepath.IsAbs(s.Dir) {
			nativeError(w, 400, "choose an absolute working directory")
			return
		}
		dir, err := validateExistingDir(s.Dir)
		if err != nil {
			nativeError(w, 400, "working directory unavailable")
			return
		}
		s.Dir = dir
		if !nativePolicy(w, r, s) {
			return
		}
		s, e := nativeagent.Create(r.Context(), nativeRoot(), s)
		if e != nil {
			nativeError(w, 400, e.Error())
			return
		}
		sendJSON(w, 201, map[string]any{"ok": true, "session": s})
	default:
		nativeError(w, 405, "method not allowed")
	}
}
func handleNativeSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := r.PathValue("id")
	s, e := nativeagent.Read(nativeRoot(), id)
	if e != nil {
		nativeError(w, 404, "unknown session")
		return
	}
	switch r.Method {
	case "GET":
		if r.URL.Query().Get("attach") == "1" {
			cmd := "exec tmux -L " + shellQuote(nativeagent.Socket(nativeRoot())) + " attach-session -t " + shellQuote("="+id)
			sendJSON(w, 200, map[string]string{"command": cmd, "dir": s.Dir})
			return
		}
		if r.URL.Query().Get("metadata") == "1" {
			sendJSON(w, 200, s)
			return
		}
		var cursor int64
		if raw := r.URL.Query().Get("cursor"); raw != "" {
			cursor, e = strconv.ParseInt(raw, 10, 64)
			if e != nil {
				nativeError(w, 400, "invalid cursor")
				return
			}
		}
		page, e := nativeagent.History(r.Context(), nativeRoot(), id, cursor)
		if e != nil {
			nativeError(w, 400, e.Error())
			return
		}
		sendJSON(w, 200, page)
	case "POST":
		var a nativeagent.Action
		if !decodeNative(w, r, &a) {
			return
		}
		if a.Kind == "rename" || a.Kind == "pin" || a.Kind == "unpin" {
			if err := nativeagent.SetDisplay(nativeRoot(), id, a); err != nil {
				nativeError(w, 400, err.Error())
				return
			}
			sendJSON(w, 200, map[string]bool{"ok": true})
			return
		}
		if a.Kind == "shell-input" {
			nativeError(w, 400, "unknown action")
			return
		}
		if len(a.Files) > 0 {
			if a.Kind != "send" || len(a.Files) > 16 {
				nativeError(w, 400, "invalid attachments")
				return
			}
			dir, err := uploadsDir()
			if err != nil {
				nativeError(w, 500, "uploads unavailable")
				return
			}
			for i, raw := range a.Files {
				name := safeUploadName(raw)
				if raw != "uploads/"+name {
					nativeError(w, 400, "invalid attachment")
					return
				}
				path := filepath.Join(dir, name)
				st, err := os.Lstat(path)
				if err != nil || !st.Mode().IsRegular() {
					nativeError(w, 400, "attachment missing")
					return
				}
				a.Files[i] = path
			}
		}
		if a.Kind == "resume" {
			if !nativePolicy(w, r, s) {
				return
			}
			if e = nativeagent.Resume(r.Context(), nativeRoot(), id); e != nil {
				nativeError(w, 409, e.Error())
				return
			}
			sendJSON(w, 200, map[string]bool{"ok": true})
			return
		}
		if a.Kind == "terminal" && !nativePolicy(w, r, s) {
			return
		}
		if e = nativeagent.Send(r.Context(), nativeRoot(), id, a); e != nil {
			nativeError(w, 409, e.Error())
			return
		}
		response := map[string]any{"ok": true}
		if a.Kind == "terminal" {
			response["command"] = "exec tmux -L " + shellQuote(nativeagent.Socket(nativeRoot())) + " attach-session -t " + shellQuote("="+id)
		}
		sendJSON(w, 200, response)
	default:
		nativeError(w, 405, "method not allowed")
	}
}
