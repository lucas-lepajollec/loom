package loom

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// hermesBot maps the Hermes Agent API server (gateway platform api_server,
// default port 8642) onto Loom's bot shapes. The board of objectives (Hermes
// Kanban) has no HTTP API: when the bot's machine is a Loom machine, Loom runs
// the hermes command there, under the same policy as any machine command.
type hermesBot struct {
	bot    Bot
	key    string
	client *http.Client
}

func newHermesBot(b Bot, key string) botAdapter {
	return &hermesBot{bot: b, key: key, client: &http.Client{Timeout: 0}}
}

func (h *hermesBot) do(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		rd = bytes.NewReader(data)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, h.bot.URL+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if h.key != "" {
		req.Header.Set("Authorization", "Bearer "+h.key)
	}
	res, err := h.client.Do(req)
	if err != nil {
		return errors.New("the bot does not answer at " + h.bot.URL)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return errors.New("the bot refused the key")
	}
	if res.StatusCode == 404 || res.StatusCode == 501 {
		return errBotUnsupported
	}
	if res.StatusCode >= 300 {
		var e struct {
			Error any `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		switch v := e.Error.(type) {
		case string:
			if v != "" {
				return errors.New(v)
			}
		case map[string]any:
			if m, _ := v["message"].(string); m != "" {
				return errors.New(m)
			}
		}
		return fmt.Errorf("the bot answered %d", res.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

func (h *hermesBot) Status(ctx context.Context) botStatus {
	var d struct {
		Status    string `json:"status"`
		Version   string `json:"version"`
		Readiness struct {
			Checks map[string]struct {
				Status     string `json:"status"`
				ActiveRuns int    `json:"active_api_runs"`
				Delegs     int    `json:"active_delegations"`
			} `json:"checks"`
		} `json:"readiness"`
		GatewayState string `json:"gateway_state"`
		Platforms    map[string]struct {
			State string `json:"state"`
		} `json:"platforms"`
	}
	st := botStatus{Channels: []botChannel{}}
	if err := h.do(ctx, "GET", "/health/detailed", nil, &d); err != nil {
		st.Error = err.Error()
		return st
	}
	st.Online = true
	st.Version = d.Version
	st.State = d.GatewayState
	st.Checks = map[string]string{}
	for name, c := range d.Readiness.Checks {
		st.Checks[name] = c.Status
		if name == "background_queues" {
			st.ActiveRuns = c.ActiveRuns + c.Delegs
		}
	}
	for name, p := range d.Platforms {
		if name == "api_server" {
			continue // the link Loom itself uses
		}
		st.Channels = append(st.Channels, botChannel{Name: name, State: p.State})
	}
	return st
}

type hermesSession struct {
	ID         string   `json:"id"`
	Source     string   `json:"source"`
	Model      string   `json:"model"`
	Title      *string  `json:"title"`
	Preview    string   `json:"preview"`
	Started    float64  `json:"started_at"`
	Ended      *float64 `json:"ended_at"`
	LastActive *float64 `json:"last_active"`
	Messages   int      `json:"message_count"`
	Tools      int      `json:"tool_call_count"`
	In         int64    `json:"input_tokens"`
	Out        int64    `json:"output_tokens"`
	Hidden     bool     `json:"hidden"`
	Internal   bool     `json:"is_internal_child"`
}

func (s hermesSession) toBot() botSession {
	b := botSession{ID: s.ID, Source: s.Source, Model: s.Model, Preview: s.Preview, Started: s.Started,
		Messages: s.Messages, Tools: s.Tools, Tokens: s.In + s.Out}
	if s.Title != nil {
		b.Title = *s.Title
	}
	b.LastActive = s.Started
	if s.LastActive != nil {
		b.LastActive = *s.LastActive
	}
	if s.Ended != nil {
		b.Ended = *s.Ended
	}
	return b
}

func (h *hermesBot) Sessions(ctx context.Context, limit int) ([]botSession, error) {
	var d struct {
		Data []hermesSession `json:"data"`
	}
	if err := h.do(ctx, "GET", fmt.Sprintf("/api/sessions?limit=%d", limit), nil, &d); err != nil {
		return nil, err
	}
	out := []botSession{}
	for _, s := range d.Data {
		if s.Hidden || s.Internal {
			continue
		}
		out = append(out, s.toBot())
	}
	return out, nil
}

func (h *hermesBot) CreateSession(ctx context.Context, title string) (string, error) {
	body := map[string]any{}
	if title != "" {
		body["title"] = title
	}
	var d struct {
		Session hermesSession `json:"session"`
	}
	if err := h.do(ctx, "POST", "/api/sessions", body, &d); err != nil {
		return "", err
	}
	return d.Session.ID, nil
}

func (h *hermesBot) Messages(ctx context.Context, session string) ([]botMessage, error) {
	var d struct {
		Data []struct {
			Role      string  `json:"role"`
			Content   any     `json:"content"`
			Timestamp float64 `json:"timestamp"`
			ToolName  string  `json:"tool_name"`
			ToolCalls []struct {
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
			Display string `json:"display_kind"`
		} `json:"data"`
	}
	if err := h.do(ctx, "GET", "/api/sessions/"+url.PathEscape(session)+"/messages?inline_images=false", nil, &d); err != nil {
		return nil, err
	}
	out := []botMessage{}
	for _, m := range d.Data {
		text := strings.TrimSpace(hermesText(m.Content))
		switch m.Role {
		case "user":
			if text != "" {
				out = append(out, botMessage{Role: "user", Text: text, At: m.Timestamp})
			}
		case "assistant":
			// Tool calls and the answer that follows them form one reply.
			var cur *botMessage
			if n := len(out); n > 0 && out[n-1].Role == "assistant" && out[n-1].Text == "" {
				cur = &out[n-1]
			} else {
				out = append(out, botMessage{Role: "assistant", At: m.Timestamp})
				cur = &out[len(out)-1]
			}
			for _, c := range m.ToolCalls {
				cur.Tools = append(cur.Tools, botToolUse{Name: hermesToolName(c.Function.Name, c.Function.Arguments), Preview: hermesToolPreview(c.Function.Arguments)})
			}
			if text != "" {
				cur.Text = text
			}
		}
	}
	// A reply that only called tools and never answered stays visible.
	return out, nil
}

func hermesText(c any) string {
	switch v := c.(type) {
	case string:
		return v
	case []any:
		var b strings.Builder
		for _, part := range v {
			if p, ok := part.(map[string]any); ok {
				if s, ok := p["text"].(string); ok {
					b.WriteString(s)
				}
			}
		}
		return b.String()
	}
	return ""
}

// hermesToolName unwraps Hermes's tool search wrappers so the page shows the
// tool that really ran (an MCP server's tool, for example).
func hermesToolName(name, args string) string {
	if name != "tool_call" && name != "tool_describe" {
		return name
	}
	var a struct {
		Calls []struct {
			Name string `json:"name"`
		} `json:"calls"`
		Names []string `json:"names"`
	}
	_ = json.Unmarshal([]byte(args), &a)
	if len(a.Calls) > 0 {
		return a.Calls[0].Name
	}
	if len(a.Names) > 0 && name == "tool_describe" {
		return "tool_describe"
	}
	return name
}

func hermesToolPreview(args string) string {
	var a map[string]any
	if json.Unmarshal([]byte(args), &a) != nil {
		return ""
	}
	for _, k := range []string{"command", "query", "path", "url", "name"} {
		if s, ok := a[k].(string); ok && s != "" {
			return truncateRunes(s, 120)
		}
	}
	return ""
}

func (h *hermesBot) Send(ctx context.Context, session, text string, opts botSendOptions, emit func(botStreamEvent) error) error {
	if session == "" || session == "new" {
		id, err := h.CreateSession(ctx, "")
		if err != nil {
			return err
		}
		session = id
		if err := emit(botStreamEvent{Type: "session", Session: id}); err != nil {
			return err
		}
	}
	body := map[string]any{"message": text}
	if opts.Model != "" {
		body["model"] = opts.Model
		if opts.Provider != "" {
			body["provider"] = opts.Provider
		}
	}
	data, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, "POST", h.bot.URL+"/api/sessions/"+url.PathEscape(session)+"/chat/stream", bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if h.key != "" {
		req.Header.Set("Authorization", "Bearer "+h.key)
	}
	res, err := h.client.Do(req)
	if err != nil {
		return errors.New("the bot does not answer at " + h.bot.URL)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("the bot answered %d", res.StatusCode)
	}
	// The relay and the question watcher share the stream: one writer at a
	// time, and the watcher stops before Send returns.
	var mu sync.Mutex
	safe := func(ev botStreamEvent) error { mu.Lock(); defer mu.Unlock(); return emit(ev) }
	wctx, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { stop(); wg.Wait() }()
	return hermesRelayStream(res.Body, session, func(ev botStreamEvent) error {
		if ev.Type == "run" && ev.Run != "" {
			wg.Add(1)
			go func(run string) { defer wg.Done(); h.watchQuestions(wctx, run, safe) }(ev.Run)
		}
		return safe(ev)
	})
}

// hermesRelayStream turns Hermes's session stream into botStreamEvents.
func hermesRelayStream(body io.Reader, session string, emit func(botStreamEvent) error) error {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	event := ""
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event:") {
			event = strings.TrimSpace(line[6:])
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var d struct {
			Delta       string         `json:"delta"`
			Text        string         `json:"text"`
			Streamed    bool           `json:"already_streamed"`
			ToolName    string         `json:"tool_name"`
			Preview     *string        `json:"preview"`
			Args        map[string]any `json:"args"`
			Error       any            `json:"error"`
			Message     any            `json:"message"`
			RunID       string         `json:"run_id"`
			Command     string         `json:"command"`
			Description string         `json:"description"`
			Choices     []string       `json:"choices"`
			RequestID   string         `json:"request_id"`
		}
		_ = json.Unmarshal([]byte(strings.TrimSpace(line[5:])), &d)
		var ev botStreamEvent
		switch event {
		case "run.started":
			if d.RunID == "" {
				continue
			}
			ev = botStreamEvent{Type: "run", Run: d.RunID, Session: session}
		case "assistant.delta":
			ev = botStreamEvent{Type: "delta", Text: d.Delta}
		case "assistant.commentary":
			if d.Streamed || strings.TrimSpace(d.Text) == "" {
				continue
			}
			ev = botStreamEvent{Type: "commentary", Text: d.Text}
		case "approval.request":
			// The bot waits for a yes or no on a command (or an MCP consent):
			// Loom shows it and answers through /v1/runs.
			ev = botStreamEvent{Type: "approval", Run: d.RunID, Command: truncateRunes(d.Command, 2000), Text: truncateRunes(d.Description, 1000), Choices: d.Choices, Prompt: d.RequestID}
		case "approval.settled", "approval.resolved":
			ev = botStreamEvent{Type: "approval_done", Run: d.RunID}
		case "tool.started":
			name := d.ToolName
			if name == "tool_call" || name == "tool_describe" {
				args, _ := json.Marshal(d.Args)
				name = hermesToolName(name, string(args))
			}
			prev := ""
			if d.Preview != nil {
				prev = truncateRunes(*d.Preview, 120)
			}
			ev = botStreamEvent{Type: "tool", Name: name, Preview: prev}
		case "tool.completed":
			ev = botStreamEvent{Type: "tool_done", Name: d.ToolName}
		case "tool.failed":
			ev = botStreamEvent{Type: "tool_done", Name: d.ToolName, Failed: true}
		case "run.completed":
			return emit(botStreamEvent{Type: "done", Session: session})
		case "run.cancelled":
			return emit(botStreamEvent{Type: "stopped", Session: session})
		case "run.failed":
			msg := "the bot stopped"
			if s, ok := d.Error.(string); ok && s != "" {
				msg = s
			} else if m, ok := d.Error.(map[string]any); ok {
				if s, ok := m["message"].(string); ok {
					msg = s
				}
			}
			return emit(botStreamEvent{Type: "error", Text: msg, Session: session})
		default:
			continue
		}
		if err := emit(ev); err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return emit(botStreamEvent{Type: "done", Session: session})
}

func (h *hermesBot) Jobs(ctx context.Context) ([]botJob, error) {
	var d struct {
		Jobs []map[string]any `json:"jobs"`
	}
	if err := h.do(ctx, "GET", "/api/jobs", nil, &d); err != nil {
		return nil, err
	}
	str := func(m map[string]any, k string) string { s, _ := m[k].(string); return s }
	out := []botJob{}
	for _, j := range d.Jobs {
		name := str(j, "name")
		if name == "" {
			name = str(j, "id")
		}
		out = append(out, botJob{ID: str(j, "id"), Name: name, Schedule: str(j, "schedule_display"),
			Next: str(j, "next_run_at"), Last: str(j, "last_run_at"), Paused: str(j, "state") == "paused"})
	}
	return out, nil
}

func (h *hermesBot) RunJob(ctx context.Context, id string) error {
	return h.do(ctx, "POST", "/api/jobs/"+url.PathEscape(id)+"/run", map[string]any{}, nil)
}

func (h *hermesBot) CreateJob(ctx context.Context, j botJobInput) (botJob, error) {
	var d struct {
		Job map[string]any `json:"job"`
	}
	if err := h.do(ctx, "POST", "/api/jobs", map[string]any{"name": j.Name, "schedule": j.Schedule, "prompt": j.Prompt, "deliver": "local"}, &d); err != nil {
		return botJob{}, err
	}
	id, _ := d.Job["id"].(string)
	sched, _ := d.Job["schedule_display"].(string)
	return botJob{ID: id, Name: j.Name, Schedule: sched}, nil
}

func (h *hermesBot) SetJobPaused(ctx context.Context, id string, paused bool) error {
	action := "/resume"
	if paused {
		action = "/pause"
	}
	return h.do(ctx, "POST", "/api/jobs/"+url.PathEscape(id)+action, map[string]any{}, nil)
}

func (h *hermesBot) DeleteJob(ctx context.Context, id string) error {
	return h.do(ctx, "DELETE", "/api/jobs/"+url.PathEscape(id), nil, nil)
}

// A turn streamed from a session is also a run: Hermes takes its approval,
// its questions and its stop through /v1/runs. Hermes fences an answer to the
// prompt and the execution it belongs to, both read from the run.
type hermesPrompt struct {
	Kind     string   `json:"kind"` // approval | clarify
	ID       string   `json:"prompt_id"`
	Question string   `json:"question"`
	Command  string   `json:"command"`
	Desc     string   `json:"description"`
	Choices  []string `json:"choices"`
}

type hermesRun struct {
	Status     string         `json:"status"`
	Generation *int           `json:"execution_generation"`
	Pending    []hermesPrompt `json:"pending_controls"`
}

func (h *hermesBot) readRun(ctx context.Context, run string) (hermesRun, error) {
	var r hermesRun
	err := h.do(ctx, "GET", "/v1/runs/"+url.PathEscape(run), nil, &r)
	return r, err
}

// respond answers the pending prompt of this kind (the given one, or the only
// one waiting).
func (h *hermesBot) respond(ctx context.Context, run, kind, prompt, field, value string) error {
	r, err := h.readRun(ctx, run)
	if err != nil && kind == "approval" {
		// A Hermes without the run authority takes the choice alone.
		return h.do(ctx, "POST", "/v1/runs/"+url.PathEscape(run)+"/approval", map[string]any{"choice": value}, nil)
	}
	if err != nil {
		return err
	}
	if r.Generation == nil {
		if kind == "approval" {
			return h.do(ctx, "POST", "/v1/runs/"+url.PathEscape(run)+"/approval", map[string]any{"choice": value}, nil)
		}
		return errBotUnsupported
	}
	id := ""
	for _, p := range r.Pending {
		if p.Kind == kind && (prompt == "" || p.ID == prompt) {
			id = p.ID
		}
	}
	if id == "" {
		return errors.New("the bot no longer waits for this answer")
	}
	return h.do(ctx, "POST", "/v1/runs/"+url.PathEscape(run)+"/"+kind,
		map[string]any{"request_id": id, "execution_generation": *r.Generation, field: value}, nil)
}

func (h *hermesBot) Approve(ctx context.Context, run, prompt, choice string) error {
	return h.respond(ctx, run, "approval", prompt, "choice", choice)
}

// Answer replies to a question the bot asked during the turn (its clarify
// tool). An empty answer skips it.
func (h *hermesBot) Answer(ctx context.Context, run, prompt, answer string) error {
	return h.respond(ctx, run, "clarify", prompt, "answer", answer)
}

var hermesQuestionPoll = 1500 * time.Millisecond

// watchQuestions reports the questions a running turn asks. Hermes's session
// stream carries its approvals but not its questions, which only the run
// shows: Loom reads it while the turn lasts.
func (h *hermesBot) watchQuestions(ctx context.Context, run string, emit func(botStreamEvent) error) {
	asked := map[string]bool{}
	tick := time.NewTicker(hermesQuestionPoll)
	defer tick.Stop()
	fails := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		r, err := h.readRun(ctx, run)
		if err != nil {
			if fails++; fails > 5 || errors.Is(err, errBotUnsupported) {
				return
			}
			continue
		}
		fails = 0
		now := map[string]bool{}
		for _, p := range r.Pending {
			if p.Kind != "clarify" {
				continue
			}
			now[p.ID] = true
			if !asked[p.ID] {
				asked[p.ID] = true
				if emit(botStreamEvent{Type: "clarify", Run: run, Prompt: p.ID, Text: truncateRunes(p.Question, 4000), Choices: p.Choices}) != nil {
					return
				}
			}
		}
		for id, open := range asked {
			if open && !now[id] {
				asked[id] = false
				if emit(botStreamEvent{Type: "clarify_done", Run: run, Prompt: id}) != nil {
					return
				}
			}
		}
		if r.Status != "" && r.Status != "started" && r.Status != "running" && r.Status != "queued" && r.Status != "waiting_for_approval" {
			return
		}
	}
}

func (h *hermesBot) Stop(ctx context.Context, run string) error {
	return h.do(ctx, "POST", "/v1/runs/"+url.PathEscape(run)+"/stop", map[string]any{}, nil)
}

// Models lists the providers the bot is signed in to, with their models; the
// one it uses comes first.
func (h *hermesBot) Models(ctx context.Context) (botModels, error) {
	var d struct {
		Model     string `json:"model"`
		Provider  string `json:"provider"`
		Providers []struct {
			Slug          string   `json:"slug"`
			Name          string   `json:"name"`
			Authenticated bool     `json:"authenticated"`
			Current       bool     `json:"is_current"`
			Models        []string `json:"models"`
		} `json:"providers"`
	}
	if err := h.do(ctx, "GET", "/api/model/options", nil, &d); err != nil {
		return botModels{}, err
	}
	out := botModels{Current: botModelRef{Provider: d.Provider, Model: d.Model}, Providers: []botModelGroup{}}
	for _, p := range d.Providers {
		if (!p.Authenticated && !p.Current && p.Slug != d.Provider) || len(p.Models) == 0 {
			continue
		}
		g := botModelGroup{ID: p.Slug, Name: p.Name, Models: p.Models}
		if len(g.Models) > 60 {
			g.Models = g.Models[:60]
		}
		if p.Slug == d.Provider {
			out.Providers = append([]botModelGroup{g}, out.Providers...)
		} else {
			out.Providers = append(out.Providers, g)
		}
	}
	return out, nil
}

func (h *hermesBot) Skills(ctx context.Context) ([]botSkill, error) {
	var d struct {
		Data []botSkill `json:"data"`
	}
	if err := h.do(ctx, "GET", "/v1/skills", nil, &d); err != nil {
		return nil, err
	}
	return d.Data, nil
}

// The hermes command, found in the usual install places of the bot's user.
const hermesFind = `H=$(command -v hermes || ls "$HOME/.local/bin/hermes" "$HOME/.hermes/hermes-agent/.hermes/bin/hermes" 2>/dev/null | head -1); [ -n "$H" ] || { echo "hermes command not found" >&2; exit 127; }; `
const hermesCmd = hermesFind + `"$H" kanban`

func (h *hermesBot) kanban(ctx context.Context, args string, out any) error {
	if h.bot.Machine == "" {
		return errBotUnsupported
	}
	res, err := runMachineCommand(ctx, machineRunArgs{Machine: h.bot.Machine, Command: hermesCmd + " " + args, TimeoutSeconds: 30})
	if err != nil {
		return err
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		return errors.New(lastLine(res.Output))
	}
	text := res.Output
	if i := strings.IndexAny(text, "[{"); i > 0 {
		text = text[i:]
	}
	return json.Unmarshal([]byte(text), out)
}

type hermesTask struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Body      *string  `json:"body"`
	Assignee  *string  `json:"assignee"`
	Status    string   `json:"status"`
	Created   float64  `json:"created_at"`
	Started   *float64 `json:"started_at"`
	Completed *float64 `json:"completed_at"`
	Result    *string  `json:"result"`
	Error     *string  `json:"last_failure_error"`
	Session   *string  `json:"session_id"`
}

func (t hermesTask) toBot() botTask {
	s := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	f := func(p *float64) float64 {
		if p == nil {
			return 0
		}
		return *p
	}
	return botTask{ID: t.ID, Title: t.Title, Body: s(t.Body), Status: t.Status, Created: t.Created,
		Started: f(t.Started), Completed: f(t.Completed), Result: truncateRunes(s(t.Result), 600), Error: s(t.Error), Session: s(t.Session)}
}

func (h *hermesBot) profile() string { return botProfile(h.bot) }

// Each Hermes profile is its own bot. With multiplexed profiles (the default)
// the gateway serves profile p at <base>/p/<p>/ with that profile's own key.
var hermesProfileName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func (h *hermesBot) baseURL() string {
	u := h.bot.URL
	if i := strings.LastIndex(u, "/p/"); i > 0 && !strings.Contains(u[i+3:], "/") {
		return u[:i]
	}
	return u
}

func (h *hermesBot) run(ctx context.Context, script string) (string, error) {
	if h.bot.Machine == "" {
		return "", errBotUnsupported
	}
	res, err := runMachineCommand(ctx, machineRunArgs{Machine: h.bot.Machine, Command: script, TimeoutSeconds: 30})
	if err != nil {
		return "", err
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		return "", errors.New(lastLine(res.Output))
	}
	return res.Output, nil
}

const hermesHome = `R="${HERMES_HOME:-$HOME/.hermes}"; `

// Discover lists the install's profiles: their SOUL.md's first line, their
// profile.yaml (name and description, as the Hermes app reads them) and
// whether they have a picture.
func (h *hermesBot) Discover(ctx context.Context) ([]botFound, error) {
	out, err := h.run(ctx, hermesHome+`[ -f "$R/config.yaml" ] || exit 0; v() { grep -E "^$1=" "$R/.env" 2>/dev/null | tail -1 | cut -d= -f2- | tr -d "\"' "; }; printf 'A\t%s\t%s\t%s\n' "$(v API_SERVER_ENABLED)" "$(v API_SERVER_PORT)" "$(v API_SERVER_HOST)"; for d in "$R" "$R"/profiles/*; do [ -f "$d/config.yaml" ] || continue; n=$(basename "$d"); [ "$d" = "$R" ] && n=default; r=$(awk 'NR>1 && NF && !/^#/ {print; exit}' "$d/SOUL.md" 2>/dev/null | cut -c1-300 | tr '\t' ' '); printf 'P\t%s\t%s\n' "$n" "$r"; [ -f "$d/profile.yaml" ] && printf 'Y\t%s\t%s\n' "$n" "$(head -c 16384 "$d/profile.yaml" | base64 -w0)"; for e in png jpg jpeg webp; do [ -f "$d/assets/avatar.$e" ] && { printf 'G\t%s\tavatar.%s@%s\n' "$n" "$e" "$(stat -c %Y "$d/assets/avatar.$e")"; break; }; done; done`)
	if err != nil {
		return nil, err
	}
	return h.withAddress(parseHermesProfiles(out), out), nil
}

// hermesProfileMeta is what Loom reads of a profile's profile.yaml.
type hermesProfileMeta struct {
	DisplayName string `yaml:"display_name"`
	Description string `yaml:"description"`
	UIMeta      struct {
		Bots struct {
			Title string `yaml:"title"`
		} `yaml:"hermes-bots"`
	} `yaml:"ui_meta"`
}

// Name is the bot's name in the Hermes app: its own title, then display_name.
func (m hermesProfileMeta) Name() string {
	if t := strings.TrimSpace(m.UIMeta.Bots.Title); t != "" {
		return t
	}
	return strings.TrimSpace(m.DisplayName)
}

func (h *hermesBot) profileDir() (string, error) {
	p := h.profile()
	if !hermesProfileName.MatchString(p) {
		return "", errors.New("invalid profile name")
	}
	if p == "default" {
		return `"$R"`, nil
	}
	return `"$R/profiles/` + p + `"`, nil
}

// SetIdentity writes the bot's name and description into its profile.yaml,
// the file the Hermes app reads, keeping every other field. The write is
// atomic, like Hermes's own.
func (h *hermesBot) SetIdentity(ctx context.Context, name, description string) error {
	dir, err := h.profileDir()
	if err != nil {
		return err
	}
	out, err := h.run(ctx, hermesHome+`d=`+dir+`; [ -d "$d" ] || { echo "profile not found" >&2; exit 1; }; [ -f "$d/profile.yaml" ] && head -c 65536 "$d/profile.yaml" | base64 -w0; true`)
	if err != nil {
		return err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(out))
	if err != nil {
		return err
	}
	data, err := setHermesIdentity(raw, name, description)
	if err != nil {
		return err
	}
	_, err = h.run(ctx, hermesHome+`d=`+dir+`; t="$d/.profile.yaml.loom"; printf '%s' `+shellQuote(base64.StdEncoding.EncodeToString(data))+` | base64 -d > "$t" && mv -f "$t" "$d/profile.yaml"`)
	return err
}

// setHermesIdentity edits profile.yaml in place: display_name, description
// (marked as written by a person), and the Hermes app's own title when it
// has one, so the app shows the new name.
func setHermesIdentity(raw []byte, name, description string) ([]byte, error) {
	var doc yaml.Node
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return nil, errors.New("the bot's profile.yaml could not be read")
		}
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("the bot's profile.yaml is not a mapping")
	}
	set := func(m *yaml.Node, key string, v *yaml.Node) {
		for i := 0; i+1 < len(m.Content); i += 2 {
			if m.Content[i].Value == key {
				m.Content[i+1] = v
				return
			}
		}
		m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, v)
	}
	get := func(m *yaml.Node, key string) *yaml.Node {
		for i := 0; i+1 < len(m.Content); i += 2 {
			if m.Content[i].Value == key {
				return m.Content[i+1]
			}
		}
		return nil
	}
	str := func(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }
	set(root, "display_name", str(strings.TrimSpace(name)))
	set(root, "description", str(strings.TrimSpace(description)))
	set(root, "description_auto", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "false"})
	if ui := get(root, "ui_meta"); ui != nil && ui.Kind == yaml.MappingNode {
		if bots := get(ui, "hermes-bots"); bots != nil && bots.Kind == yaml.MappingNode {
			if t := get(bots, "title"); t != nil && strings.TrimSpace(t.Value) != "" {
				set(bots, "title", str(strings.TrimSpace(name)))
			}
		}
	}
	return yaml.Marshal(&doc)
}

// Picture reads the profile's assets/avatar.* (at most 2 MB).
func (h *hermesBot) Picture(ctx context.Context) ([]byte, string, error) {
	dir, err := h.profileDir()
	if err != nil {
		return nil, "", err
	}
	out, err := h.run(ctx, hermesHome+`for e in png jpg jpeg webp; do f=`+dir+`/assets/avatar.$e; [ -f "$f" ] || continue; [ "$(wc -c < "$f")" -le 2097152 ] || exit 1; printf '%s\n' "$e"; base64 -w0 "$f"; exit 0; done; exit 1`)
	if err != nil {
		return nil, "", err
	}
	ext, b64, _ := strings.Cut(strings.TrimSpace(out), "\n")
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, "", err
	}
	mime := map[string]string{"png": "image/png", "jpg": "image/jpeg", "jpeg": "image/jpeg", "webp": "image/webp"}[strings.TrimSpace(ext)]
	if mime == "" {
		return nil, "", errors.New("unknown picture type")
	}
	return data, mime, nil
}

// withAddress sets each profile's API address and whether Loom can reach it,
// from the install's API settings (the A line of Discover).
func (h *hermesBot) withAddress(found []botFound, out string) []botFound {
	enabled, port, host := "", "", ""
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Split(strings.TrimRight(line, "\r"), "\t"); len(f) == 4 && f[0] == "A" {
			enabled, port, host = strings.ToLower(f[1]), f[2], f[3]
		}
	}
	if _, err := strconv.Atoi(port); err != nil {
		port = "8642"
	}
	machineHost := h.bot.URL
	if u, err := url.Parse(h.bot.URL); err == nil && u.Hostname() != "" {
		machineHost = u.Hostname()
	}
	base := "http://" + machineHost + ":" + port
	ready, note := true, ""
	switch {
	case enabled != "true" && enabled != "1" && enabled != "yes":
		ready, note = false, "api_off"
	case h.bot.Machine != "local" && (host == "" || host == "127.0.0.1" || host == "localhost"):
		ready, note = false, "api_local"
	}
	if h.bot.Machine == "local" {
		base = "http://127.0.0.1:" + port
	}
	for i := range found {
		found[i].URL = base
		if found[i].Profile != "default" {
			found[i].URL = base + "/p/" + found[i].Profile
		}
		found[i].Ready, found[i].Note = ready, note
	}
	return found
}

func parseHermesProfiles(out string) []botFound {
	var found []botFound
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(strings.TrimRight(line, "\r"), "\t", 3)
		if len(f) < 2 || f[0] != "P" || !hermesProfileName.MatchString(f[1]) {
			continue
		}
		role := ""
		if len(f) == 3 {
			role = truncateRunes(strings.TrimSpace(f[2]), 200)
		}
		found = append(found, botFound{Profile: f[1], Role: role})
	}
	// Y: the profile.yaml (base64); G: its picture, with a version.
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(strings.TrimRight(line, "\r"), "\t", 3)
		if len(f) != 3 || (f[0] != "Y" && f[0] != "G") {
			continue
		}
		for i := range found {
			if found[i].Profile != f[1] {
				continue
			}
			if f[0] == "G" {
				found[i].Picture = truncateRunes(strings.TrimSpace(f[2]), 80)
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(f[2]))
			var m hermesProfileMeta
			if err != nil || yaml.Unmarshal(raw, &m) != nil {
				continue
			}
			found[i].Name = truncateRunes(m.Name(), 60)
			if d := strings.TrimSpace(m.Description); d != "" {
				found[i].Role = truncateRunes(d, 200)
			}
		}
	}
	return found
}

// Connect gives the profile an API key when it has none (Hermes refuses a
// profile without its own key) and returns it. The key goes
// from the bot's machine to the Loom server only.
func (h *hermesBot) Connect(ctx context.Context, profile string) (string, error) {
	if !hermesProfileName.MatchString(profile) {
		return "", errors.New("invalid profile name")
	}
	env := `"$R/profiles/` + profile + `/.env"`
	if profile == "default" {
		env = `"$R/.env"`
	}
	out, err := h.run(ctx, hermesHome+`E=`+env+`; [ -d "$(dirname "$E")" ] || { echo "profile not found" >&2; exit 1; }; touch "$E"; chmod 600 "$E"; K=$(grep -E '^API_SERVER_KEY=' "$E" | tail -1 | cut -d= -f2- | tr -d "\"' "); if [ -z "$K" ]; then K=$(head -c 48 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | cut -c1-40); printf '\n# Loom bots\nAPI_SERVER_KEY=%s\n' "$K" >> "$E"; fi; printf 'KEY=%s\n' "$K"`)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		if k, ok := strings.CutPrefix(strings.TrimSpace(line), "KEY="); ok && k != "" {
			return k, nil
		}
	}
	return "", errors.New("the bot's key could not be read")
}

func (h *hermesBot) Tasks(ctx context.Context) ([]botTask, error) {
	var list []hermesTask
	if err := h.kanban(ctx, "list --json", &list); err != nil {
		return nil, err
	}
	out := []botTask{}
	for _, t := range list {
		if t.Assignee != nil && *t.Assignee != h.profile() {
			continue
		}
		out = append(out, t.toBot())
	}
	return out, nil
}

// AddTask puts an objective on the board for the bot's profile, in goal mode:
// Hermes keeps working on it until its judge says it is done.
func (h *hermesBot) AddTask(ctx context.Context, title, body string) (botTask, error) {
	args := "create " + shellQuote(title) + " --assignee " + shellQuote(h.profile()) + " --goal --json"
	if body != "" {
		args += " --body " + shellQuote(body)
	}
	var t hermesTask
	if err := h.kanban(ctx, args, &t); err != nil {
		return botTask{}, err
	}
	return t.toBot(), nil
}

// Create makes a new bot in Hermes itself: a profile cloned from the
// install's default profile (model, keys, skills; not its chat channels),
// whose SOUL.md starts with the role. Hermes owns the bot; Loom then only
// connects to it like any other profile.
func (h *hermesBot) Create(ctx context.Context, name, role string) (string, error) {
	profile := hermesSlug(name)
	if !hermesProfileName.MatchString(profile) || profile == "default" {
		return "", errors.New("choose another name")
	}
	soul := "# " + name + "\n\n" + role + "\n"
	script := hermesHome + hermesFind + `[ -e "$R/profiles/` + profile + `" ] && { echo "a Hermes bot already has this name" >&2; exit 1; }; "$H" profile create ` + profile + ` --clone-from default --no-alias --description ` + shellQuote(truncateRunes(role, 200)) + ` >/dev/null || exit 1`
	if strings.TrimSpace(role) != "" {
		script += `; printf '%s' ` + shellQuote(soul) + ` > "$R/profiles/` + profile + `/SOUL.md"`
	}
	if _, err := h.run(ctx, script); err != nil {
		return "", err
	}
	return profile, nil
}

// hermesSlug turns a display name into a Hermes profile name.
func hermesSlug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == 'é' || r == 'è' || r == 'ê' || r == 'ë':
			b.WriteByte('e')
		case r == 'à' || r == 'â':
			b.WriteByte('a')
		case r == 'ç':
			b.WriteByte('c')
		case r == 'î' || r == 'ï':
			b.WriteByte('i')
		case r == 'ô':
			b.WriteByte('o')
		case r == 'ù' || r == 'û' || r == 'ü':
			b.WriteByte('u')
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	return s
}
