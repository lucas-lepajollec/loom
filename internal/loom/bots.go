package loom

import (
	"context"
	"encoding/json"
	"errors"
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
	Created int64     `json:"created"`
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
	Type    string `json:"type"` // delta | tool | tool_done | done | error
	Text    string `json:"text,omitempty"`
	Name    string `json:"name,omitempty"`
	Preview string `json:"preview,omitempty"`
	Failed  bool   `json:"failed,omitempty"`
	Session string `json:"session,omitempty"`
}

var errBotUnsupported = errors.New("not supported by this bot")

type botAdapter interface {
	Status(ctx context.Context) botStatus
	Sessions(ctx context.Context, limit int) ([]botSession, error)
	CreateSession(ctx context.Context, title string) (string, error)
	Messages(ctx context.Context, session string) ([]botMessage, error)
	Send(ctx context.Context, session, text string, emit func(botStreamEvent) error) error
	Jobs(ctx context.Context) ([]botJob, error)
	RunJob(ctx context.Context, id string) error
	Skills(ctx context.Context) ([]botSkill, error)
	Tasks(ctx context.Context) ([]botTask, error)
	AddTask(ctx context.Context, title, body string) (botTask, error)
}

// botDiscoverer is an engine that hosts several bots in one install (Hermes
// profiles): Loom finds the ones not connected yet and connects them.
type botDiscoverer interface {
	Discover(ctx context.Context) ([]botFound, error)
	Connect(ctx context.Context, profile string) (url, key string, err error)
}

// botCreator is an engine that can make a new bot in its own install. The
// engine owns the new bot; Loom connects to it afterwards.
type botCreator interface {
	Create(ctx context.Context, name, role string) (profile string, err error)
}

// botFound is a bot of a connected install that Loom does not show yet.
type botFound struct {
	Via     string `json:"via"` // connected bot of the same install
	Kind    string `json:"kind"`
	Profile string `json:"profile"`
	Role    string `json:"role,omitempty"`
	Machine string `json:"machine,omitempty"`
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
		b = Bot{Kind: req.Kind, Created: time.Now().Unix()}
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
	b.Machine = strings.TrimSpace(req.Machine)
	if b.Machine == "" {
		b.Machine = botMachineFor(b.URL)
	}
	b.Profile = strings.TrimSpace(req.Profile)
	b.Role = truncateRunes(strings.TrimSpace(req.Role), 200)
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
	type row struct {
		Bot
		Status botStatus `json:"status"`
	}
	rows := make([]row, len(bots))
	var wg sync.WaitGroup
	for i, b := range bots {
		rows[i].Bot = b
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
	if err := a.Send(r.Context(), r.PathValue("sid"), text, emit); err != nil && r.Context().Err() == nil {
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

func botProfile(b Bot) string {
	if b.Profile == "" {
		return "default"
	}
	return b.Profile
}

// discoverBots lists the bots of every connected install that Loom does not
// show yet. One look per install, even when several of its bots are connected.
func discoverBots(ctx context.Context) []botFound {
	bots := loadBots()
	have := map[string]bool{}
	for i, b := range bots {
		if b.Machine == "" {
			bots[i].Machine = botMachineFor(b.URL)
		}
		have[b.Kind+"|"+bots[i].Machine+"|"+botProfile(b)] = true
	}
	seen := map[string]bool{}
	out := []botFound{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, b := range bots {
		if b.Machine == "" || seen[b.Kind+"|"+b.Machine] {
			continue
		}
		seen[b.Kind+"|"+b.Machine] = true
		a, err := openBot(b)
		if err != nil {
			continue
		}
		d, ok := a.(botDiscoverer)
		if !ok {
			continue
		}
		wg.Add(1)
		go func(b Bot, d botDiscoverer) {
			defer wg.Done()
			found, err := d.Discover(ctx)
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, f := range found {
				if have[b.Kind+"|"+b.Machine+"|"+f.Profile] {
					continue
				}
				f.Via, f.Kind, f.Machine = b.ID, b.Kind, b.Machine
				out = append(out, f)
			}
		}(b, d)
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].Profile < out[j].Profile })
	return out
}

func handleBotDiscover(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	sendJSON(w, 200, map[string]any{"ok": true, "found": discoverBots(ctx)})
}

// POST {via, profile} connects a bot found in the install of bot via.
func handleBotConnect(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Via     string `json:"via"`
		Profile string `json:"profile"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	via, ok := findBot(req.Via)
	if !ok {
		sendJSON(w, 404, map[string]any{"ok": false, "error": "unknown bot"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	var found *botFound
	for _, f := range discoverBots(ctx) {
		if f.Via == via.ID && f.Profile == req.Profile {
			found = &f
			break
		}
	}
	if found == nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "this bot is no longer available on its machine"})
		return
	}
	a, err := openBot(via)
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	url, key, err := a.(botDiscoverer).Connect(ctx, found.Profile)
	if err != nil {
		botError(w, err)
		return
	}
	name := strings.ToUpper(found.Profile[:1]) + found.Profile[1:]
	b, err := saveBot(ctx, botSaveRequest{Bot: Bot{Kind: via.Kind, Name: name, URL: url, Machine: via.Machine, Profile: found.Profile, Role: found.Role}, Key: key})
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "bot": b})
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

// POST {via, name, role, avatar} creates a bot in the install of bot via (a
// Hermes profile, made by Hermes), then connects it.
func handleBotCreate(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Via    string    `json:"via"`
		Name   string    `json:"name"`
		Role   string    `json:"role"`
		Avatar BotAvatar `json:"avatar"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	name := truncateRunes(strings.TrimSpace(req.Name), 60)
	role := truncateRunes(strings.TrimSpace(req.Role), 1000)
	via, ok := findBot(req.Via)
	if !ok || name == "" {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "choose the engine and a name"})
		return
	}
	a, err := openBot(via)
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	c, ok := a.(botCreator)
	d, ok2 := a.(botDiscoverer)
	if !ok || !ok2 {
		botError(w, errBotUnsupported)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	profile, err := c.Create(ctx, name, role)
	if err != nil {
		botError(w, err)
		return
	}
	url, key, err := d.Connect(ctx, profile)
	if err != nil {
		botError(w, err)
		return
	}
	machine := via.Machine
	if machine == "" {
		machine = botMachineFor(via.URL)
	}
	// The new profile is served once the gateway sees it: give it a moment.
	var b Bot
	for try := 0; ; try++ {
		b, err = saveBot(ctx, botSaveRequest{Bot: Bot{Kind: via.Kind, Name: name, URL: url, Machine: machine, Profile: profile, Role: role, Avatar: req.Avatar}, Key: key})
		if err == nil || try >= 5 || ctx.Err() != nil {
			break
		}
		time.Sleep(3 * time.Second)
	}
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "bot": b})
}
