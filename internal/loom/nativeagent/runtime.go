package nativeagent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/platform"
	"github.com/lucas-lepajollec/loom/internal/loom/store"
)

var profiles = map[string]string{"claude": "claude", "codex": "codex", "antigravity": "agy", "shell": "sh", "gemini": "gemini", "opencode": "opencode", "pi": "pi", "grok": "grok", "deepseek": "dsh", "omp": "omp", "copilot": "copilot", "jcode": "jcode"}
var validID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
var launchLock sync.Mutex

func NewID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
func structured(p string) bool { return p == "claude" || p == "codex" || p == "antigravity" }

type Profile struct {
	ID           string `json:"id"`
	Available    bool   `json:"available"`
	Conversation bool   `json:"conversation"`
}

// Keep an explicitly configured service PATH first, then try the same
// per-user install locations used by Loom's CLI lifecycle manager.
func executable(name string) (string, error) {
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}
	return platform.LookCLIPath(name)
}

func Profiles() []Profile {
	var out []Profile
	for id, bin := range profiles {
		_, err := executable(bin)
		out = append(out, Profile{id, err == nil, structured(id)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func Available() bool {
	_, err := exec.LookPath("tmux")
	return runtime.GOOS != "windows" && err == nil
}
func Socket(root string) string {
	b := sha256.Sum256([]byte(root))
	return "loom-agents-" + hex.EncodeToString(b[:10])
}
func Read(root, id string) (Session, error) {
	var s Session
	if !validID.MatchString(id) {
		return s, errors.New("invalid session ID")
	}
	b, e := os.ReadFile(filepath.Join(root, id, "session.json"))
	if e != nil {
		return s, e
	}
	e = json.Unmarshal(b, &s)
	if e == nil && (s.ID != id || profiles[s.Provider] == "") {
		e = errors.New("invalid session metadata")
	}
	return s, e
}
func List(root string) ([]Session, error) {
	entries, e := os.ReadDir(root)
	out := []Session{}
	if os.IsNotExist(e) {
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	for _, d := range entries {
		if !d.IsDir() || !validID.MatchString(d.Name()) {
			continue
		}
		s, e := Read(root, d.Name())
		if e != nil {
			return nil, e
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out, nil
}
func privateEnv() []string {
	seen := map[string]bool{}
	var dirs []string
	for _, source := range []string{os.Getenv("PATH"), platform.LocalCLIPath()} {
		for _, dir := range filepath.SplitList(source) {
			if filepath.IsAbs(dir) && !seen[dir] {
				dirs = append(dirs, dir)
				seen[dir] = true
			}
		}
	}
	env := []string{"PATH=" + strings.Join(dirs, string(os.PathListSeparator))}
	for _, key := range []string{"HOME", "USER", "LOGNAME", "SHELL", "LANG", "LC_ALL", "TERM", "COLORTERM", "TMPDIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "SSH_AUTH_SOCK", "CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		if v, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+v)
		}
	}
	return env
}
func tmux(ctx context.Context, root string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "tmux", append([]string{"-f", "/dev/null", "-L", Socket(root)}, args...)...)
	cmd.Env = privateEnv()
	return cmd.CombinedOutput()
}
func Create(ctx context.Context, root string, s Session) (Session, error) {
	launchLock.Lock()
	defer launchLock.Unlock()
	s.Archive = false
	if !Available() {
		return s, errors.New("tmux is unavailable")
	}
	if profiles[s.Provider] == "" {
		return s, errors.New("unknown CLI")
	}
	if _, e := executable(profiles[s.Provider]); e != nil {
		return s, e
	}
	if !filepath.IsAbs(s.Dir) {
		return s, errors.New("choose an absolute working directory")
	}
	resolved, e := platform.ExistingDirectory(s.Dir)
	if e != nil {
		return s, errors.New("working directory unavailable")
	}
	s.Dir = resolved
	if len(s.Model) > 256 || len(s.Effort) > 32 || strings.ContainsAny(s.Model+s.Effort, "\x00\r\n") {
		return s, errors.New("invalid model or effort")
	}
	if s.ID == "" {
		s.ID = NewID()
	}
	if !validID.MatchString(s.ID) {
		return s, errors.New("invalid request ID")
	}
	if old, e := Read(root, s.ID); e == nil {
		if !old.Archive && old.Name == s.Name && old.Provider == s.Provider && old.Dir == s.Dir && old.Model == s.Model && old.Effort == s.Effort {
			return old, nil
		}
		return s, errors.New("request ID already used")
	}
	if raw, err := tmux(ctx, root, "list-sessions", "-F", "#{session_name}"); err == nil && len(strings.Fields(string(raw))) >= 50 {
		return s, errors.New("live session limit reached")
	}
	s.Created = time.Now().UnixMilli()
	if e = os.MkdirAll(root, 0700); e != nil {
		return s, e
	}
	dir := filepath.Join(root, s.ID)
	if e = os.Mkdir(dir, 0700); e != nil {
		return s, e
	}
	data, _ := json.Marshal(s)
	if e = store.WriteFileAtomic(filepath.Join(dir, "session.json"), data, 0600); e != nil {
		_ = os.Remove(dir)
		return s, e
	}
	if e = launch(ctx, root, s); e != nil {
		// This fresh directory contains only our unsent launch metadata.
		_ = os.Remove(filepath.Join(dir, "session.json"))
		_ = os.Remove(dir)
		return s, e
	}
	return s, nil
}

func Resume(ctx context.Context, root, id string) error {
	launchLock.Lock()
	defer launchLock.Unlock()
	s, e := Read(root, id)
	if e != nil {
		return e
	}
	if s.Archive {
		return errors.New("imported conversation is read-only")
	}
	if _, e = tmux(ctx, root, "has-session", "-t", "="+id); e == nil {
		return nil
	}
	if !structured(s.Provider) {
		return errors.New("terminal sessions cannot resume after exit")
	}
	b, e := os.ReadFile(filepath.Join(root, id, "identity"))
	if e != nil || len(b) == 0 {
		return errors.New("no confirmed CLI resume identity")
	}
	return launch(ctx, root, s)
}

func launch(ctx context.Context, root string, s Session) error {
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	// tmux's multi-argument form execs the worker directly. The pane never parses a user-supplied command.
	raw, e := tmux(ctx, root, "new-session", "-d", "-x", "120", "-y", "36", "-s", s.ID, "-c", "/", exe, "native-agent-worker", root, s.ID, ";", "set-option", "-g", "prefix", "None", ";", "set-option", "-g", "prefix2", "None")
	if e != nil {
		return fmt.Errorf("tmux launch: %w (%s)", e, strings.TrimSpace(string(raw)))
	}
	return nil
}

type Page struct {
	Events []Event `json:"events"`
	Cursor int64   `json:"cursor"`
	More   bool    `json:"more"`
	Live   bool    `json:"live"`
}

func History(ctx context.Context, root, id string, cursor int64) (Page, error) {
	page := Page{Events: []Event{}, Cursor: cursor}
	if _, e := Read(root, id); e != nil {
		return page, e
	}
	if cursor < 0 {
		return page, errors.New("invalid cursor")
	}
	_, e := tmux(ctx, root, "has-session", "-t", "="+id)
	page.Live = e == nil
	f, e := os.Open(filepath.Join(root, id, "events.jsonl"))
	if os.IsNotExist(e) && cursor == 0 {
		return page, nil
	}
	if e != nil {
		return page, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return page, e
	}
	if cursor > st.Size() {
		return page, errors.New("cursor beyond end")
	}
	if _, e = f.Seek(cursor, io.SeekStart); e != nil {
		return page, e
	}
	r := bufio.NewReader(f)
	for len(page.Events) < 200 && page.Cursor-cursor < 1<<20 {
		b, e := r.ReadBytes('\n')
		if e == io.EOF {
			break
		}
		if e != nil {
			return page, e
		}
		var event Event
		if e = json.Unmarshal(b, &event); e != nil {
			return page, e
		}
		page.Events = append(page.Events, event)
		page.Cursor += int64(len(b))
	}
	page.More = page.Cursor < st.Size() && len(page.Events) > 0
	return page, nil
}
func Send(ctx context.Context, root, id string, a Action) error {
	if _, e := Read(root, id); e != nil {
		return e
	}
	if !validID.MatchString(a.ID) {
		return errors.New("invalid action ID")
	}
	b, e := os.ReadFile(filepath.Join(root, id, "endpoint"))
	if e != nil {
		return errors.New("session controller unavailable")
	}
	dial := net.Dialer{Timeout: 2 * time.Second}
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return dial.DialContext(ctx, "unix", string(b))
	}}
	data, _ := json.Marshal(a)
	req, e := http.NewRequestWithContext(ctx, "POST", "http://worker/action", bytes.NewReader(data))
	if e != nil {
		return e
	}
	response, e := (&http.Client{Transport: tr, Timeout: 6 * time.Second}).Do(req)
	if e != nil {
		return errors.New("session controller unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != 204 {
		msg, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
		return errors.New(strings.TrimSpace(string(msg)))
	}
	return nil
}

// For scheduled shell jobs only. Text travels on stdin to a named buffer and
// is never interpreted by the tmux command parser. The HTTP API disallows this verb.
func shellInput(ctx context.Context, root, id string, a Action) error {
	if len(a.Text) > 100<<10 || strings.ContainsRune(a.Text, 0) {
		return errors.New("invalid shell input")
	}
	name := "input-" + a.ID
	pane := id + ":0.0"
	cmd := exec.CommandContext(ctx, "tmux", "-L", Socket(root), "load-buffer", "-b", name, "-")
	cmd.Env = privateEnv()
	cmd.Stdin = strings.NewReader(a.Text)
	if err := cmd.Run(); err != nil {
		return err
	}
	_, err := tmux(ctx, root, "paste-buffer", "-d", "-b", name, "-t", pane, ";", "send-keys", "-t", pane, "Enter")
	if err != nil {
		return &deliveryError{err}
	}
	return nil
}

// VisitEvents reads one stable journal prefix. A concurrent partial final
// record is left for the next observation.
func VisitEvents(ctx context.Context, root, id string, visit func(Event)) error {
	if _, err := Read(root, id); err != nil {
		return err
	}
	file, err := os.Open(filepath.Join(root, id, "events.jsonl"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		return err
	}
	reader := bufio.NewReader(io.LimitReader(file, st.Size()))
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := reader.ReadBytes('\n')
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		var e Event
		if err := json.Unmarshal(line, &e); err != nil {
			return err
		}
		visit(e)
	}
}
