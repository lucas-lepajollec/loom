// Package agentengine runs Loom's agent sessions: native coding CLIs (Claude
// Code, Codex, Antigravity and others) inside persistent tmux panes, with
// their conversations read from the CLIs' own transcripts and lifecycle hooks.
//
// It serves the session API that Loom's Agents interface already speaks
// (/api/v1 sessions, SSE events and the terminal WebSocket), so the interface
// works unchanged whether sessions come from this engine or, during the
// transition, from an external Codeman server. The engine uses no SDK and no
// model API: every turn runs in the CLI the user installed and logged into.
package agentengine

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Config is what Loom provides to the engine.
type Config struct {
	// Home is the engine's private folder (state, uploads, hook secret).
	Home string
	// Socket is the tmux socket name for sessions this engine creates.
	Socket string
	// Exe is the Loom binary panes call for hooks (`loom agent-hook`).
	Exe string
	// HookURL is where `loom agent-hook` posts events (unix:// or http://).
	HookURL string
	// Version is reported by /status.
	Version string
	// ExtraEnv is added to every pane (Loom MCP bridge variables…).
	ExtraEnv func(sessionID string) map[string]string
	// Logf receives diagnostics.
	Logf func(format string, args ...any)
}

// DisplayModel is the model a session runs, as shown in the interface.
type DisplayModel struct {
	Model  string `json:"model"`
	Source string `json:"source,omitempty"`
}

// Session is one agent or shell session. Its JSON form is the session state
// the Agents interface reads.
type Session struct {
	ID              string        `json:"id"`
	PID             *int          `json:"pid"`
	Status          string        `json:"status"`
	WorkingDir      string        `json:"workingDir"`
	Mode            string        `json:"mode"`
	Name            string        `json:"name,omitempty"`
	NameSource      string        `json:"nameSource,omitempty"`
	CreatedAt       int64         `json:"createdAt"`
	LastActivityAt  int64         `json:"lastActivityAt"`
	IsWorking       bool          `json:"isWorking"`
	CurrentTaskID   *string       `json:"currentTaskId"`
	ParentSessionID string        `json:"parentSessionId,omitempty"`
	Pinned          bool          `json:"pinned,omitempty"`
	PinnedAt        int64         `json:"pinnedAt,omitempty"`
	DisplayModel    *DisplayModel `json:"displayModel,omitempty"`
	Controls        *Controls     `json:"controls,omitempty"`
	CLIVersion      string        `json:"cliVersion,omitempty"`
	ClaudeSessionID string        `json:"claudeSessionId,omitempty"`
	ResumeSessionID string        `json:"resumeSessionId,omitempty"`
	TotalCost       float64       `json:"totalCost,omitempty"`
	// Subscription: the CLI reports plan limits, so TotalCost is the API price
	// of the same tokens, not an amount charged.
	Subscription       bool   `json:"subscription,omitempty"`
	InputTokens        int64  `json:"inputTokens,omitempty"`
	OutputTokens       int64  `json:"outputTokens,omitempty"`
	ContextWindowSize  int64  `json:"contextWindowSize,omitempty"`
	ContextUsed        int64  `json:"contextUsed,omitempty"`
	AutoCompactEnabled bool   `json:"autoCompactEnabled,omitempty"`
	AutoCompactThresh  int    `json:"autoCompactThreshold,omitempty"`
	AutoClearEnabled   bool   `json:"autoClearEnabled,omitempty"`
	AutoClearThresh    int    `json:"autoClearThreshold,omitempty"`
	AutoResumeEnabled  bool   `json:"autoResumeEnabled,omitempty"`
	AutoResumeAt       *int64 `json:"autoResumeAt,omitempty"`
	LastSubmitAt       int64  `json:"lastSubmitAt,omitempty"`
	LastPromptAt       int64  `json:"lastRealPromptAt,omitempty"`
	LastError          string `json:"lastError,omitempty"`
	MuxName            string `json:"muxName,omitempty"`
	PaneCwd            string `json:"paneCwd,omitempty"`
	Model              string `json:"model,omitempty"`
	Effort             string `json:"effort,omitempty"`
	TranscriptPath     string `json:"transcriptPath,omitempty"`
	Engine             string `json:"engine"`
	Adopted            string `json:"adoptedFrom,omitempty"`
	// Socket is the tmux socket of the pane (Loom's own or an adopted one).
	Socket string `json:"-"`
	// Launch options kept for restart and resume.
	Launch LaunchOptions `json:"-"`
}

type persisted struct {
	Session
	SocketName string        `json:"socket"`
	LaunchOpt  LaunchOptions `json:"launch"`
}

// Engine owns all sessions.
type Engine struct {
	cfg      Config
	mu       sync.RWMutex
	sessions map[string]*runtimeSession
	order    []string
	bus      *bus
	settings Settings
	cron     *cronState
	approval *approvals
	hookKey  string
	saveCh   chan struct{}
	stop     chan struct{}
	stopped  sync.Once
	wg       sync.WaitGroup
	sockets  map[string]*tmux
	sockMu   sync.Mutex
	tmuxBin  string
	edits    *editHistory
	usage    *usageState
	restore  []RestoreEntry
}

// New creates an engine. Start must be called before use.
func New(cfg Config) (*Engine, error) {
	if cfg.Home == "" {
		return nil, errors.New("agentengine: no home folder")
	}
	if cfg.Socket == "" {
		cfg.Socket = "loom-agents"
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	if err := os.MkdirAll(cfg.Home, 0o700); err != nil {
		return nil, err
	}
	e := &Engine{
		cfg:      cfg,
		sessions: map[string]*runtimeSession{},
		bus:      newBus(),
		saveCh:   make(chan struct{}, 1),
		stop:     make(chan struct{}),
		sockets:  map[string]*tmux{},
	}
	e.tmuxBin, _ = exec.LookPath("tmux")
	e.approval = newApprovals(e)
	e.cron = newCronState(e)
	e.edits = newEditHistory(e)
	e.usage = newUsageState(e)
	key, err := e.loadHookKey()
	if err != nil {
		return nil, err
	}
	e.hookKey = key
	e.settings = e.loadSettings()
	return e, nil
}

// Available reports whether sessions can run on this host.
func (e *Engine) Available() bool { return e.tmuxBin != "" }

// HookKey authenticates `loom agent-hook` posts.
func (e *Engine) HookKey() string { return e.hookKey }

func (e *Engine) loadHookKey() (string, error) {
	p := filepath.Join(e.cfg.Home, "hook-key")
	if b, err := os.ReadFile(p); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return strings.TrimSpace(string(b)), nil
	}
	k := randomHex(24)
	if err := writeFileAtomic(p, []byte(k), 0o600); err != nil {
		return "", err
	}
	return k, nil
}

// HookKeyPath is the file panes read the hook key from.
func (e *Engine) HookKeyPath() string { return filepath.Join(e.cfg.Home, "hook-key") }

func (e *Engine) logf(format string, args ...any) { e.cfg.Logf("agents: "+format, args...) }

func (e *Engine) tmuxFor(socket string) *tmux {
	e.sockMu.Lock()
	defer e.sockMu.Unlock()
	if socket == "" {
		socket = e.cfg.Socket
	}
	t := e.sockets[socket]
	if t == nil {
		t = newTmux(e.tmuxBin, socket, sessionEnv())
		e.sockets[socket] = t
	}
	return t
}

// Start loads saved sessions, re-attaches to the panes still running and
// starts the background loops.
func (e *Engine) Open() error {
	e.load()
	e.reconcile()
	e.wg.Add(3)
	go e.saveLoop()
	go e.monitorLoop()
	go e.cron.loop()
	go e.CLIs() // pre-warm CLI version cache in background so initial UI load is instant
	return nil
}

// Close stops the loops and detaches from panes. Sessions keep running.
func (e *Engine) Close() {
	e.stopped.Do(func() {
		close(e.stop)
		e.mu.RLock()
		for _, rs := range e.sessions {
			rs.detach()
		}
		e.mu.RUnlock()
		e.saveNow()
		e.bus.close()
	})
	e.wg.Wait()
}

func (e *Engine) statePath() string { return filepath.Join(e.cfg.Home, "state.json") }

type stateFile struct {
	Sessions []persisted    `json:"sessions"`
	Order    []string       `json:"order"`
	Cron     []*CronJob     `json:"cronJobs,omitempty"`
	CronRuns []*CronRun     `json:"cronRuns,omitempty"`
	Restore  []RestoreEntry `json:"restore,omitempty"`
	Imported []string       `json:"imported,omitempty"`
}

func (e *Engine) load() {
	b, err := os.ReadFile(e.statePath())
	if err != nil {
		return
	}
	var st stateFile
	if json.Unmarshal(b, &st) != nil {
		e.logf("state unreadable, starting empty")
		return
	}
	e.mu.Lock()
	for _, p := range st.Sessions {
		s := p.Session
		s.Socket = p.SocketName
		s.Launch = p.LaunchOpt
		if s.ID == "" {
			continue
		}
		e.sessions[s.ID] = newRuntimeSession(e, &s)
	}
	for _, id := range st.Order {
		if _, ok := e.sessions[id]; ok {
			e.order = append(e.order, id)
		}
	}
	for id := range e.sessions {
		if !contains(e.order, id) {
			e.order = append(e.order, id)
		}
	}
	e.mu.Unlock()
	e.cron.restore(st.Cron, st.CronRuns)
	e.restore = st.Restore
}

func (e *Engine) markDirty() {
	select {
	case e.saveCh <- struct{}{}:
	default:
	}
}

func (e *Engine) saveLoop() {
	defer e.wg.Done()
	for {
		select {
		case <-e.stop:
			return
		case <-e.saveCh:
			time.Sleep(300 * time.Millisecond)
			e.saveNow()
		}
	}
}

var saveMu sync.Mutex

func (e *Engine) saveNow() {
	saveMu.Lock()
	defer saveMu.Unlock()
	e.mu.RLock()
	st := stateFile{Order: append([]string(nil), e.order...), Restore: e.restore}
	for _, id := range e.order {
		rs := e.sessions[id]
		if rs == nil {
			continue
		}
		rs.mu.Lock()
		st.Sessions = append(st.Sessions, persisted{Session: *rs.s, SocketName: rs.s.Socket, LaunchOpt: rs.s.Launch})
		rs.mu.Unlock()
	}
	e.mu.RUnlock()
	st.Cron, st.CronRuns = e.cron.snapshot()
	b, err := json.MarshalIndent(st, "", " ")
	if err != nil {
		return
	}
	if err := writeFileAtomic(e.statePath(), b, 0o600); err != nil {
		e.logf("save state: %v", err)
	}
}

// reconcile re-attaches every saved session whose pane still exists and
// marks the others stopped (a host reboot kills tmux).
func (e *Engine) reconcile() {
	e.mu.RLock()
	list := make([]*runtimeSession, 0, len(e.sessions))
	for _, rs := range e.sessions {
		list = append(list, rs)
	}
	e.mu.RUnlock()
	var lost []RestoreEntry
	for _, rs := range list {
		rs.mu.Lock()
		s := rs.s
		t := e.tmuxFor(s.Socket)
		alive := s.MuxName != "" && t.hasSession(s.MuxName)
		if !alive {
			wasRunning := s.PID != nil
			s.PID = nil
			s.IsWorking = false
			s.Status = "stopped"
			if wasRunning && s.Mode != "shell" {
				lost = append(lost, RestoreEntry{ID: s.ID, Name: s.Name, Mode: s.Mode, WorkingDir: s.WorkingDir, ResumeID: resumeIDOf(s), At: time.Now().UnixMilli()})
			}
			rs.mu.Unlock()
			continue
		}
		rs.mu.Unlock()
		rs.attach()
	}
	if len(lost) > 0 {
		e.mu.Lock()
		e.restore = mergeRestore(e.restore, lost)
		e.mu.Unlock()
	}
	e.markDirty()
}

func resumeIDOf(s *Session) string {
	if s.Mode == "claude" {
		if s.ClaudeSessionID != "" {
			return s.ClaudeSessionID
		}
		return s.ID
	}
	return s.ResumeSessionID
}

// get returns a live session.
func (e *Engine) get(id string) *runtimeSession {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.sessions[id]
}

// List returns all sessions in display order.
func (e *Engine) List() []Session {
	e.mu.RLock()
	ids := append([]string(nil), e.order...)
	e.mu.RUnlock()
	out := make([]Session, 0, len(ids))
	for _, id := range ids {
		if rs := e.get(id); rs != nil {
			out = append(out, rs.snapshot())
		}
	}
	// Pinned sessions first, most recently pinned first, otherwise kept order.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		if out[i].Pinned {
			return out[i].PinnedAt > out[j].PinnedAt
		}
		return false
	})
	return out
}

// Session returns one session.
func (e *Engine) Session(id string) (Session, bool) {
	rs := e.get(id)
	if rs == nil {
		return Session{}, false
	}
	return rs.snapshot(), true
}

// CreateOptions is the body of POST /sessions.
type CreateOptions struct {
	WorkingDir      string
	Mode            string
	Name            string
	Model           string
	Effort          string
	ResumeID        string
	Continue        bool
	ParentSessionID string
}

// Create registers a session; Start runs its CLI.
func (e *Engine) Create(o CreateOptions) (Session, error) {
	p := profileFor(o.Mode)
	if p == nil {
		return Session{}, fmt.Errorf("unknown CLI %q", o.Mode)
	}
	if p.ResumeFlag != "" && o.ResumeID != "" && !nativeSessionID.MatchString(o.ResumeID) {
		return Session{}, fmt.Errorf("invalid session ID for %s", p.Label)
	}
	dir, err := cleanDir(o.WorkingDir)
	if err != nil {
		return Session{}, err
	}
	now := time.Now().UnixMilli()
	id := newUUID()
	name := strings.TrimSpace(o.Name)
	nameSource := "user"
	if name == "" {
		name = filepath.Base(dir)
		nameSource = "auto"
	}
	s := &Session{
		ID: id, Status: "idle", WorkingDir: dir, Mode: o.Mode, Name: name, NameSource: nameSource,
		CreatedAt: now, LastActivityAt: now, Engine: "loom", Socket: e.cfg.Socket,
		MuxName: "loom-" + id[:8], ParentSessionID: o.ParentSessionID,
		Model: o.Model, Effort: o.Effort,
	}
	if o.Model != "" {
		s.DisplayModel = &DisplayModel{Model: o.Model, Source: "launch"}
	}
	s.Launch = LaunchOptions{SessionID: id, Model: o.Model, Effort: o.Effort, ResumeID: o.ResumeID, Continue: o.Continue}
	if o.Mode == "claude" && o.ResumeID != "" {
		s.ClaudeSessionID = o.ResumeID
	} else if o.ResumeID != "" {
		s.ResumeSessionID = o.ResumeID
	}
	rs := newRuntimeSession(e, s)
	e.mu.Lock()
	e.sessions[id] = rs
	e.order = append(e.order, id)
	e.mu.Unlock()
	e.markDirty()
	snap := rs.snapshot()
	e.bus.publish("session:created", snap)
	return snap, nil
}

func cleanDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = home
	}
	if strings.HasPrefix(dir, "~") {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, strings.TrimPrefix(dir, "~"))
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("workingDir must be an absolute path")
	}
	dir = filepath.Clean(dir)
	st, err := hostStat(dir)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("folder not found: %s", dir)
	}
	return dir, nil
}

// Delete closes a session. killMux=false only forgets the record and keeps
// the pane running (detach).
func (e *Engine) Delete(id string, killMux bool) error {
	rs := e.get(id)
	if rs == nil {
		return errNotFound
	}
	rs.detach()
	rs.mu.Lock()
	s := rs.s
	if killMux && s.MuxName != "" {
		_ = e.tmuxFor(s.Socket).killSession(s.MuxName)
	}
	rs.closed = true
	rs.mu.Unlock()
	rs.wake()
	e.mu.Lock()
	delete(e.sessions, id)
	e.order = remove(e.order, id)
	e.mu.Unlock()
	e.approval.dropSession(id)
	e.markDirty()
	e.bus.publish("session:deleted", map[string]any{"id": id})
	return nil
}

var errNotFound = errors.New("session not found")

func (e *Engine) publishUpdate(rs *runtimeSession) {
	e.bus.publish("session:updated", rs.snapshot())
	e.markDirty()
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(name)
		return errors.Join(werr, cerr)
	}
	if err := os.Chmod(name, perm); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func remove(list []string, v string) []string {
	out := list[:0]
	for _, x := range list {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}
