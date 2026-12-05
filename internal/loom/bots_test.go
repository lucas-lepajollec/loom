package loom

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// fakeHermes answers like the Hermes Agent API server, and only with the key.
func fakeHermes(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	auth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer k1" {
				w.WriteHeader(401)
				return
			}
			next(w, r)
		}
	}
	mux.HandleFunc("GET /health/detailed", auth(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","version":"0.23","gateway_state":"running","readiness":{"checks":{"model":{"status":"ok"},"background_queues":{"status":"ok","active_api_runs":1,"active_delegations":0}}},"platforms":{"matrix":{"state":"connected"},"api_server":{"state":"connected"}}}`))
	}))
	mux.HandleFunc("GET /api/sessions", auth(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"s1","source":"matrix","title":"Sauvegardes","started_at":100,"last_active":160,"ended_at":null,"message_count":4,"tool_call_count":2},{"id":"s2","source":"cron","title":null,"started_at":10,"last_active":20,"ended_at":20,"hidden":true}]}`))
	}))
	mux.HandleFunc("GET /api/sessions/s1/messages", auth(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[
			{"role":"user","content":"Les sauvegardes ?","timestamp":1},
			{"role":"assistant","content":"","tool_calls":[{"function":{"name":"tool_call","arguments":"{\"calls\":[{\"name\":\"mcp__proxmox__list_backups\"}]}"}}],"timestamp":2},
			{"role":"tool","content":"{}","tool_name":"tool_call","timestamp":3},
			{"role":"assistant","content":"","tool_calls":[{"function":{"name":"terminal","arguments":"{\"command\":\"df -h\"}"}}],"timestamp":4},
			{"role":"assistant","content":"Tout est à jour.","timestamp":5}]}`))
	}))
	mux.HandleFunc("POST /api/sessions/s1/chat/stream", auth(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(readAll(r), `"model":"m2","provider":"p2"`) {
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte("event: run.started\ndata: {\"run_id\":\"run_1\"}\n\nevent: approval.request\ndata: {\"run_id\":\"run_1\",\"command\":\"rm -rf /tmp/x\",\"description\":\"dangerous\",\"choices\":[\"once\",\"session\",\"deny\"]}\n\nevent: tool.started\ndata: {\"tool_name\":\"terminal\",\"preview\":\"date\"}\n\nevent: tool.completed\ndata: {\"tool_name\":\"terminal\"}\n\nevent: assistant.delta\ndata: {\"delta\":\"Il est \"}\n\nevent: assistant.delta\ndata: {\"delta\":\"8 h.\"}\n\nevent: run.completed\ndata: {}\n\n"))
	}))
	mux.HandleFunc("POST /v1/runs/run_1/approval", auth(func(w http.ResponseWriter, r *http.Request) {
		if readAll(r) != `{"choice":"session","execution_generation":3,"request_id":"ap1"}` {
			w.WriteHeader(400)
		}
	}))
	mux.HandleFunc("GET /v1/runs/run_1", auth(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"started","execution_generation":3,"pending_controls":[{"kind":"approval","prompt_id":"ap1"},{"kind":"clarify","prompt_id":"q1","question":"Which one?","choices":["A","B"]}]}`))
	}))
	mux.HandleFunc("POST /v1/runs/run_1/clarify", auth(func(w http.ResponseWriter, r *http.Request) {
		if readAll(r) != `{"answer":"B","execution_generation":3,"request_id":"q1"}` {
			w.WriteHeader(400)
		}
	}))
	mux.HandleFunc("POST /v1/runs/run_1/stop", auth(func(w http.ResponseWriter, r *http.Request) {}))
	mux.HandleFunc("POST /api/jobs", auth(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"job":{"id":"j2","schedule_display":"every 1h"}}`))
	}))
	mux.HandleFunc("POST /api/jobs/j1/resume", auth(func(w http.ResponseWriter, r *http.Request) {}))
	mux.HandleFunc("DELETE /api/jobs/j1", auth(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":"Job is running"}`))
	}))
	mux.HandleFunc("GET /api/model/options", auth(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"model":"m1","provider":"p1","providers":[{"slug":"p0","name":"Off","authenticated":false,"models":["x"]},{"slug":"p2","name":"Two","authenticated":true,"models":["m2"]},{"slug":"p1","name":"One","is_current":true,"authenticated":true,"models":["m1","m2"]}]}`))
	}))
	mux.HandleFunc("GET /api/jobs", auth(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jobs":[{"id":"j1","name":"Rapport","schedule_display":"every day at 08:00","state":"paused"}]}`))
	}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestHermesBotAdapter(t *testing.T) {
	srv := fakeHermes(t)
	a := newHermesBot(Bot{ID: "b", Kind: "hermes", URL: srv.URL}, "k1")
	ctx := context.Background()

	st := a.Status(ctx)
	if !st.Online || st.ActiveRuns != 1 || len(st.Channels) != 1 || st.Channels[0].Name != "matrix" {
		t.Fatalf("status = %+v", st)
	}
	if bad := newHermesBot(Bot{URL: srv.URL}, "wrong").Status(ctx); bad.Online || !strings.Contains(bad.Error, "key") {
		t.Fatalf("wrong key status = %+v", bad)
	}

	list, err := a.Sessions(ctx, 10)
	if err != nil || len(list) != 1 || list[0].Title != "Sauvegardes" || list[0].LastActive != 160 {
		t.Fatalf("sessions = %+v, %v", list, err)
	}

	msgs, err := a.Messages(ctx, "s1")
	if err != nil || len(msgs) != 2 {
		t.Fatalf("messages = %+v, %v", msgs, err)
	}
	reply := msgs[1]
	if reply.Text != "Tout est à jour." || len(reply.Tools) != 2 || reply.Tools[0].Name != "mcp__proxmox__list_backups" || reply.Tools[1].Preview != "df -h" {
		t.Fatalf("reply = %+v", reply)
	}

	var got []string
	err = a.Send(ctx, "s1", "heure ?", botSendOptions{Model: "m2", Provider: "p2"}, func(ev botStreamEvent) error {
		got = append(got, ev.Type+":"+ev.Text+ev.Name+ev.Run+ev.Command+strings.Join(ev.Choices, ","))
		return nil
	})
	want := "run:run_1|approval:dangerousrun_1rm -rf /tmp/xonce,session,deny|tool:terminal|tool_done:terminal|delta:Il est |delta:8 h.|done:"
	if err != nil || strings.Join(got, "|") != want {
		t.Fatalf("stream = %q, %v", strings.Join(got, "|"), err)
	}

	jobs, err := a.Jobs(ctx)
	if err != nil || len(jobs) != 1 || !jobs[0].Paused || jobs[0].Schedule == "" {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}

	rc := a.(botRunControl)
	if err := rc.Approve(ctx, "run_1", "", "session"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if err := rc.Answer(ctx, "run_1", "q1", "B"); err != nil {
		t.Fatalf("answer: %v", err)
	}
	if err := rc.Answer(ctx, "run_1", "gone", "B"); err == nil {
		t.Fatal("a question no longer asked must be refused")
	}
	if err := rc.Stop(ctx, "run_1"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	ja := a.(botJobAdmin)
	if j, err := ja.CreateJob(ctx, botJobInput{Name: "N", Schedule: "every 1h", Prompt: "p"}); err != nil || j.ID != "j2" || j.Schedule != "every 1h" {
		t.Fatalf("create job = %+v, %v", j, err)
	}
	if err := ja.SetJobPaused(ctx, "j1", false); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if err := ja.DeleteJob(ctx, "j1"); err == nil || err.Error() != "Job is running" {
		t.Fatalf("delete error = %v", err)
	}
	models, err := a.(botModelPicker).Models(ctx)
	if err != nil || models.Current.Model != "m1" || len(models.Providers) != 2 || models.Providers[0].ID != "p1" {
		t.Fatalf("models = %+v, %v", models, err)
	}

	// Without a Loom machine, the board is not reachable: the page says so.
	if _, err := a.Tasks(ctx); err != errBotUnsupported {
		t.Fatalf("tasks without machine: %v", err)
	}
}

func readAll(r *http.Request) string {
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

func TestHermesIdentity(t *testing.T) {
	yml := base64.StdEncoding.EncodeToString([]byte("description: Coordinates.\nui_meta:\n  hermes-bots:\n    title: Chef\n    color: blue\n"))
	out := "P\tdefault\t\nP\torch\tFrom SOUL.\nY\torch\t" + yml + "\nG\torch\tavatar.png@5\n"
	got := parseHermesProfiles(out)
	if len(got) != 2 || got[1].Name != "Chef" || got[1].Role != "Coordinates." || got[1].Picture != "avatar.png@5" || got[0].Name != "" {
		t.Fatalf("profiles = %+v", got)
	}
	// Renaming from Loom writes the fields the Hermes app reads, keeps the rest.
	data, err := setHermesIdentity([]byte("description: old\ndescription_auto: true\nprevious_names: [a]\nui_meta:\n  hermes-bots:\n    title: Chef\n    color: blue\n"), "Boss", "Leads.")
	if err != nil {
		t.Fatal(err)
	}
	var m hermesProfileMeta
	var all map[string]any
	_ = yaml.Unmarshal(data, &m)
	_ = yaml.Unmarshal(data, &all)
	if m.Name() != "Boss" || m.DisplayName != "Boss" || m.Description != "Leads." || all["description_auto"] != false || all["previous_names"] == nil || !strings.Contains(string(data), "color: blue") {
		t.Fatalf("written = %s", data)
	}
	if data, err := setHermesIdentity(nil, "New", ""); err != nil || !strings.Contains(string(data), "display_name: New") {
		t.Fatalf("empty file = %s, %v", data, err)
	}
}

func TestBotWorkTime(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.Local)
	day := float64(time.Date(2026, 12, 5, 0, 0, 0, 0, time.Local).Unix())
	list := []botSession{
		{Started: day + 3600, LastActive: day + 3600 + 600, Tools: 3},        // 10 min today
		{Started: day - 1800, LastActive: day + 1800, Tools: 1},              // crosses midnight
		{Started: day - 3*86400, LastActive: day - 3*86400 + 1200, Tools: 2}, // 20 min, three days ago
		{Started: day - 30*86400, LastActive: day - 30*86400 + 60},           // older than a week
		{Started: day + 7200, LastActive: day + 7210, Ended: day + 20000},    // left open, idle: 10 s of work
	}
	got := botWorkTime(list, now)
	if got.Today != 600+1800+10 || got.Week != 600+3600+1200+10 || got.Sessions != 4 || got.ToolCalls != 6 {
		t.Fatalf("time = %+v", got)
	}
}

func TestBotSaveChecksTheBotAndKeepsTheKeyPrivate(t *testing.T) {
	testHome(t)
	srv := fakeHermes(t)
	ctx := context.Background()
	if _, err := saveBot(ctx, botSaveRequest{Bot: Bot{Kind: "hermes", Name: "Hermes", URL: srv.URL}, Key: "wrong"}); err == nil {
		t.Fatal("a bot that refuses the key must not be saved")
	}
	b, err := saveBot(ctx, botSaveRequest{Bot: Bot{Kind: "hermes", Name: "Hermes", URL: srv.URL + "/"}, Key: "k1"})
	if err != nil || !strings.HasPrefix(b.ID, "hermes-") || b.URL != srv.URL || b.Avatar.Seed == 0 {
		t.Fatalf("saved = %+v, %v", b, err)
	}
	raw, _ := json.Marshal(loadBots())
	if strings.Contains(string(raw), "k1") {
		t.Fatal("the key must not be stored with the bot list")
	}
	// Renaming keeps the sealed key.
	b2, err := saveBot(ctx, botSaveRequest{Bot: Bot{ID: b.ID, Name: "Hermès", Avatar: BotAvatar{Seed: 7, Glyph: "H"}}})
	if err != nil || b2.Name != "Hermès" || b2.Avatar.Seed != 7 || b2.URL != srv.URL {
		t.Fatalf("renamed = %+v, %v", b2, err)
	}
	a, _ := openBot(b2)
	if !a.Status(ctx).Online {
		t.Fatal("the sealed key was lost")
	}
	if err := deleteBot(b.ID); err != nil || len(loadBots()) != 0 {
		t.Fatalf("delete: %v", err)
	}
}

func TestHermesProfiles(t *testing.T) {
	got := parseHermesProfiles("noise\nP\tdefault\t\nP\torchestrator\tCoordonne les autres bots.\r\nP\tBad Name\tx\n")
	if len(got) != 2 || got[0].Profile != "default" || got[1].Profile != "orchestrator" || got[1].Role != "Coordonne les autres bots." {
		t.Fatalf("profiles = %+v", got)
	}
	for in, want := range map[string]string{
		"http://h:8642":                "http://h:8642",
		"http://h:8642/p/orchestrator": "http://h:8642",
	} {
		h := &hermesBot{bot: Bot{URL: in}}
		if got := h.baseURL(); got != want {
			t.Fatalf("baseURL(%s) = %s", in, got)
		}
	}
	if _, err := (&hermesBot{bot: Bot{Machine: "m"}}).Connect(context.Background(), "../x"); err == nil {
		t.Fatal("a profile name must not reach the shell unchecked")
	}
}

func TestBotMachineFromAddress(t *testing.T) {
	testHome(t)
	if err := putStoreJSON(bkState, remoteMachinesState, []RemoteMachine{{ID: "node-1", Name: "bots", Host: "192.0.2.7"}}); err != nil {
		t.Fatal(err)
	}
	if got := botMachineFor("http://192.0.2.7:8642/p/x"); got != "node-1" {
		t.Fatalf("machine = %q", got)
	}
	if got := botMachineFor("http://192.0.2.8:8642"); got != "" {
		t.Fatalf("unknown host gave %q", got)
	}
}

func TestHermesSlug(t *testing.T) {
	for in, want := range map[string]string{"Veilleur": "veilleur", "Rédacteur  Pro!": "redacteur-pro", "  ": "", "Bot 2": "bot-2"} {
		if got := hermesSlug(in); got != want {
			t.Fatalf("hermesSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHermesInstallAddress(t *testing.T) {
	out := "A\ttrue\t\t0.0.0.0\nP\tdefault\t\nP\torch\tCoordonne.\n"
	h := &hermesBot{bot: Bot{Machine: "node-1", URL: "http://192.0.2.7"}}
	got := h.withAddress(parseHermesProfiles(out), out)
	if len(got) != 2 || got[0].URL != "http://192.0.2.7:8642" || got[1].URL != "http://192.0.2.7:8642/p/orch" || !got[1].Ready {
		t.Fatalf("found = %+v", got)
	}
	off := "A\t\t9000\t\nP\tdefault\t\n"
	if f := h.withAddress(parseHermesProfiles(off), off); f[0].Ready || f[0].Note != "api_off" || f[0].URL != "http://192.0.2.7:9000" {
		t.Fatalf("api off = %+v", f)
	}
	local := "A\ttrue\t8642\t127.0.0.1\nP\tdefault\t\n"
	if f := h.withAddress(parseHermesProfiles(local), local); f[0].Ready || f[0].Note != "api_local" {
		t.Fatalf("loopback api from another machine = %+v", f)
	}
	h.bot.Machine = "local"
	if f := h.withAddress(parseHermesProfiles(local), local); !f[0].Ready || f[0].URL != "http://127.0.0.1:8642" {
		t.Fatalf("same machine = %+v", f)
	}
}

func TestHermesStreamStopped(t *testing.T) {
	var got []string
	_ = hermesRelayStream(strings.NewReader("event: assistant.delta\ndata: {\"delta\":\"a\"}\n\nevent: run.cancelled\ndata: {}\n\n"), "s", func(ev botStreamEvent) error {
		got = append(got, ev.Type)
		return nil
	})
	if strings.Join(got, ",") != "delta,stopped" {
		t.Fatalf("events = %v", got)
	}
}

// Hermes's session stream does not carry the bot's questions: Loom reads
// them from the run while the turn lasts.
func TestHermesQuestionsWhileStreaming(t *testing.T) {
	old := hermesQuestionPoll
	hermesQuestionPoll = 10 * time.Millisecond
	defer func() { hermesQuestionPoll = old }()
	var mu sync.Mutex
	asked := true
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/sessions/s1/chat/stream", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("event: run.started\ndata: {\"run_id\":\"r9\"}\n\n"))
		w.(http.Flusher).Flush()
		time.Sleep(150 * time.Millisecond)
		mu.Lock()
		asked = false
		mu.Unlock()
		time.Sleep(150 * time.Millisecond)
		_, _ = w.Write([]byte("event: run.completed\ndata: {}\n\n"))
	})
	mux.HandleFunc("GET /v1/runs/r9", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if asked {
			_, _ = w.Write([]byte(`{"status":"started","execution_generation":1,"pending_controls":[{"kind":"clarify","prompt_id":"q1","question":"Lequel ?","choices":["A","B"]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"started","execution_generation":1,"pending_controls":[]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	h := &hermesBot{bot: Bot{URL: srv.URL}, client: srv.Client()}
	var got []string
	err := h.Send(context.Background(), "s1", "x", botSendOptions{}, func(ev botStreamEvent) error {
		got = append(got, ev.Type+":"+ev.Prompt+ev.Text+strings.Join(ev.Choices, ","))
		return nil
	})
	if want := "run:|clarify:q1Lequel ?A,B|clarify_done:q1|done:"; err != nil || strings.Join(got, "|") != want {
		t.Fatalf("stream = %q, %v", strings.Join(got, "|"), err)
	}
}
