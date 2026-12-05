package loom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
		_, _ = w.Write([]byte("event: run.started\ndata: {}\n\nevent: tool.started\ndata: {\"tool_name\":\"terminal\",\"preview\":\"date\"}\n\nevent: tool.completed\ndata: {\"tool_name\":\"terminal\"}\n\nevent: assistant.delta\ndata: {\"delta\":\"Il est \"}\n\nevent: assistant.delta\ndata: {\"delta\":\"8 h.\"}\n\nevent: run.completed\ndata: {}\n\n"))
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
	err = a.Send(ctx, "s1", "heure ?", func(ev botStreamEvent) error {
		got = append(got, ev.Type+":"+ev.Text+ev.Name)
		return nil
	})
	want := "tool:terminal|tool_done:terminal|delta:Il est |delta:8 h.|done:"
	if err != nil || strings.Join(got, "|") != want {
		t.Fatalf("stream = %q, %v", strings.Join(got, "|"), err)
	}

	jobs, err := a.Jobs(ctx)
	if err != nil || len(jobs) != 1 || !jobs[0].Paused || jobs[0].Schedule == "" {
		t.Fatalf("jobs = %+v, %v", jobs, err)
	}

	// Without a Loom machine, the board is not reachable: the page says so.
	if _, err := a.Tasks(ctx); err != errBotUnsupported {
		t.Fatalf("tasks without machine: %v", err)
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
	if _, _, err := (&hermesBot{bot: Bot{Machine: "m"}}).Connect(context.Background(), "../x"); err == nil {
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
