package loom

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/events"
	agent "github.com/lucas-lepajollec/loom/internal/loom/runtime"
)

// workspaceMu serializes shared state mutations (capabilities, skills, providers).
var workspaceMu sync.Mutex

// workspaceSessions is Loom v2's lightweight runtime core holding cloud
// provider credentials/balances, policy request brokers, and the notification
// service + event bus.
type runtimeSessions struct {
	mu             sync.Mutex
	keys           map[string]string
	balances       *providerBalanceCache
	interactionMu  sync.Mutex
	requests       map[string]*agent.RequestBroker
	pendingPolicy  map[string]*policyPendingItem
	policyConsents policyConsents
	policyWorkers  sync.WaitGroup
	notify         *notificationService
	events         *events.Bus
}

var workspaceSessions = &runtimeSessions{
	keys:          map[string]string{},
	balances:      newProviderBalanceCache(&http.Client{Timeout: providerBalanceTimeout}),
	requests:      map[string]*agent.RequestBroker{},
	pendingPolicy: map[string]*policyPendingItem{},
	events:        events.New(256),
}

func (m *runtimeSessions) hub() *events.Bus {
	if m.events == nil {
		m.events = events.New(256)
	}
	return m.events
}

func (m *runtimeSessions) emitEvent(e events.Event) {
	m.hub().Publish(e)
}

func (m *runtimeSessions) observeHealth(id, title, machineID string, ok, _ bool) {
	t := events.NodeOffline
	status := "unreachable"
	if ok {
		t = events.NodeOnline
		status = "reachable"
	}
	m.emitEvent(events.Event{Type: t, At: time.Now().UnixMilli(), MachineID: machineID, Title: title, Status: status})
}

func (m *runtimeSessions) keyFor(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.keys[id]
}

func (m *runtimeSessions) setKey(id, key string) {
	m.mu.Lock()
	if key == "" {
		delete(m.keys, id)
	} else {
		m.keys[id] = key
	}
	m.mu.Unlock()
}

func (m *runtimeSessions) providers() []CloudProvider {
	raw := allKV(bkProviders)
	out := make([]CloudProvider, 0, len(raw))
	for _, id := range sortedKeys(raw) {
		var p CloudProvider
		if getStoreJSON(bkProviders, id, &p) && p.ID != "" {
			p.Ready = m.keyFor(p.ID) != ""
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func (m *runtimeSessions) providerByID(id string) (CloudProvider, bool) {
	var p CloudProvider
	if !getStoreJSON(bkProviders, id, &p) || p.ID == "" {
		return CloudProvider{}, false
	}
	p.Ready = m.keyFor(p.ID) != ""
	return p, true
}

func (m *runtimeSessions) saveProvider(p CloudProvider, key string) (CloudProvider, error) {
	p.ID = strings.TrimSpace(p.ID)
	p.Name = strings.TrimSpace(p.Name)
	p.Endpoint = strings.TrimRight(strings.TrimSpace(p.Endpoint), "/")
	p.Model = strings.TrimSpace(p.Model)
	if p.ID == "" {
		p.ID = slugID(p.Name)
		if p.ID == "" {
			p.ID = "provider-" + newSessionID()[:8]
		}
	}
	if p.Name == "" {
		return CloudProvider{}, errors.New("provider name required")
	}
	if _, err := validateCloudEndpoint(p.Endpoint); err != nil {
		return CloudProvider{}, err
	}
	if err := putStoreJSON(bkProviders, p.ID, p); err != nil {
		return CloudProvider{}, err
	}
	if strings.TrimSpace(key) != "" {
		m.setKey(p.ID, strings.TrimSpace(key))
	}
	if err := rememberProviderKey(p.ID, m.keyFor(p.ID), p.Remember); err != nil {
		// Non-fatal on headless hosts without keychain: keep in memory.
		if !errors.Is(err, errNoKeychain) {
			return CloudProvider{}, err
		}
	}
	p.Ready = m.keyFor(p.ID) != ""
	return p, nil
}

func (m *runtimeSessions) deleteProvider(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("provider id required")
	}
	m.setKey(id, "")
	_ = rememberProviderKey(id, "", false)
	return putBytes(bkProviders, id, nil)
}

func (m *runtimeSessions) providerBalances(ctx context.Context, refresh bool) []ProviderBalance {
	providers := m.providers()
	out := make([]ProviderBalance, 0, len(providers))
	for _, p := range providers {
		key := m.keyFor(p.ID)
		if key == "" {
			b, _, _ := providerBalanceDescriptor(p)
			b.Error = "API key not loaded"
			out = append(out, b)
			continue
		}
		out = append(out, m.balances.read(ctx, p, key, refresh))
	}
	return out
}

func (m *runtimeSessions) get(id string) (bool, bool) {
	m.interactionMu.Lock()
	_, ok := m.requests[id]
	m.interactionMu.Unlock()
	return ok, ok
}

func (m *runtimeSessions) installRuntimeShutdown() {}

// ---- Cloud provider HTTP handlers ----

func handleProviders(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "providers": workspaceSessions.providers()})
}

func handleProviderSave(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		ID             string         `json:"id"`
		Name           string         `json:"name"`
		Endpoint       string         `json:"endpoint"`
		Model          string         `json:"model"`
		Models         []string       `json:"models"`
		ContextWindows map[string]int `json:"context_windows"`
		Remember       bool           `json:"remember"`
		Key            string         `json:"key"`
	}
	if !workspaceDecode(w, r, &req) {
		return
	}
	saved, err := workspaceSessions.saveProvider(CloudProvider{
		ID:             req.ID,
		Name:           req.Name,
		Endpoint:       req.Endpoint,
		Model:          req.Model,
		Models:         req.Models,
		ContextWindows: req.ContextWindows,
		Remember:       req.Remember,
	}, req.Key)
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "provider": saved, "providers": workspaceSessions.providers()})
}

func handleProviderDisconnect(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		ID     string `json:"id"`
		Delete bool   `json:"delete"`
	}
	if !workspaceDecode(w, r, &req) {
		return
	}
	if req.Delete {
		if err := workspaceSessions.deleteProvider(req.ID); err != nil {
			sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
	} else {
		workspaceSessions.setKey(req.ID, "")
		_ = rememberProviderKey(req.ID, "", false)
	}
	sendJSON(w, 200, map[string]any{"ok": true, "providers": workspaceSessions.providers()})
}

// ---- Shared lightweight utilities ----

type machineRunResult struct {
	OK       bool   `json:"ok"`
	Machine  string `json:"machine,omitempty"`
	ExitCode *int   `json:"exit_code,omitempty"`
	TimedOut bool   `json:"timed_out,omitempty"`
	Output   string `json:"output"`
	Trimmed  bool   `json:"trimmed,omitempty"`
	Error    string `json:"error,omitempty"`
}

const machineRunOutputLimit = 64 << 10

func cleanTerminalOutput(b []byte) (string, bool) {
	return strings.ReplaceAll(string(b), "\r\n", "\n"), false
}

func hasTool(name string) bool {
	_, err := lifecycleLookPath(name)
	return err == nil
}

func commandTooLong(n int) error {
	return fmt.Errorf("command too long or contains NUL bytes (%d bytes)", n)
}

func newSessionID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func slugID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func samePath(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if ca == cb {
		return true
	}
	ra, ea := filepath.EvalSymlinks(ca)
	rb, eb := filepath.EvalSymlinks(cb)
	return ea == nil && eb == nil && ra == rb
}

func usageVaultAccess(w http.ResponseWriter) bool {
	if !usageVaultAccessStream() {
		sendJSON(w, 423, map[string]any{"ok": false, "error": "vault locked"})
		return false
	}
	return true
}

func usageVaultAccessStream() bool {
	return !memEncActive() || memUnlocked()
}

func validateCloudEndpoint(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return "", errors.New("enter a valid HTTP(S) provider endpoint URL")
	}
	if u.Scheme == "http" {
		h := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		isLocalName := h == "localhost" || !strings.Contains(h, ".") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".lan") || strings.HasSuffix(h, ".home.arpa")
		if !isLocalName && !localNetworkHost(h) {
			return "", errors.New("HTTPS is required for remote cloud endpoints")
		}
	}
	return raw, nil
}

func localNetworkHost(host string) bool {
	h := strings.TrimSpace(host)
	if h == "" || h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || privateNodeIPv4(h))
}

func unquoteValue(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func parseEnv(text string) map[string]string {
	out := map[string]string{}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(strings.TrimPrefix(k, "export "))
		if k != "" {
			out[k] = unquoteValue(v)
		}
	}
	return out
}

func formatEnv(kv map[string]string) string {
	keys := sortedKeys(kv)
	var sb strings.Builder
	for _, k := range keys {
		v := kv[k]
		if strings.ContainsAny(v, " \t#\"'") {
			sb.WriteString(k + "=\"" + strings.ReplaceAll(v, "\"", "\\\"") + "\"\n")
		} else {
			sb.WriteString(k + "=" + v + "\n")
		}
	}
	return sb.String()
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func handleDomainEvents(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		sendJSON(w, 500, map[string]any{"ok": false, "error": "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(200)
	flusher.Flush()
	ch, cancel := workspaceSessions.hub().Subscribe()
	defer cancel()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			_, _ = io.WriteString(w, ": ping\n\n")
			flusher.Flush()
		case ev, ok := <-ch:
			if !ok {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		}
	}
}

func quoteValue(v string) string {
	if strings.ContainsAny(v, " \t#\"'") {
		return "\"" + strings.ReplaceAll(v, "\"", "\\\"") + "\""
	}
	return v
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return string(r[:max])
	}
	return string(r[:max-1]) + "…"
}

func copyLimited(dst io.Writer, src io.Reader, limit int64) (int64, error) {
	return io.Copy(dst, io.LimitReader(src, limit))
}

func notifyEvent(kind events.Type, title, summary string) {
	workspaceSessions.emitEvent(events.Event{
		Type:    kind,
		At:      time.Now().UnixMilli(),
		Title:   title,
		Summary: summary,
	})
}

var goHTTPClient = &http.Client{Timeout: 30 * time.Second}
