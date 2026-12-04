package agentengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// Handler serves the session API: /api/v1/*, the SSE stream and the
// terminal WebSocket. It has no authentication of its own: Loom mounts it
// behind its own (or on a private unix socket).
func (e *Engine) Handler() http.Handler {
	mux := http.NewServeMux()
	h := func(pattern string, fn func(w http.ResponseWriter, r *http.Request) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			data, err := fn(w, r)
			if err == errHandled {
				return
			}
			if err != nil {
				sendError(w, err)
				return
			}
			sendData(w, data)
		})
	}
	h("GET /api/v1/me", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]any{"username": "loom", "role": "admin", "multiUser": false, "engine": "loom"}, nil
	})
	h("GET /api/v1/status", func(w http.ResponseWriter, r *http.Request) (any, error) {
		out := map[string]any{"version": e.cfg.Version, "engine": "loom", "sessions": len(e.List()), "tmux": e.Available()}
		if p := e.planUsage(); p != nil {
			out["planUsage"] = p
		}
		return out, nil
	})
	h("GET /api/v1/sessions", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.List(), nil })
	h("GET /api/v1/sessions/unified", func(w http.ResponseWriter, r *http.Request) (any, error) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		if limit <= 0 || limit > 1000 {
			limit = 500
		}
		rows, total := e.History(offset, limit)
		return map[string]any{"sessions": rows, "total": total, "offset": offset}, nil
	})
	h("POST /api/v1/sessions", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var body map[string]any
		if err := decode(r, &body); err != nil {
			return nil, err
		}
		o := createFromBody(body)
		if o.ParentSessionID == "" {
			o.ParentSessionID = firstNonEmpty(r.Header.Get("X-Loom-Parent-Session"), r.Header.Get("X-Codeman-Parent-Session"))
		}
		if o.ParentSessionID != "" && e.get(o.ParentSessionID) == nil {
			o.ParentSessionID = ""
		}
		s, err := e.Create(o)
		if err != nil {
			return nil, &apiError{400, "INVALID_INPUT", err.Error()}
		}
		return map[string]any{"session": s, "id": s.ID}, nil
	})
	h("GET /api/v1/sessions/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		s, ok := e.Session(r.PathValue("id"))
		if !ok {
			return nil, errNotFound
		}
		return s, nil
	})
	h("DELETE /api/v1/sessions/{id}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		kill := r.URL.Query().Get("killMux") != "false"
		return map[string]any{}, e.Delete(r.PathValue("id"), kill)
	})
	start := func(shell bool) func(w http.ResponseWriter, r *http.Request) (any, error) {
		return func(w http.ResponseWriter, r *http.Request) (any, error) {
			id := r.PathValue("id")
			if err := e.StartSession(id, shell); err != nil {
				if err == errNotFound {
					return nil, err
				}
				return nil, &apiError{422, "OPERATION_FAILED", err.Error()}
			}
			s, _ := e.Session(id)
			return map[string]any{"session": s}, nil
		}
	}
	h("POST /api/v1/sessions/{id}/interactive", start(false))
	h("POST /api/v1/sessions/{id}/shell", start(true))
	h("PUT /api/v1/sessions/{id}/name", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var b struct {
			Name string `json:"name"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		return e.Rename(r.PathValue("id"), b.Name)
	})
	h("POST /api/v1/sessions/{id}/pin", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var b struct {
			Pinned bool `json:"pinned"`
		}
		_ = decode(r, &b)
		return e.Pin(r.PathValue("id"), b.Pinned)
	})
	h("POST /api/v1/sessions/{id}/input", e.handleInput)
	h("GET /api/v1/sessions/{id}/wait", e.handleWait)
	h("GET /api/v1/sessions/{id}/wait-output", e.handleWaitOutput)
	h("GET /api/v1/sessions/{id}/last-response", func(w http.ResponseWriter, r *http.Request) (any, error) {
		blocks, err := e.Conversation(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		text, ts := lastAnswer(blocks)
		ctx := r.URL.Query().Get("context")
		out := map[string]any{"text": text, "timestamp": ts, "hasContext": len(blocks) > 0}
		switch ctx {
		case "full":
			if r.URL.Query().Get("detail") == "all" {
				out["messages"] = blocks
			} else {
				out["messages"] = compactBlocks(blocks, 40)
			}
		case "turn":
			out["messages"] = lastTurn(blocks)
		}
		return out, nil
	})
	h("GET /api/v1/sessions/{id}/terminal", e.handleTerminalCapture)
	h("GET /api/v1/sessions/{id}/active-tools", func(w http.ResponseWriter, r *http.Request) (any, error) {
		if e.get(r.PathValue("id")) == nil {
			return nil, errNotFound
		}
		tools := e.ActiveTools(r.PathValue("id"))
		if tools == nil {
			tools = []map[string]any{}
		}
		return map[string]any{"tools": tools}, nil
	})
	h("GET /api/v1/sessions/{id}/background", func(w http.ResponseWriter, r *http.Request) (any, error) {
		tasks, err := e.BackgroundTasks(r.PathValue("id"))
		return map[string]any{"tasks": tasks}, err
	})
	h("GET /api/v1/sessions/{id}/run-summary", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.RunSummary(r.PathValue("id")) })
	h("GET /api/v1/sessions/{id}/git-status", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return e.GitStatus(r.PathValue("id"), r.URL.Query().Get("fresh") == "1")
	})
	h("GET /api/v1/sessions/{id}/git-diff", func(w http.ResponseWriter, r *http.Request) (any, error) {
		q := r.URL.Query()
		return e.GitDiff(r.PathValue("id"), q.Get("repo"), q.Get("path"), q.Get("kind"))
	})
	h("GET /api/v1/sessions/{id}/files", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.Files(r.PathValue("id")) })
	h("GET /api/v1/sessions/{id}/file-content", func(w http.ResponseWriter, r *http.Request) (any, error) {
		lines, _ := strconv.Atoi(r.URL.Query().Get("lines"))
		return e.FileContent(r.PathValue("id"), r.URL.Query().Get("path"), lines)
	})
	h("GET /api/v1/sessions/{id}/file-raw", func(w http.ResponseWriter, r *http.Request) (any, error) {
		s, ok := e.Session(r.PathValue("id"))
		if !ok {
			return nil, errNotFound
		}
		full, err := e.resolveSessionPath(s, r.URL.Query().Get("path"))
		if err != nil {
			return nil, err
		}
		serveFile(w, r, full)
		return nil, errHandled
	})
	h("POST /api/v1/sessions/{id}/attachments", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var b struct {
			Path string `json:"path"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		return e.RegisterAttachment(r.PathValue("id"), b.Path)
	})
	h("GET /api/v1/sessions/{id}/attachments/{aid}/raw", func(w http.ResponseWriter, r *http.Request) (any, error) {
		p, ok := e.attachmentPath(r.PathValue("id"), r.PathValue("aid"))
		if !ok {
			return nil, errNotFound
		}
		serveFile(w, r, p)
		return nil, errHandled
	})
	h("POST /api/v1/sessions/{id}/paste-image", func(w http.ResponseWriter, r *http.Request) (any, error) {
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			return nil, &apiError{400, "INVALID_INPUT", "expected a multipart upload"}
		}
		f, hdr, err := r.FormFile("image")
		if err != nil {
			f, hdr, err = r.FormFile("file")
		}
		if err != nil {
			return nil, &apiError{400, "INVALID_INPUT", "no file"}
		}
		defer f.Close()
		p, err := e.SaveUpload(r.PathValue("id"), hdr.Filename, f)
		if err != nil {
			return nil, err
		}
		return map[string]any{"path": p, "name": filepath.Base(p)}, nil
	})
	h("GET /api/v1/sessions/{id}/subagents", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.Subagents(r.PathValue("id")) })
	h("GET /api/v1/subagents/{aid}/transcript", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return e.SubagentTranscript(r.PathValue("aid"))
	})
	h("GET /api/v1/sessions/{id}/edits", func(w http.ResponseWriter, r *http.Request) (any, error) {
		list, err := e.Edits(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"entries": list}, nil
	})
	h("GET /api/v1/sessions/{id}/edits/{eid}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		d, trunc, err := e.EditDiff(r.PathValue("id"), r.PathValue("eid"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"diff": d, "truncated": trunc}, nil
	})
	toggle := func(field string) func(w http.ResponseWriter, r *http.Request) (any, error) {
		return func(w http.ResponseWriter, r *http.Request) (any, error) {
			var b struct {
				Enabled   bool `json:"enabled"`
				Threshold int  `json:"threshold"`
			}
			if err := decode(r, &b); err != nil {
				return nil, err
			}
			return e.Toggle(r.PathValue("id"), field, b.Enabled, b.Threshold)
		}
	}
	h("POST /api/v1/sessions/{id}/auto-compact", toggle("compact"))
	h("POST /api/v1/sessions/{id}/auto-clear", toggle("clear"))
	h("POST /api/v1/sessions/{id}/auto-resume", toggle("resume"))
	h("POST /api/v1/sessions/{id}/controls", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var b ControlsRequest
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		c, err := e.SetControls(r.PathValue("id"), b)
		if err != nil {
			return nil, err
		}
		return map[string]any{"controls": c}, nil
	})
	h("GET /api/v1/sessions/{id}/models", func(w http.ResponseWriter, r *http.Request) (any, error) {
		list, err := e.ModelOptions(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if list == nil {
			list = []ApprovalOption{}
		}
		return map[string]any{"models": list}, nil
	})
	h("GET /api/v1/sessions/{id}/commands", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return e.SlashCommands(r.PathValue("id"))
	})

	h("GET /api/v1/clis", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.CLIs(), nil })
	h("PUT /api/v1/clis/{cli}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var b struct {
			Enabled *bool `json:"enabled"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		if b.Enabled != nil {
			if err := e.SetCLIEnabled(r.PathValue("cli"), *b.Enabled); err != nil {
				return nil, err
			}
		}
		for _, c := range e.CLIs() {
			if c.ID == r.PathValue("cli") {
				return c, nil
			}
		}
		return nil, errNotFound
	})
	h("POST /api/v1/clis/{cli}/install", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return e.InstallCLI(r.Context(), r.PathValue("cli"))
	})
	h("GET /api/v1/settings", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.SettingsMap(), nil })
	h("PUT /api/v1/settings", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var patch map[string]any
		if err := decode(r, &patch); err != nil {
			return nil, err
		}
		return e.PatchSettings(patch)
	})
	h("PUT /api/v1/execution/model-config", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var cfg map[string]any
		if err := decode(r, &cfg); err != nil {
			return nil, err
		}
		return e.PatchSettings(map[string]any{"modelConfig": cfg})
	})
	h("GET /api/v1/cases", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.Cases(), nil })
	h("PUT /api/v1/cases/order", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var b map[string]any
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		_, err := e.PatchSettings(map[string]any{"caseOrder": b["order"]})
		return map[string]any{}, err
	})
	h("GET /api/v1/filesystem/browse", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return browse(r.URL.Query().Get("path"))
	})
	h("GET /api/v1/approvals", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]any{"approvals": e.approval.list()}, nil
	})
	h("POST /api/v1/approvals/{aid}/answer", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var b AnswerRequest
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		it, err := e.approval.answer(r.PathValue("aid"), b)
		if err == nil && it.Kind == "menu" {
			if rs := e.get(it.SessionID); rs != nil {
				rs.refreshDialog()
			}
		}
		if err != nil {
			if err == errApprovalGone {
				return nil, &apiError{404, "NOT_FOUND", err.Error()}
			}
			return nil, err
		}
		return map[string]any{"id": it.ID, "sessionId": it.SessionID, "action": b.Action}, nil
	})
	h("POST /api/v1/approvals/{aid}/keys", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var b struct {
			Keys []string `json:"keys"`
			Text string   `json:"text"`
		}
		if err := decode(r, &b); err != nil {
			return nil, err
		}
		it, err := e.approval.keys(r.PathValue("aid"), b.Keys, b.Text)
		if err != nil {
			if err == errApprovalGone {
				return nil, &apiError{404, "NOT_FOUND", err.Error()}
			}
			return nil, err
		}
		return map[string]any{"approval": it}, nil
	})
	h("POST /api/v1/approvals/{aid}/dismiss", func(w http.ResponseWriter, r *http.Request) (any, error) {
		for _, a := range e.approval.list() {
			if a.ID == r.PathValue("aid") {
				e.approval.resolve(a.SessionID, "dismissed")
				return map[string]any{"id": a.ID}, nil
			}
		}
		return nil, &apiError{404, "NOT_FOUND", errApprovalGone.Error()}
	})
	h("POST /api/v1/approvals/session/{id}/viewed", func(w http.ResponseWriter, r *http.Request) (any, error) {
		if e.get(r.PathValue("id")) == nil {
			return nil, errNotFound
		}
		ack := e.approval.viewed(r.PathValue("id"))
		var v any
		if ack != "" {
			v = ack
		}
		return map[string]any{"sessionId": r.PathValue("id"), "acknowledged": v}, nil
	})
	h("GET /api/v1/reboot-restore", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]any{"sessions": e.RestorePlan()}, nil
	})
	h("POST /api/v1/reboot-restore/restore", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var b struct {
			SessionIDs []string `json:"sessionIds"`
		}
		_ = decode(r, &b)
		restored, skipped := e.Restore(b.SessionIDs)
		if restored == nil {
			restored = []string{}
		}
		if skipped == nil {
			skipped = []map[string]string{}
		}
		return map[string]any{"restored": restored, "skipped": skipped}, nil
	})
	h("POST /api/v1/reboot-restore/dismiss", func(w http.ResponseWriter, r *http.Request) (any, error) {
		e.DismissRestore()
		return map[string]any{}, nil
	})
	e.cronRoutes(h)
	h("GET /api/v1/token-stats", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.TokenStats(), nil })
	h("GET /api/v1/system/update/check", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]any{"updateAvailable": false, "current": e.cfg.Version, "engine": "loom"}, nil
	})
	h("GET /api/v1/compatibility", func(w http.ResponseWriter, r *http.Request) (any, error) { return e.Compatibility(), nil })
	h("POST /api/v1/import/codeman", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var b struct {
			Dir string `json:"dir"`
		}
		_ = decode(r, &b)
		if b.Dir == "" {
			home, _ := os.UserHomeDir()
			b.Dir = filepath.Join(home, ".codeman")
		}
		if !filepath.IsAbs(b.Dir) {
			return nil, &apiError{400, "INVALID_INPUT", "dir must be absolute"}
		}
		return e.ImportCodeman(b.Dir)
	})
	mux.HandleFunc("GET /api/v1/events", e.handleEvents)
	mux.HandleFunc("GET /ws/sessions/{id}/terminal", e.handleTerminalWS)
	mux.HandleFunc("POST /hook", e.handleHookPost)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		sendError(w, &apiError{404, "NOT_FOUND", "no such route in Loom's agent engine: " + r.URL.Path})
	})
	return mux
}

var errHandled = errors.New("handled")

func sendData(w http.ResponseWriter, data any) {
	if data == nil {
		data = map[string]any{}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
}

func sendError(w http.ResponseWriter, err error) {
	status, code, msg := 500, "INTERNAL_ERROR", err.Error()
	var ae *apiError
	switch {
	case errors.As(err, &ae):
		status, code, msg = ae.Status, ae.Code, ae.Msg
	case err == errNotFound:
		status, code = 404, "NOT_FOUND"
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "error": msg, "errorCode": code})
}

func decode(r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		return &apiError{400, "INVALID_INPUT", "could not read the request"}
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return &apiError{400, "INVALID_INPUT", "invalid JSON: " + err.Error()}
	}
	return nil
}

func createFromBody(b map[string]any) CreateOptions {
	str := func(m map[string]any, k string) string { v, _ := m[k].(string); return strings.TrimSpace(v) }
	o := CreateOptions{WorkingDir: str(b, "workingDir"), Mode: str(b, "mode"), Name: str(b, "name"), Model: str(b, "model"),
		Effort: str(b, "effort"), ResumeID: str(b, "resumeSessionId"), ParentSessionID: str(b, "parentSessionId")}
	if o.Mode == "" {
		o.Mode = "claude"
	}
	for k, v := range b {
		cfg, ok := v.(map[string]any)
		if !ok || !strings.HasSuffix(k, "Config") {
			continue
		}
		if m := str(cfg, "model"); m != "" {
			o.Model = m
		}
		if ef := firstNonEmpty(str(cfg, "reasoningEffort"), str(cfg, "effort")); ef != "" {
			o.Effort = ef
		}
		if id := firstNonEmpty(str(cfg, "resumeSessionId"), str(cfg, "resumeConversationId"), str(cfg, "conversationId")); id != "" {
			o.ResumeID = id
		}
		if c, _ := cfg["continueSession"].(bool); c {
			o.Continue = true
		}
	}
	return o
}

func lastTurn(blocks []Block) []Block {
	for i := len(blocks) - 1; i >= 0; i-- {
		if blocks[i].Kind == "prompt" {
			return blocks[i:]
		}
	}
	return blocks
}

func serveFile(w http.ResponseWriter, r *http.Request, p string) {
	f, err := hostOpen(p)
	if err != nil {
		sendError(w, &apiError{404, "NOT_FOUND", "file not found"})
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		sendError(w, &apiError{404, "NOT_FOUND", "file not found"})
		return
	}
	if t := mime.TypeByExtension(filepath.Ext(p)); t != "" {
		w.Header().Set("Content-Type", t)
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, filepath.Base(p), st.ModTime(), f)
}

func browse(p string) (map[string]any, error) {
	if p == "" {
		p, _ = os.UserHomeDir()
	}
	if strings.HasPrefix(p, "~") {
		home, _ := os.UserHomeDir()
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	p = filepath.Clean(p)
	ents, err := hostReadDir(p)
	if err != nil {
		return nil, &apiError{404, "NOT_FOUND", "folder not found"}
	}
	var out []map[string]any
	for _, en := range ents {
		name := en.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(p, name)
		isDir := en.IsDir()
		if en.Type()&os.ModeSymlink != 0 {
			if st, err := hostStat(full); err == nil {
				isDir = st.IsDir()
			}
		}
		typ := "file"
		if isDir {
			typ = "directory"
		}
		out = append(out, map[string]any{"name": name, "path": full, "type": typ})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i]["name"].(string)) < strings.ToLower(out[j]["name"].(string))
	})
	parent := filepath.Dir(p)
	if parent == p {
		parent = ""
	}
	return map[string]any{"path": p, "parent": parent, "entries": out}, nil
}

// ---------- SSE ----------

func (e *Engine) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		sendError(w, &apiError{500, "INTERNAL_ERROR", "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	id, ch := e.bus.subscribe()
	defer e.bus.unsubscribe(id)
	fmt.Fprintf(w, "event: sse:connected\ndata: {\"engine\":\"loom\"}\n\n")
	fl.Flush()
	hb := time.NewTicker(15 * time.Second)
	defer hb.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Name, ev.Data)
			fl.Flush()
		case t := <-hb.C:
			fmt.Fprintf(w, "event: sse:heartbeat\ndata: {\"t\":%d}\n\n", t.UnixMilli())
			fl.Flush()
		}
	}
}

// ---------- terminal ----------

func (e *Engine) handleTerminalCapture(w http.ResponseWriter, r *http.Request) (any, error) {
	rs := e.get(r.PathValue("id"))
	if rs == nil {
		return nil, errNotFound
	}
	q := r.URL.Query()
	full := q.Get("full") == "1"
	lines, _ := strconv.Atoi(q.Get("lines"))
	tail, _ := strconv.Atoi(q.Get("tail"))
	rs.mu.Lock()
	name, t := rs.s.MuxName, rs.tmux()
	rs.mu.Unlock()
	out := map[string]any{"terminalBuffer": "", "source": "mux-visible", "truncated": false, "fullSize": 0}
	if name == "" || !t.hasSession(name) {
		out["source"] = "history"
		return out, nil
	}
	c, full, err := captureTerminal(r.Context(), t, name, full, lines, q.Get("alt") == "recording")
	if err != nil {
		return nil, &apiError{422, "OPERATION_FAILED", err.Error()}
	}
	data := tailTerminal(c.Data, tail)
	out["fullSize"] = len(c.Data)
	if len(data) < len(c.Data) {
		out["truncated"] = true
		out["truncationReason"] = "tail"
	}
	if full {
		out["source"] = "mux-full-history"
	}
	out["terminalBuffer"] = data
	if c.Cols > 0 {
		out["captureCols"], out["captureRows"] = c.Cols, c.Rows
		out["paneHistoryLines"] = c.HistLines
	}
	return out, nil
}

func captureTerminal(ctx context.Context, t *tmux, name string, full bool, lines int, alternateVisible bool) (capture, bool, error) {
	c, err := t.capture(ctx, name, full, lines)
	if err == nil && full && c.Alternate && alternateVisible {
		if visible, err := t.capture(ctx, name, false, 0); err == nil {
			return visible, false, nil
		}
	}
	return c, full, err
}

func tailTerminal(data string, tail int) string {
	if tail <= 0 || len(data) <= tail {
		return data
	}
	cut := len(data) - tail
	for cut < len(data) && (data[cut]&0xC0) == 0x80 {
		cut++
	}
	if i := strings.IndexByte(data[cut:], '\n'); i >= 0 && i < 4096 {
		cut += i + 1
	}
	return data[cut:]
}

type terminalMessage struct {
	T   string `json:"t"`
	D   string `json:"d"`
	C   int    `json:"c"`
	R   int    `json:"r"`
	V   string `json:"v"`
	F   bool   `json:"f"`
	Seq *int64 `json:"seq"`
	Cid string `json:"cid"`
}

func (e *Engine) handleTerminalWS(w http.ResponseWriter, r *http.Request) {
	rs := e.get(r.PathValue("id"))
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)
	if rs == nil {
		conn.Close(4004, "Session not found")
		return
	}
	running := func() bool {
		rs.mu.Lock()
		defer rs.mu.Unlock()
		return rs.s.PID != nil
	}
	if !running() {
		conn.Close(4009, "Session not running")
		return
	}
	claim := new(int)
	defer rs.releaseDesktop(claim)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	q := r.URL.Query()
	syncScreen := q.Get("sync") == "1"
	lines, _ := strconv.Atoi(q.Get("lines"))
	tail, _ := strconv.Atoi(q.Get("tail"))
	if tail <= 0 {
		tail = 1 << 20
	}
	write := func(msg any) bool {
		data, err := json.Marshal(msg)
		if err != nil {
			return false
		}
		wctx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		return conn.Write(wctx, websocket.MessageText, data) == nil
	}

	var sub *terminalSubscription
	defer func() {
		if sub != nil {
			rs.unsubscribe(sub)
		}
	}()
	openStream := func() bool {
		rs.attach()
		c, ok := func() (capture, bool) {
			rs.attachMu.Lock()
			defer rs.attachMu.Unlock()
			rs.mu.Lock()
			cmd, name, t := rs.cmd, rs.s.MuxName, rs.tmux()
			rs.mu.Unlock()
			if cmd == nil {
				return capture{}, false
			}
			sub = rs.subscribe()
			if !syncScreen {
				return capture{}, true
			}
			c, _, err := captureTerminal(ctx, t, name, true, min(max(lines, 1), 100000), q.Get("alt") == "recording")
			if err != nil || c.Cols <= 0 || c.Rows <= 0 {
				return capture{}, false
			}
			// Pending bytes can predate the capture. A fresh tmux redraw covers
			// the transition to live output while keeping captured scrollback.
			for pending := len(sub.out); pending > 0; pending-- {
				<-sub.out
			}
			err = t.refreshClient(ctx, name, cmd.Process.Pid)
			return c, err == nil
		}()
		if !ok || !syncScreen {
			return ok
		}
		return write(struct {
			T string `json:"t"`
			D string `json:"d"`
			C int    `json:"c"`
			R int    `json:"r"`
			H int    `json:"h"`
		}{"s", tailTerminal(c.Data, min(tail, 1<<20)), c.Cols, c.Rows, c.HistLines})
	}

	incoming := make(chan terminalMessage)
	go func() {
		defer cancel()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var m terminalMessage
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			select {
			case incoming <- m:
			case <-ctx.Done():
				return
			}
		}
	}()
	if !openStream() {
		return
	}
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	var batch []byte
	flush := time.NewTimer(time.Hour)
	flush.Stop()
	defer flush.Stop()
	send := func() bool {
		if len(batch) == 0 {
			return true
		}
		select {
		case <-sub.done:
			return true
		default:
		}
		// Preserve the PTY byte stream. Inserting a sync escape here can
		// interrupt an escape sequence split across two PTY reads.
		ok := write(map[string]string{"t": "o", "d": string(batch)})
		batch = batch[:0]
		return ok
	}

	for {
		select {
		case <-sub.done:
			// A gap or a resize supersedes all bytes from this subscription.
			batch = batch[:0]
			flush.Stop()
			if !running() {
				conn.Close(4009, "Session terminated")
				return
			}
			if !openStream() || (!syncScreen && !write(map[string]string{"t": "r"})) {
				return
			}
		default:
		}

		select {
		case <-ctx.Done():
			return
		case <-e.stop:
			conn.Close(websocket.StatusGoingAway, "Agent engine stopping")
			return
		case <-sub.done:
			continue
		case m := <-incoming:
			switch m.T {
			case "i":
				if len(m.D) > 256<<10 {
					continue
				}
				apply := m.Seq == nil || m.Cid == "" || rs.shouldApply(m.Cid, *m.Seq)
				if (!apply || rs.writeRaw(m.D)) && m.Seq != nil && !write(map[string]any{"t": "ia", "seq": *m.Seq}) {
					return
				}
			case "z":
				if m.C < 12 || m.C > 500 || m.R < 4 || m.R > 200 {
					continue
				}
				c, rr, err := rs.resize(ctx, m.C, m.R, m.V, claim, m.F)
				if err != nil || !write(map[string]any{"t": "zc", "c": c, "r": rr}) {
					return
				}
			}
		case b := <-sub.out:
			if len(batch) == 0 {
				flush.Reset(16 * time.Millisecond)
			}
			batch = append(batch, b...)
			if len(batch) >= 32<<10 {
				flush.Stop()
				if !send() {
					return
				}
			}
		case <-flush.C:
			if !send() {
				return
			}
		case <-heartbeat.C:
			if !running() {
				conn.Close(4009, "Session terminated")
				return
			}
			if syncScreen && !write(map[string]string{"t": "h"}) {
				return
			}
		}
	}
}

// ---------- hooks ----------

func (e *Engine) handleHookPost(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Loom-Hook-Key") != e.hookKey || e.hookKey == "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var ev HookEvent
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&ev); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	text, err := e.HandleHook(ev)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, text)
}

// InstallCLI runs a CLI's documented install command.
func (e *Engine) InstallCLI(ctx context.Context, id string) (map[string]any, error) {
	p := profileFor(id)
	if p == nil || p.Install == "" {
		return nil, &apiError{400, "INVALID_INPUT", "no install command for this CLI"}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-lc", p.Install)
	cmd.Env = append(os.Environ(), "PATH="+extendedPath())
	out, err := cmd.CombinedOutput()
	tailOut := string(out)
	if len(tailOut) > 8000 {
		tailOut = tailOut[len(tailOut)-8000:]
	}
	versionCache.Delete(id)
	if err != nil {
		return nil, &apiError{422, "OPERATION_FAILED", "install failed: " + strings.TrimSpace(tailOut)}
	}
	return map[string]any{"ok": true, "output": tailOut, "installed": lookCLI(p.Binary) != ""}, nil
}
