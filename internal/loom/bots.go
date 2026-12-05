package loom

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/web"
)

// Bots are always-on assistants that run on their own machine with their own
// engine (Hermes Agent first). Loom does not replace them: it keeps a list of
// bots, holds each bot's API key server-side and relays the bot's own API to
// one generic page. Each kind of bot is an adapter that maps its API onto the
// shapes below, so the page never depends on one bot engine.

// Bot is one connected bot. The key lives in the sealed secret store.
type Bot struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	URL     string    `json:"url"`
	Machine string    `json:"machine,omitempty"` // Loom machine running the bot (enables board and goals)
	Profile string    `json:"profile,omitempty"` // engine profile that takes the bot's tasks
	Role    string    `json:"role,omitempty"`
	Avatar  BotAvatar `json:"avatar"`
	// Picture names the bot's own image in its engine (a Hermes profile's
	// assets/avatar.png) with a version, when it has one.
	Picture string `json:"picture,omitempty"`
	Created int64  `json:"created"`
}

// BotAvatar describes the generated mark: a seed picks the pattern, the
// person may change it or choose a glyph.
type BotAvatar struct {
	Seed  int    `json:"seed"`
	Glyph string `json:"glyph,omitempty"`
}

type botStatus struct {
	Online     bool              `json:"online"`
	Version    string            `json:"version,omitempty"`
	State      string            `json:"state,omitempty"`
	Model      string            `json:"model,omitempty"`
	ActiveRuns int               `json:"active_runs"`
	Channels   []botChannel      `json:"channels"`
	Checks     map[string]string `json:"checks,omitempty"`
	Error      string            `json:"error,omitempty"`
}

type botChannel struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

type botSession struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Source     string  `json:"source"`
	Model      string  `json:"model,omitempty"`
	Preview    string  `json:"preview,omitempty"`
	Started    float64 `json:"started"`
	LastActive float64 `json:"last_active"`
	Ended      float64 `json:"ended,omitempty"`
	Messages   int     `json:"messages"`
	Tools      int     `json:"tools"`
	Tokens     int64   `json:"tokens"`
}

type botMessage struct {
	Role  string       `json:"role"` // user | assistant
	Text  string       `json:"text"`
	Tools []botToolUse `json:"tools,omitempty"`
	At    float64      `json:"at"`
}

type botToolUse struct {
	Name    string `json:"name"`
	Preview string `json:"preview,omitempty"`
	Failed  bool   `json:"failed,omitempty"`
}

type botJob struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Schedule string `json:"schedule,omitempty"`
	Next     string `json:"next,omitempty"`
	Last     string `json:"last,omitempty"`
	Paused   bool   `json:"paused,omitempty"`
}

type botSkill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Category    string `json:"category,omitempty"`
}

// botTask is one objective the bot works on by itself.
type botTask struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Body      string  `json:"body,omitempty"`
	Status    string  `json:"status"` // todo | ready | running | blocked | review | done
	Created   float64 `json:"created"`
	Started   float64 `json:"started,omitempty"`
	Completed float64 `json:"completed,omitempty"`
	Result    string  `json:"result,omitempty"`
	Error     string  `json:"error,omitempty"`
	Session   string  `json:"session,omitempty"`
}

// botStreamEvent is what the page receives while the bot answers.
type botStreamEvent struct {
	// delta | commentary | tool | tool_done | run | approval | approval_done |
	// clarify | clarify_done | session | stopped | done | error
	Type    string   `json:"type"`
	Text    string   `json:"text,omitempty"`
	Name    string   `json:"name,omitempty"`
	Preview string   `json:"preview,omitempty"`
	Failed  bool     `json:"failed,omitempty"`
	Session string   `json:"session,omitempty"`
	Run     string   `json:"run,omitempty"`     // the turn's id, for approval and stop
	Command string   `json:"command,omitempty"` // what an approval is about
	Choices []string `json:"choices,omitempty"` // once | session | always | deny, or a question's answers
	Prompt  string   `json:"prompt,omitempty"`  // the approval or question being asked
}

// botSendOptions are the per-message choices of the composer.
type botSendOptions struct {
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"`
}

var errBotUnsupported = errors.New("not supported by this bot")

type botAdapter interface {
	Status(ctx context.Context) botStatus
	Sessions(ctx context.Context, limit int) ([]botSession, error)
	CreateSession(ctx context.Context, title string) (string, error)
	Messages(ctx context.Context, session string) ([]botMessage, error)
	Send(ctx context.Context, session, text string, opts botSendOptions, emit func(botStreamEvent) error) error
	Jobs(ctx context.Context) ([]botJob, error)
	RunJob(ctx context.Context, id string) error
	Skills(ctx context.Context) ([]botSkill, error)
	Tasks(ctx context.Context) ([]botTask, error)
	AddTask(ctx context.Context, title, body string) (botTask, error)
}

// botRunControl answers a running turn: an approval it waits for, a
// question it asks, or stop.
type botRunControl interface {
	Approve(ctx context.Context, run, prompt, choice string) error
	Answer(ctx context.Context, run, prompt, answer string) error
	Stop(ctx context.Context, run string) error
}

// botModelPicker lists the models the bot can answer with.
type botModelPicker interface {
	Models(ctx context.Context) (botModels, error)
}

type botModels struct {
	Current   botModelRef     `json:"current"`
	Providers []botModelGroup `json:"providers"`
}

type botModelRef struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

type botModelGroup struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Models []string `json:"models"`
}

// botJobAdmin manages the bot's scheduled tasks.
type botJobAdmin interface {
	CreateJob(ctx context.Context, j botJobInput) (botJob, error)
	SetJobPaused(ctx context.Context, id string, paused bool) error
	DeleteJob(ctx context.Context, id string) error
}

type botJobInput struct {
	Name     string `json:"name"`
	Schedule string `json:"schedule"`
	Prompt   string `json:"prompt"`
}

// botIdentity is an engine that keeps the bot's name, description and
// picture itself: Loom shows them and writes changes back there.
type botIdentity interface {
	SetIdentity(ctx context.Context, name, description string) error
	Picture(ctx context.Context) ([]byte, string, error)
}

// botDiscoverer is an engine that hosts several bots in one install (Hermes
// profiles): Loom finds the ones not connected yet and connects them.
type botDiscoverer interface {
	Discover(ctx context.Context) ([]botFound, error)
	// Connect returns the bot's API key, giving it one when it has none.
	Connect(ctx context.Context, profile string) (key string, err error)
}

// botCreator is an engine that can make a new bot in its own install. The
// engine owns the new bot; Loom connects to it afterwards.
type botCreator interface {
	Create(ctx context.Context, name, role string) (profile string, err error)
}

// botFound is a bot of a connected install that Loom does not show yet.
type botFound struct {
	Kind        string `json:"kind"`
	Machine     string `json:"machine"`
	MachineName string `json:"machine_name,omitempty"`
	Profile     string `json:"profile"`
	Name        string `json:"name,omitempty"` // the engine's display name
	Role        string `json:"role,omitempty"`
	Picture     string `json:"picture,omitempty"`
	URL         string `json:"url"`
	Ready       bool   `json:"ready"`          // its API answers from Loom's side
	Note        string `json:"note,omitempty"` // why not: api_off | api_local
}

// botInstall is an engine install found on a Loom machine; new bots are
// created there.
type botInstall struct {
	Kind        string `json:"kind"`
	Machine     string `json:"machine"`
	MachineName string `json:"machine_name,omitempty"`
	Ready       bool   `json:"ready"`
	Note        string `json:"note,omitempty"`
	Profiles    int    `json:"profiles"` // the bots it runs there
}

// botKind describes one kind of bot engine Loom can connect.
type botKind struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	DefaultPort int    `json:"default_port"`
	Docs        string `json:"docs,omitempty"`
	CanCreate   bool   `json:"can_create"` // new bots are made by the engine itself
	open        func(b Bot, key string) botAdapter
}

var botKinds = []botKind{
	{ID: "hermes", Label: "Hermes Agent", DefaultPort: 8642, Docs: "https://hermes-agent.nousresearch.com/docs/user-guide/features/api-server", CanCreate: true, open: newHermesBot},
}

func findBotKind(id string) (botKind, bool) {
	for _, k := range botKinds {
		if k.ID == id {
			return k, true
		}
	}
	return botKind{}, false
}

const botsKey = "bots"

var botsMu sync.Mutex

func loadBots() []Bot {
	var out []Bot
	getJSON(bkState, botsKey, &out)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created < out[j].Created })
	return out
}

func findBot(id string) (Bot, bool) {
	for _, b := range loadBots() {
		if b.ID == id {
			return b, true
		}
	}
	return Bot{}, false
}

func botSecretID(id string) string { return "bot-" + id }

func openBot(b Bot) (botAdapter, error) {
	kind, ok := findBotKind(b.Kind)
	if !ok {
		return nil, errors.New("unknown bot kind " + b.Kind)
	}
	key, _ := readProviderSecret(botSecretID(b.ID))
	if b.Machine == "" {
		b.Machine = botMachineFor(b.URL)
	}
	return kind.open(b, key), nil
}

func validBotURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("the address must look like http://host:port")
	}
	return raw, nil
}

func botSlug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 24 {
		s = s[:24]
	}
	if s == "" {
		s = "bot"
	}
	return s + "-" + strings.ToLower(randomID(3))
}

type botSaveRequest struct {
	Bot
	Key string `json:"key"`
}

// saveBot creates or updates a bot. A new bot must answer before it is kept.
func saveBot(ctx context.Context, req botSaveRequest) (Bot, error) {
	botsMu.Lock()
	defer botsMu.Unlock()
	bots := loadBots()
	idx := -1
	for i, b := range bots {
		if req.ID != "" && b.ID == req.ID {
			idx = i
		}
	}
	var b Bot
	if idx >= 0 {
		b = bots[idx]
	} else {
		if req.ID != "" {
			return Bot{}, errors.New("unknown bot")
		}
		b = Bot{Kind: req.Kind, Picture: req.Picture, Created: time.Now().Unix()}
		b.Avatar.Seed = int(time.Now().UnixNano() % 100000)
	}
	if _, ok := findBotKind(b.Kind); !ok {
		return Bot{}, errors.New("choose a kind of bot")
	}
	if name := strings.TrimSpace(req.Name); name != "" {
		b.Name = truncateRunes(name, 60)
	}
	if b.Name == "" {
		return Bot{}, errors.New("the bot needs a name")
	}
	if req.URL != "" || idx < 0 {
		u, err := validBotURL(req.URL)
		if err != nil {
			return Bot{}, err
		}
		b.URL = u
	}
	if m := strings.TrimSpace(req.Machine); m != "" || idx < 0 {
		b.Machine = m
	}
	if b.Machine == "" {
		b.Machine = botMachineFor(b.URL)
	}
	if p := strings.TrimSpace(req.Profile); p != "" || idx < 0 {
		b.Profile = p
	}
	b.Role = truncateRunes(strings.TrimSpace(req.Role), 200)
	// A bot whose engine keeps its identity (a Hermes profile) is renamed
	// there: Loom never keeps a name of its own for it.
	if idx >= 0 && (b.Name != bots[idx].Name || b.Role != bots[idx].Role) && b.Machine != "" {
		key, _ := readProviderSecret(botSecretID(b.ID))
		kind, _ := findBotKind(b.Kind)
		if id, ok := kind.open(b, key).(botIdentity); ok {
			if err := id.SetIdentity(ctx, b.Name, b.Role); err != nil {
				return Bot{}, err
			}
		}
	}
	if req.Avatar.Seed != 0 || req.Avatar.Glyph != "" {
		b.Avatar = BotAvatar{Seed: req.Avatar.Seed, Glyph: truncateRunes(strings.TrimSpace(req.Avatar.Glyph), 2)}
	}
	key := strings.TrimSpace(req.Key)
	if idx < 0 || key != "" || req.URL != "" {
		if key == "" {
			key, _ = readProviderSecret(botSecretID(b.ID))
		}
		kind, _ := findBotKind(b.Kind)
		st := kind.open(b, key).Status(ctx)
		if !st.Online {
			msg := st.Error
			if msg == "" {
				msg = "the bot does not answer"
			}
			return Bot{}, errors.New(msg)
		}
	}
	if idx < 0 {
		b.ID = botSlug(b.Name)
		bots = append(bots, b)
	} else {
		bots[idx] = b
	}
	if key != "" {
		if err := sealProviderSecret(botSecretID(b.ID), key); err != nil {
			return Bot{}, err
		}
	}
	return b, putJSON(bkState, botsKey, bots)
}

func deleteBot(id string) error {
	botsMu.Lock()
	defer botsMu.Unlock()
	bots := loadBots()
	out := bots[:0]
	found := false
	for _, b := range bots {
		if b.ID == id {
			found = true
			continue
		}
		out = append(out, b)
	}
	if !found {
		return errors.New("unknown bot")
	}
	_ = deleteProviderSecret(botSecretID(id))
	deleteBotSync(id) // its gateway key stops working
	return putJSON(bkState, botsKey, out)
}

func registerBotRoutes(api func(string, http.HandlerFunc)) {
	api("/api/bots", handleBots)
	api("/api/bots/save", handleBotSave)
	api("/api/bots/delete", handleBotDelete)
	api("/api/bots/discover", handleBotDiscover)
	api("/api/bots/connect", handleBotConnect)
	api("/api/bots/create", handleBotCreate)
	api("/api/bots/{id}/overview", withBot(handleBotOverview))
	api("/api/bots/{id}/sessions", withBot(handleBotSessions))
	api("/api/bots/{id}/sessions/{sid}/messages", withBot(handleBotMessages))
	api("/api/bots/{id}/sessions/{sid}/send", withBot(handleBotSend))
	api("/api/bots/{id}/tasks", withBot(handleBotTasks))
	api("/api/bots/{id}/jobs/{jid}/run", withBot(handleBotJobRun))
	api("/api/bots/{id}/jobs", withBot(handleBotJobCreate))
	api("/api/bots/{id}/jobs/{jid}/{action}", withBot(handleBotJobAction))
	api("/api/bots/{id}/runs/{run}/{action}", withBot(handleBotRunAction))
	api("/api/bots/{id}/models", withBot(handleBotModels))
	api("/api/bots/{id}/picture", withBot(handleBotPicture))
	api("/api/bots/{id}/sync", withBot(handleBotSync))
	api("/api/bots/{id}/sync/link", withBot(handleBotSyncLink))
	api("/api/bots/{id}/sync/run", withBot(handleBotSyncRun))
	api("/api/bots/{id}/soul", withBot(handleBotSoul))
	startBotSyncLoop()
}

type botHandler func(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter)

func withBot(next botHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, ok := findBot(r.PathValue("id"))
		if !ok {
			sendJSON(w, 404, map[string]any{"ok": false, "error": "unknown bot"})
			return
		}
		a, err := openBot(b)
		if err != nil {
			sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		next(w, r, b, a)
	}
}

func botError(w http.ResponseWriter, err error) {
	code := 502
	if errors.Is(err, errBotUnsupported) {
		code = 501
	}
	sendJSON(w, code, map[string]any{"ok": false, "error": err.Error()})
}

// GET /api/bots → bots with their live status, and the kinds Loom can add.
func handleBots(w http.ResponseWriter, r *http.Request) {
	bots := loadBots()
	// Sync says, without reaching the bot, how it uses Loom: its tools only
	// or a local copy too, and whether it has its own key.
	type syncSummary struct {
		Mode   string `json:"mode"`
		OwnKey bool   `json:"own_key"`
	}
	type row struct {
		Bot
		Status botStatus   `json:"status"`
		Sync   syncSummary `json:"sync"`
	}
	rows := make([]row, len(bots))
	var wg sync.WaitGroup
	for i, b := range bots {
		rows[i].Bot = b
		bs := loadBotSync(b.ID)
		rows[i].Sync = syncSummary{Mode: bs.Mode, OwnKey: bs.TokenHash != ""}
		wg.Add(1)
		go func(i int, b Bot) {
			defer wg.Done()
			a, err := openBot(b)
			if err != nil {
				rows[i].Status = botStatus{Error: err.Error()}
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
			defer cancel()
			rows[i].Status = a.Status(ctx)
		}(i, b)
	}
	wg.Wait()
	sendJSON(w, 200, map[string]any{"ok": true, "bots": rows, "kinds": botKinds})
}

func handleBotSave(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req botSaveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	b, err := saveBot(ctx, req)
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "bot": b})
}

func handleBotDelete(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	// The bot's own gateway key stops working: take it out of the bot's
	// settings too, so the bot does not keep calling with it.
	if b, ok := findBot(req.ID); ok && loadBotSync(b.ID).TokenHash != "" {
		if a, err := openBot(b); err == nil {
			if link, ok := a.(botLoomLink); ok && b.Machine != "" {
				ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
				_ = link.LinkLoom(ctx, "", "")
				cancel()
			}
		}
	}
	if err := deleteBot(req.ID); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

// botOverview is the side sheet: what the bot is doing, its objectives and
// the time it spent on its own.
type botOverview struct {
	Status   botStatus    `json:"status"`
	Current  *botSession  `json:"current,omitempty"`
	Recent   []botSession `json:"recent"`
	Tasks    []botTask    `json:"tasks"`
	Jobs     []botJob     `json:"jobs"`
	Skills   int          `json:"skills"`
	Time     botTime      `json:"time"`
	Missing  []string     `json:"missing,omitempty"` // parts the bot could not give
	Unlinked bool         `json:"unlinked,omitempty"`
	// MachineName is the Loom machine running the bot, as the person named it.
	MachineName string `json:"machine_name,omitempty"`
}

type botTime struct {
	Today     float64 `json:"today"`
	Week      float64 `json:"week"`
	Sessions  int     `json:"sessions_week"`
	ToolCalls int     `json:"tools_week"`
	Tokens    int64   `json:"tokens_week"`
}

// botWorkTime sums the active span of each session over the last day and week.
func botWorkTime(list []botSession, now time.Time) botTime {
	var t botTime
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	weekStart := now.Add(-7 * 24 * time.Hour)
	for _, s := range list {
		// The last message, not the end of the session: an idle session can
		// stay open for hours without the bot working.
		start := s.Started
		end := s.LastActive
		if end == 0 {
			end = s.Ended
		}
		if end <= start {
			continue
		}
		clip := func(from time.Time) float64 {
			a := max(start, float64(from.Unix()))
			return max(0, end-a)
		}
		if w := clip(weekStart); w > 0 {
			t.Week += w
			t.Sessions++
			t.ToolCalls += s.Tools
			t.Tokens += s.Tokens
		}
		t.Today += clip(dayStart)
	}
	return t
}

func handleBotOverview(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	out := botOverview{Recent: []botSession{}, Tasks: []botTask{}, Jobs: []botJob{}}
	for _, m := range botScanMachines() {
		if m.ID == b.Machine && b.Machine != "" {
			out.MachineName = m.Name
		}
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	miss := func(part string, err error) {
		if err != nil {
			mu.Lock()
			out.Missing = append(out.Missing, part)
			mu.Unlock()
		}
	}
	var sessions []botSession
	wg.Add(5)
	go func() { defer wg.Done(); out.Status = a.Status(ctx) }()
	go func() {
		defer wg.Done()
		var err error
		sessions, err = a.Sessions(ctx, 100)
		miss("sessions", err)
	}()
	go func() {
		defer wg.Done()
		tasks, err := a.Tasks(ctx)
		if errors.Is(err, errBotUnsupported) {
			mu.Lock()
			out.Unlinked = true
			mu.Unlock()
			return
		}
		miss("tasks", err)
		if tasks != nil {
			out.Tasks = tasks
		}
	}()
	go func() {
		defer wg.Done()
		jobs, err := a.Jobs(ctx)
		miss("jobs", err)
		if jobs != nil {
			out.Jobs = jobs
		}
	}()
	go func() {
		defer wg.Done()
		skills, err := a.Skills(ctx)
		miss("skills", err)
		out.Skills = len(skills)
	}()
	wg.Wait()
	now := time.Now()
	out.Time = botWorkTime(sessions, now)
	for i := range sessions {
		s := sessions[i]
		if s.Ended == 0 && out.Current == nil && out.Status.ActiveRuns > 0 {
			out.Current = &s
		}
		if len(out.Recent) < 6 {
			out.Recent = append(out.Recent, s)
		}
	}
	sendJSON(w, 200, map[string]any{"ok": true, "bot": b, "overview": out})
}

// GET lists the bot's sessions; POST {title} opens a new one.
func handleBotSessions(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	if r.Method == http.MethodPost {
		var req struct {
			Title string `json:"title"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		id, err := a.CreateSession(r.Context(), truncateRunes(strings.TrimSpace(req.Title), 80))
		if err != nil {
			botError(w, err)
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "id": id})
		return
	}
	list, err := a.Sessions(r.Context(), 100)
	if err != nil {
		botError(w, err)
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "sessions": list})
}

func handleBotMessages(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	list, err := a.Messages(r.Context(), r.PathValue("sid"))
	if err != nil {
		botError(w, err)
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "messages": list})
}

// POST {text} → SSE of botStreamEvent until the bot finished its answer.
func handleBotSend(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Text string `json:"text"`
		botSendOptions
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	text := strings.TrimSpace(req.Text)
	if text == "" {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "empty message"})
		return
	}
	flusher, _ := w.(http.Flusher)
	web.SSEHeaders(w, "no-cache")
	w.WriteHeader(200)
	mu, stop := web.SSEHeartbeat(w, flusher)
	defer stop()
	emit := func(ev botStreamEvent) error {
		data, _ := json.Marshal(ev)
		return web.WriteSSE(w, flusher, mu, data)
	}
	if err := a.Send(r.Context(), r.PathValue("sid"), text, req.botSendOptions, emit); err != nil && r.Context().Err() == nil {
		_ = emit(botStreamEvent{Type: "error", Text: err.Error()})
	}
}

// GET lists the bot's objectives; POST {title, body} gives it a new one.
func handleBotTasks(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	if r.Method == http.MethodPost {
		var req struct {
			Title string `json:"title"`
			Body  string `json:"body"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		title := truncateRunes(strings.TrimSpace(req.Title), 200)
		if title == "" {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "the objective needs a title"})
			return
		}
		t, err := a.AddTask(r.Context(), title, truncateRunes(strings.TrimSpace(req.Body), 4000))
		if err != nil {
			botError(w, err)
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "task": t})
		return
	}
	list, err := a.Tasks(r.Context())
	if err != nil {
		botError(w, err)
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "tasks": list})
}

func handleBotJobRun(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	if err := a.RunJob(r.Context(), r.PathValue("jid")); err != nil {
		botError(w, err)
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

// POST {name, schedule, prompt} adds a scheduled task.
func handleBotJobCreate(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	ja, ok := a.(botJobAdmin)
	if !ok {
		botError(w, errBotUnsupported)
		return
	}
	var req botJobInput
	_ = json.NewDecoder(r.Body).Decode(&req)
	req.Name = truncateRunes(strings.TrimSpace(req.Name), 120)
	req.Schedule = truncateRunes(strings.TrimSpace(req.Schedule), 120)
	req.Prompt = truncateRunes(strings.TrimSpace(req.Prompt), 8000)
	if req.Name == "" || req.Schedule == "" || req.Prompt == "" {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "a scheduled task needs a name, a schedule and what to do"})
		return
	}
	j, err := ja.CreateJob(r.Context(), req)
	if err != nil {
		botError(w, err)
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "job": j})
}

// POST /api/bots/{id}/jobs/{jid}/{pause|resume|delete}
func handleBotJobAction(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	ja, ok := a.(botJobAdmin)
	if !ok {
		botError(w, errBotUnsupported)
		return
	}
	id := r.PathValue("jid")
	var err error
	switch r.PathValue("action") {
	case "pause", "resume":
		err = ja.SetJobPaused(r.Context(), id, r.PathValue("action") == "pause")
	case "delete":
		err = ja.DeleteJob(r.Context(), id)
	default:
		sendJSON(w, 404, map[string]any{"ok": false, "error": "unknown action"})
		return
	}
	if err != nil {
		botError(w, err)
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

// POST /api/bots/{id}/runs/{run}/approval {prompt, choice}, /clarify
// {prompt, answer} or /stop answers a turn in progress.
func handleBotRunAction(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	rc, ok := a.(botRunControl)
	if !ok {
		botError(w, errBotUnsupported)
		return
	}
	run := r.PathValue("run")
	var err error
	switch r.PathValue("action") {
	case "approval":
		var req struct {
			Prompt string `json:"prompt"`
			Choice string `json:"choice"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Choice {
		case "once", "session", "always", "deny":
		default:
			sendJSON(w, 400, map[string]any{"ok": false, "error": "unknown choice"})
			return
		}
		err = rc.Approve(r.Context(), run, req.Prompt, req.Choice)
	case "clarify":
		var req struct {
			Prompt string `json:"prompt"`
			Answer string `json:"answer"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req)
		if req.Prompt == "" {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "which question?"})
			return
		}
		err = rc.Answer(r.Context(), run, req.Prompt, truncateRunes(req.Answer, 8000))
	case "stop":
		err = rc.Stop(r.Context(), run)
	default:
		sendJSON(w, 404, map[string]any{"ok": false, "error": "unknown action"})
		return
	}
	if err != nil {
		botError(w, err)
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

func handleBotModels(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	mp, ok := a.(botModelPicker)
	if !ok {
		botError(w, errBotUnsupported)
		return
	}
	m, err := mp.Models(r.Context())
	if err != nil {
		botError(w, err)
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "models": m})
}

// The bot's own picture, read from its engine and kept a while in memory.
var botPictures = struct {
	sync.Mutex
	m map[string]botPictureEntry
}{m: map[string]botPictureEntry{}}

type botPictureEntry struct {
	version, mime string
	data          []byte
}

func handleBotPicture(w http.ResponseWriter, r *http.Request, b Bot, a botAdapter) {
	if b.Picture == "" {
		http.NotFound(w, r)
		return
	}
	botPictures.Lock()
	e, ok := botPictures.m[b.ID]
	botPictures.Unlock()
	if !ok || e.version != b.Picture {
		id, isID := a.(botIdentity)
		if !isID {
			http.NotFound(w, r)
			return
		}
		data, mime, err := id.Picture(r.Context())
		if err != nil {
			http.NotFound(w, r)
			return
		}
		e = botPictureEntry{version: b.Picture, mime: mime, data: data}
		botPictures.Lock()
		botPictures.m[b.ID] = e
		botPictures.Unlock()
	}
	w.Header().Set("Content-Type", e.mime)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(e.data)
}

func botProfile(b Bot) string {
	if b.Profile == "" {
		return "default"
	}
	return b.Profile
}

// Bots are found on Loom's machines: each engine that can host several bots
// looks for its installs there (Hermes in the machine user's home). Nothing
// has to be connected first. One look per machine, kept a minute.
var botScan struct {
	sync.Mutex
	at       time.Time
	installs []botInstall
	found    []botFound
}

type scanMachine struct{ ID, Name, Host string }

func botScanMachines() []scanMachine {
	list := []scanMachine{{ID: "local", Name: "local", Host: "127.0.0.1"}}
	for _, m := range loadRemoteMachines() {
		if m.Host != "" {
			list = append(list, scanMachine{ID: m.ID, Name: m.Name, Host: m.Host})
		}
	}
	return list
}

// scanAdapter opens an engine at a machine before any bot of it is connected.
func scanAdapter(kind botKind, m scanMachine) (botDiscoverer, bool) {
	d, ok := kind.open(Bot{Kind: kind.ID, Machine: m.ID, URL: "http://" + m.Host}, "").(botDiscoverer)
	return d, ok
}

func scanBots(ctx context.Context, fresh bool) ([]botInstall, []botFound) {
	botScan.Lock()
	defer botScan.Unlock()
	if !fresh && time.Since(botScan.at) < time.Minute && botScan.found != nil {
		return botScan.installs, botScan.found
	}
	installs, found := []botInstall{}, []botFound{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, kind := range botKinds {
		for _, m := range botScanMachines() {
			d, ok := scanAdapter(kind, m)
			if !ok {
				continue
			}
			wg.Add(1)
			go func(kind botKind, m scanMachine, d botDiscoverer) {
				defer wg.Done()
				list, err := d.Discover(ctx)
				if err != nil || len(list) == 0 {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				installs = append(installs, botInstall{Kind: kind.ID, Machine: m.ID, MachineName: m.Name, Ready: list[0].Ready, Note: list[0].Note, Profiles: len(list)})
				for _, f := range list {
					f.Kind, f.Machine, f.MachineName = kind.ID, m.ID, m.Name
					found = append(found, f)
				}
			}(kind, m, d)
		}
	}
	wg.Wait()
	sort.Slice(found, func(i, j int) bool { return found[i].Machine+found[i].Profile < found[j].Machine+found[j].Profile })
	botScan.at, botScan.installs, botScan.found = time.Now(), installs, found
	syncBotIdentities(found)
	return installs, found
}

// syncBotIdentities keeps connected bots named as their engine names them.
func syncBotIdentities(found []botFound) {
	botsMu.Lock()
	defer botsMu.Unlock()
	bots := loadBots()
	changed := false
	for i, b := range bots {
		m := b.Machine
		if m == "" {
			m = botMachineFor(b.URL)
		}
		for _, f := range found {
			if f.Kind != b.Kind || f.Machine != m || f.Profile != botProfile(b) {
				continue
			}
			if f.Name != "" && f.Name != b.Name {
				bots[i].Name, changed = f.Name, true
			}
			if f.Role != "" && f.Role != b.Role {
				bots[i].Role, changed = f.Role, true
			}
			if f.Picture != b.Picture {
				bots[i].Picture, changed = f.Picture, true
			}
		}
	}
	if changed {
		_ = putJSON(bkState, botsKey, bots)
	}
}

// notConnected keeps the found bots Loom does not show yet.
func notConnected(found []botFound) []botFound {
	have := map[string]bool{}
	for _, b := range loadBots() {
		m := b.Machine
		if m == "" {
			m = botMachineFor(b.URL)
		}
		have[b.Kind+"|"+m+"|"+botProfile(b)] = true
	}
	out := []botFound{}
	for _, f := range found {
		if !have[f.Kind+"|"+f.Machine+"|"+f.Profile] {
			out = append(out, f)
		}
	}
	return out
}

func handleBotDiscover(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	installs, found := scanBots(ctx, r.URL.Query().Get("fresh") == "1")
	sendJSON(w, 200, map[string]any{"ok": true, "installs": installs, "found": notConnected(found)})
}

func findInstall(ctx context.Context, kind, machine string) (botKind, scanMachine, botDiscoverer, error) {
	k, ok := findBotKind(kind)
	if !ok {
		return k, scanMachine{}, nil, errors.New("unknown bot kind")
	}
	for _, m := range botScanMachines() {
		if m.ID == machine {
			if d, ok := scanAdapter(k, m); ok {
				return k, m, d, nil
			}
		}
	}
	return k, scanMachine{}, nil, errors.New("this machine is no longer in Loom")
}

func botNotReady(note string) error {
	if note == "api_local" {
		return errors.New("the bot's API only listens on its own machine: set API_SERVER_HOST=0.0.0.0 in its .env and restart its gateway")
	}
	return errors.New("the bot's API is off: set API_SERVER_ENABLED=true in its .env and restart its gateway")
}

// POST {kind, machine, profile} connects a bot found on a machine.
func handleBotConnect(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Kind    string `json:"kind"`
		Machine string `json:"machine"`
		Profile string `json:"profile"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	_, found := scanBots(ctx, true)
	var f *botFound
	for i := range found {
		if found[i].Kind == req.Kind && found[i].Machine == req.Machine && found[i].Profile == req.Profile {
			f = &found[i]
		}
	}
	if f == nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "this bot is no longer on its machine"})
		return
	}
	if !f.Ready {
		sendJSON(w, 400, map[string]any{"ok": false, "error": botNotReady(f.Note).Error()})
		return
	}
	_, m, d, err := findInstall(ctx, req.Kind, req.Machine)
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	key, err := d.Connect(ctx, f.Profile)
	if err != nil {
		botError(w, err)
		return
	}
	name := f.Name
	if name == "" {
		name = strings.ToUpper(f.Profile[:1]) + f.Profile[1:]
		if f.Profile == "default" {
			name = botKindLabel(req.Kind)
		}
	}
	b, err := saveBot(ctx, botSaveRequest{Bot: Bot{Kind: req.Kind, Name: name, URL: f.URL, Machine: m.ID, Profile: f.Profile, Role: f.Role, Picture: f.Picture}, Key: key})
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	botScan.Lock()
	botScan.at = time.Time{}
	botScan.Unlock()
	sendJSON(w, 200, map[string]any{"ok": true, "bot": b})
}

func botKindLabel(id string) string {
	if k, ok := findBotKind(id); ok {
		return strings.Fields(k.Label)[0]
	}
	return id
}

// botMachineFor finds the Loom machine at the bot's address, so a bot added
// without choosing its machine still gets its objectives and siblings.
func botMachineFor(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	for _, m := range loadRemoteMachines() {
		if host != "" && strings.EqualFold(m.Host, host) {
			return m.ID
		}
	}
	return ""
}

// POST {kind, machine, name, role, avatar} has the engine on that machine
// create a new bot (for Hermes, a profile made by Hermes), then connects it.
func handleBotCreate(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Kind    string    `json:"kind"`
		Machine string    `json:"machine"`
		Name    string    `json:"name"`
		Role    string    `json:"role"`
		Avatar  BotAvatar `json:"avatar"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	name := truncateRunes(strings.TrimSpace(req.Name), 60)
	role := truncateRunes(strings.TrimSpace(req.Role), 1000)
	if name == "" {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "the bot needs a name"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	_, m, d, err := findInstall(ctx, req.Kind, req.Machine)
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	installs, _ := scanBots(ctx, false)
	for _, in := range installs {
		if in.Kind == req.Kind && in.Machine == m.ID && !in.Ready {
			sendJSON(w, 400, map[string]any{"ok": false, "error": botNotReady(in.Note).Error()})
			return
		}
	}
	c, ok := d.(botCreator)
	if !ok {
		botError(w, errBotUnsupported)
		return
	}
	profile, err := c.Create(ctx, name, role)
	if err != nil {
		botError(w, err)
		return
	}
	key, err := d.Connect(ctx, profile)
	if err != nil {
		botError(w, err)
		return
	}
	// Its address comes from the install's API settings, like a found bot.
	url := ""
	_, found := scanBots(ctx, true)
	for _, f := range found {
		if f.Kind == req.Kind && f.Machine == m.ID && f.Profile == profile {
			url = f.URL
		}
	}
	if url == "" {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "the new bot was created but Loom cannot see it yet: connect it from the list in a minute"})
		return
	}
	// The new profile is served once the gateway sees it: give it a moment.
	var b Bot
	for try := 0; ; try++ {
		b, err = saveBot(ctx, botSaveRequest{Bot: Bot{Kind: req.Kind, Name: name, URL: url, Machine: m.ID, Profile: profile, Role: role, Avatar: req.Avatar}, Key: key})
		if err == nil || try >= 5 || ctx.Err() != nil {
			break
		}
		time.Sleep(3 * time.Second)
	}
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	botScan.Lock()
	botScan.at = time.Time{}
	botScan.Unlock()
	sendJSON(w, 200, map[string]any{"ok": true, "bot": b})
}
