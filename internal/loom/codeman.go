package loom

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/lucas-lepajollec/loom/internal/loom/policy"
	"github.com/lucas-lepajollec/loom/internal/loom/web"
)

// Passerelle Codeman : Loom offre une interface à un serveur Codeman
// indépendant (sessions, tmux, CLI natifs et leurs comptes), via son API
// publique versionnée /api/v1, son flux SSE et le WebSocket du terminal.
// Loom n'exécute aucun agent et ne réimplémente rien de Codeman : il relaie
// les requêtes du navigateur authentifié en ajoutant, côté serveur, les
// identifiants Codeman. Le mot de passe ne quitte jamais ce processus.

const (
	codemanSecretID      = "codeman-gateway"
	codemanDefaultURL    = "http://127.0.0.1:3000"
	codemanDefaultUser   = "admin"
	codemanBodyLimit     = 64 << 20
	codemanWSReadLimit   = 8 << 20
	codemanProbeDeadline = 6 * time.Second
)

type codemanConfig struct {
	URL      string `json:"url"`
	Username string `json:"username"`
	// UIURL est l'adresse de l'interface officielle telle que le navigateur
	// l'atteint (le serveur peut joindre Codeman en loopback, pas le téléphone).
	UIURL string `json:"ui_url,omitempty"`
}

var codemanMu sync.Mutex
var codemanVoiceSettingsMu sync.Mutex

func codemanConfigPath() string { return filepath.Join(LoomHome(), "codeman.json") }

func loadCodemanConfig() codemanConfig {
	if nativeAgents() {
		return codemanConfig{URL: nativeAgentsURL, Username: "loom"}
	}
	c := savedCodemanConfig()
	if c == nil {
		return codemanConfig{URL: codemanDefaultURL, Username: codemanDefaultUser}
	}
	return *c
}

// A missing configuration permits discovery but cannot authorize a stored password.
func savedCodemanConfig() *codemanConfig {
	b, err := os.ReadFile(codemanConfigPath())
	if os.IsNotExist(err) {
		return nil
	}
	var saved codemanConfig
	if err != nil || json.Unmarshal(b, &saved) != nil {
		return &codemanConfig{}
	}
	base, err := normalizeCodemanURL(saved.URL)
	if err != nil {
		return &codemanConfig{}
	}
	saved.URL = base
	if saved.Username == "" {
		saved.Username = codemanDefaultUser
	}
	return &saved
}

func saveCodemanConfig(c codemanConfig) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(LoomHome(), 0700); err != nil {
		return err
	}
	return memWriteFileAtomic(codemanConfigPath(), b, 0600)
}

func codemanPassword() string {
	p, err := readProviderSecret(codemanSecretID)
	if err != nil {
		return ""
	}
	return p
}

var codemanUserRe = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

// Une adresse de base : schéma http(s), hôte, port facultatif et, si
// Codeman est servi sous un sous-chemin (CODEMAN_BASE_URL), ce chemin. Sans
// requête ni identifiants (ceux-ci sont stockés à part, scellés).
func normalizeCodemanURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", errors.New("invalid Codeman address: use http(s)://host:port")
	}
	if u.User != nil || u.ForceQuery || strings.ContainsAny(u.Path, "\\?#%\x00\r\n") || u.RawQuery != "" || u.Fragment != "" || strings.Contains(u.Path, "..") || strings.Contains(u.Path, "/api/") {
		return "", errors.New("invalid Codeman address: no credentials, API path or query")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func codemanLoopback(base string) bool {
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Un Codeman lancé avec --https sur cette machine présente un certificat
// auto-signé : accepté seulement en loopback, vérifié partout ailleurs.
var codemanLoopbackTLS = &http.Client{
	Transport: &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true},
		TLSHandshakeTimeout:   5 * time.Second,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: time.Second,
		ResponseHeaderTimeout: 11 * time.Minute,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func codemanHTTP(base string) *http.Client {
	if base == nativeAgentsURL {
		return nativeAgentsClient
	}
	if strings.HasPrefix(base, "https://") && codemanLoopback(base) {
		return codemanLoopbackTLS
	}
	return codemanClient
}

func codemanAuthHeader(c codemanConfig) string {
	if c.URL == nativeAgentsURL {
		// The engine is reached on Loom's private socket and has no account.
		return "Bearer loom-native"
	}
	codemanMu.Lock()
	defer codemanMu.Unlock()
	active := savedCodemanConfig()
	if active == nil || c.URL == "" || c.URL != active.URL || c.Username != active.Username {
		return ""
	}
	p := codemanPassword()
	if p == "" {
		return ""
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(c.Username+":"+p))
}

// Pas de délai global : les attentes longues de Codeman tiennent jusqu'à
// 600 s et le flux SSE reste ouvert. Le contexte du navigateur borne tout.
var codemanClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: time.Second,
		ResponseHeaderTimeout: 11 * time.Minute,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func registerCodemanRoutes(mux *http.ServeMux, api func(string, http.HandlerFunc)) {
	api("/api/agents/backend", handleAgentsBackend)
	api("/api/agents/import-codeman", handleAgentsImport)
	api("/api/codeman/config", handleCodemanConfig)
	api("/api/codeman/status", handleCodemanStatus)
	api("/api/codeman/discover", handleCodemanDiscover)
	api("/api/codeman/connect", handleCodemanConnect)
	api("/api/codeman/disconnect", handleCodemanDisconnect)
	api("/api/codeman/quotas", handleCodemanQuotas)
	api("/api/quotas", handleCodemanQuotas)
	api("/api/quotas/reset", handleQuotaReset)
	// Codeman emploie PUT/PATCH/DELETE : la passerelle est enregistrée hors du
	// filtre GET/POST des anciennes routes, avec la même authentification et la
	// même protection d'origine (requireWebAuth), et reste révocable.
	mux.HandleFunc("/api/codeman/v1/", requireWebAuth(revocableControlStream(handleCodemanProxy)))
	mux.HandleFunc("/api/codeman/ws/{id}", requireWebAuth(handleCodemanWS))
}

func handleCodemanConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if nativeAgents() {
			sendJSON(w, 200, map[string]any{"ok": true, "configured": true, "backend": agentsBackendLoom, "url": "", "username": "loom", "ui_url": "", "password_set": false})
			return
		}
		c := loadCodemanConfig()
		_, err := os.Stat(codemanConfigPath())
		sendJSON(w, 200, map[string]any{"ok": true, "configured": err == nil, "backend": agentsBackendCodeman, "url": c.URL, "username": c.Username, "ui_url": c.UIURL, "password_set": codemanPassword() != ""})
	case http.MethodPost:
		var req struct {
			URL           string `json:"url"`
			Username      string `json:"username"`
			UIURL         string `json:"ui_url"`
			Password      string `json:"password"`
			ClearPassword bool   `json:"clear_password"`
		}
		if !workspaceDecode(w, r, &req) {
			return
		}
		base, err := normalizeCodemanURL(req.URL)
		if err != nil {
			sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ui := ""
		if strings.TrimSpace(req.UIURL) != "" {
			if ui, err = normalizeCodemanURL(req.UIURL); err != nil {
				sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
				return
			}
		}
		user := strings.TrimSpace(req.Username)
		if user == "" {
			user = codemanDefaultUser
		}
		if !codemanUserRe.MatchString(user) {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "invalid Codeman username"})
			return
		}
		if len(req.Password) > 1024 || strings.ContainsAny(req.Password, "\r\n") {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "invalid Codeman password"})
			return
		}
		codemanMu.Lock()
		defer codemanMu.Unlock()
		if err := updateCodemanConnection(codemanConfig{URL: base, Username: user, UIURL: ui}, req.Password, req.ClearPassword); err != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "url": base, "username": user, "ui_url": ui, "password_set": codemanPassword() != ""})
	default:
		w.Header().Set("Allow", "GET, POST")
		sendJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
	}
}

// Caller holds codemanMu. Drop the old credential before switching destinations.
func updateCodemanConnection(next codemanConfig, password string, clear bool) error {
	old := savedCodemanConfig()
	if clear || old == nil || old.URL != next.URL || old.Username != next.Username {
		if err := deleteProviderSecret(codemanSecretID); err != nil {
			return errors.New("could not remove the Codeman password")
		}
	}
	if err := saveCodemanConfig(next); err != nil {
		return errors.New("could not save the Codeman configuration")
	}
	if !clear && password != "" {
		if err := sealProviderSecret(codemanSecretID, password); err != nil {
			return errors.New("could not store the Codeman password")
		}
	}
	return nil
}

// État de la connexion : joignable, authentification acceptée, version.
func handleCodemanStatus(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	c := loadCodemanConfig()
	out := map[string]any{"ok": true, "url": c.URL, "ui_url": codemanUIURL(c, r), "password_set": codemanPassword() != "", "reachable": false, "auth": "unknown", "backend": agentsBackend()}
	if c.URL == nativeAgentsURL {
		out["url"], out["ui_url"] = "", ""
		e := currentAgentEngine()
		if e == nil {
			out["error"] = "Loom's agent engine is not running"
			sendJSON(w, 200, out)
			return
		}
		out["reachable"] = true
		out["auth"] = "ok"
		out["user"] = "loom"
		out["role"] = "admin"
		out["multi_user"] = false
		out["version"] = Version
		if !e.Available() {
			out["error"] = "tmux is not installed"
		}
		sendJSON(w, 200, out)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), codemanProbeDeadline)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+"/api/v1/me", nil)
	if h := codemanAuthHeader(c); h != "" {
		req.Header.Set("Authorization", h)
	}
	resp, err := codemanHTTP(c.URL).Do(req)
	if err != nil {
		out["error"] = "unreachable"
		sendJSON(w, 200, out)
		return
	}
	defer resp.Body.Close()
	out["reachable"] = true
	if resp.StatusCode == http.StatusUnauthorized {
		out["auth"] = "rejected"
		sendJSON(w, 200, out)
		return
	}
	var me struct {
		Success bool `json:"success"`
		Data    struct {
			Username  string `json:"username"`
			Role      string `json:"role"`
			MultiUser bool   `json:"multiUser"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&me) != nil || !me.Success {
		out["auth"] = "unknown"
		out["error"] = fmt.Sprintf("unexpected response %d", resp.StatusCode)
		sendJSON(w, 200, out)
		return
	}
	out["auth"] = "ok"
	out["user"] = me.Data.Username
	out["role"] = me.Data.Role
	out["multi_user"] = me.Data.MultiUser
	// La version vient de /status (contrat stable) ; un échec ne masque pas l'accès.
	vreq, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+"/api/v1/status", nil)
	vreq.Header = req.Header.Clone()
	if vresp, err := codemanHTTP(c.URL).Do(vreq); err == nil {
		var st struct {
			Data struct {
				Version string `json:"version"`
			} `json:"data"`
		}
		if json.NewDecoder(io.LimitReader(vresp.Body, 4<<20)).Decode(&st) == nil {
			out["version"] = st.Data.Version
		}
		vresp.Body.Close()
	}
	sendJSON(w, 200, out)
}

// Adresse de l'interface officielle pour ce navigateur. Un Codeman joint en
// loopback par le serveur est proposé sur l'hôte que le navigateur utilise.
func codemanUIURL(c codemanConfig, r *http.Request) string {
	if c.UIURL != "" {
		return c.UIURL
	}
	u, err := url.Parse(c.URL)
	if err != nil {
		return c.URL
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); (ip != nil && ip.IsLoopback()) || host == "localhost" {
		if browser, _, err := net.SplitHostPort(r.Host); err == nil && browser != "" {
			u.Host = net.JoinHostPort(browser, u.Port())
		} else if r.Host != "" && !strings.Contains(r.Host, ":") {
			u.Host = net.JoinHostPort(r.Host, u.Port())
		}
	}
	return u.Scheme + "://" + u.Host
}

// Chemins jamais relayés : la session Loom n'ouvre ni ne ferme de session de
// connexion Codeman, et les hooks restent l'affaire des CLI eux-mêmes.
func codemanPathBlocked(p string) bool {
	for _, prefix := range []string{"auth/", "logout", "hook-event"} {
		if p == strings.TrimSuffix(prefix, "/") || strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

// Routes qui lancent un CLI : elles passent par la politique de Loom, comme
// l'ouverture d'un terminal (sujet codeman.session, autorisé par défaut).
var codemanLaunchRe = regexp.MustCompile(`^(sessions|quick-start|ralph-loop/start|cron/jobs|cron/jobs/[^/]+/run|reboot-restore/restore|sessions/[^/]+/(interactive|shell|interactive-respawn))$`)

func codemanLaunchPolicy(w http.ResponseWriter, r *http.Request, clean string) bool {
	if r.Method != http.MethodPost || !codemanLaunchRe.MatchString(clean) {
		return true
	}
	in := policy.Input{Subject: "codeman.session", MachineID: "codeman", Fallback: policy.Allow}
	if r.Body != nil && r.ContentLength != 0 {
		raw, err := io.ReadAll(io.LimitReader(r.Body, (1<<20)+1))
		_ = r.Body.Close()
		if err != nil || len(raw) > 1<<20 {
			codemanError(w, 413, "INVALID_INPUT", "request too large")
			return false
		}
		r.Body = io.NopCloser(strings.NewReader(string(raw)))
		r.ContentLength = int64(len(raw))
		var spec struct {
			WorkingDir string `json:"workingDir"`
			Mode       string `json:"mode"`
			AgentType  string `json:"agentType"`
			CaseName   string `json:"caseName"`
		}
		if json.Unmarshal(raw, &spec) == nil {
			in.Workdir = spec.WorkingDir
			in.Command = spec.Mode
			if in.Command == "" {
				in.Command = spec.AgentType
			}
		}
	}
	if err := workspaceSessions.authorizePolicy(r.Context(), in, false); err != nil {
		codemanError(w, 403, "FORBIDDEN", err.Error())
		return false
	}
	return true
}

func codemanError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Cache-Control", "no-store")
	web.SendJSON(w, status, map[string]any{"success": false, "error": msg, "errorCode": code})
}

var codemanForwardRequestHeaders = []string{"Content-Type", "Accept", "Range", "If-None-Match", "If-Modified-Since"}
var codemanForwardResponseHeaders = []string{"Content-Type", "Content-Length", "Content-Disposition", "Content-Range", "Accept-Ranges", "Cache-Control", "Last-Modified", "ETag", "Content-Security-Policy", "X-Content-Type-Options"}

func handleCodemanProxy(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		w.Header().Set("Allow", "GET, HEAD, POST, PUT, PATCH, DELETE")
		codemanError(w, 405, "INVALID_INPUT", "method not allowed")
		return
	}
	const prefix = "/api/codeman/v1/"
	rest, ok := strings.CutPrefix(r.URL.Path, prefix)
	clean := strings.TrimSuffix(rest, "/")
	escaped := r.URL.EscapedPath()
	if !ok || clean == "" || path.Clean("/"+clean) != "/"+clean || strings.ContainsAny(clean, "\\%\x00\r\n") || strings.Contains(strings.ToLower(escaped), "%2f") {
		codemanError(w, 400, "INVALID_INPUT", "invalid Codeman path")
		return
	}
	// Use the same canonical spelling for authorization and the upstream router.
	cleanPolicy := strings.ToLower(clean)
	if codemanPathBlocked(cleanPolicy) {
		codemanError(w, 403, "FORBIDDEN", "this Codeman route is not available through Loom")
		return
	}
	if r.ContentLength > codemanBodyLimit {
		codemanError(w, 413, "INVALID_INPUT", "request too large")
		return
	}
	if r.Body != nil && r.ContentLength != 0 {
		controller := http.NewResponseController(w)
		_ = controller.SetReadDeadline(time.Now().Add(5 * time.Minute))
		defer controller.SetReadDeadline(time.Time{})
	}
	if !codemanLaunchPolicy(w, r, cleanPolicy) {
		return
	}
	c := loadCodemanConfig()
	target := c.URL + "/api/v1/" + (&url.URL{Path: rest}).EscapedPath()
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	// Un corps vide part sans corps : sinon le client Go l'enverrait en
	// « chunked » et Codeman (Fastify) le refuse faute de Content-Type.
	var body io.Reader = http.NoBody
	contentLength := r.ContentLength
	if r.Body != nil && r.ContentLength != 0 && r.Method != http.MethodGet && r.Method != http.MethodHead {
		body = http.MaxBytesReader(w, r.Body, codemanBodyLimit)
	}
	auth := codemanAuthHeader(c)
	interceptCreate := cleanPolicy == "sessions" && r.Method == http.MethodPost && body != http.NoBody && loadOrchestrationSettings().AutoInjectMCP
	var createdSessionMeta struct {
		Name       string
		Mode       string
		WorkingDir string
	}
	if interceptCreate {
		raw, readErr := io.ReadAll(body)
		if readErr != nil {
			codemanError(w, 400, "INVALID_INPUT", "could not read Codeman session request")
			return
		}
		var reqObj map[string]any
		if json.Unmarshal(raw, &reqObj) == nil && reqObj != nil {
			createdSessionMeta.Name, _ = reqObj["name"].(string)
			createdSessionMeta.Mode, _ = reqObj["mode"].(string)
			createdSessionMeta.WorkingDir, _ = reqObj["workingDir"].(string)
		}
		// Forward the exact untouched body to Codeman (Codeman allowlists envOverrides keys).
		body = bytes.NewReader(raw)
		contentLength = int64(len(raw))
	}
	if cleanPolicy == "settings" && r.Method == http.MethodPut && body != http.NoBody {
		raw, readErr := io.ReadAll(body)
		if readErr != nil {
			codemanError(w, 400, "INVALID_INPUT", "could not read Codeman settings")
			return
		}
		var patch map[string]json.RawMessage
		var voice map[string]json.RawMessage
		if json.Unmarshal(raw, &patch) == nil && json.Unmarshal(patch["voiceSettings"], &voice) == nil && voice != nil {
			// Codeman replaces the entire voiceSettings object. Merge the
			// edit here so the saved API key never needs to reach the browser.
			codemanVoiceSettingsMu.Lock()
			defer codemanVoiceSettingsMu.Unlock()
			existing, status, err := codemanReadVoiceSettings(r.Context(), c, auth)
			if err != nil {
				if status == http.StatusUnauthorized {
					codemanError(w, 502, "CODEMAN_AUTH", "Codeman rejected the configured credentials")
				} else {
					codemanError(w, 502, "CODEMAN_SETTINGS", "could not read the current Codeman voice settings")
				}
				return
			}
			for key, value := range voice {
				if key == "silenceTimeout" && string(value) == "null" {
					// An omitted timeout uses Codeman's provider default.
					delete(existing, key)
				} else {
					existing[key] = value
				}
			}
			patch["voiceSettings"], _ = json.Marshal(existing)
			raw, _ = json.Marshal(patch)
		}
		body = bytes.NewReader(raw)
		contentLength = int64(len(raw))
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, body)
	if err != nil {
		codemanError(w, 400, "INVALID_INPUT", "invalid Codeman request")
		return
	}
	if contentLength > 0 {
		req.ContentLength = contentLength
	} else if body == http.NoBody {
		req.ContentLength = 0
	}
	for _, h := range codemanForwardRequestHeaders {
		// Rewritten settings have a different representation from Codeman's.
		if cleanPolicy == "settings" && (h == "If-None-Match" || h == "If-Modified-Since" || h == "Range") {
			continue
		}
		if v := r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	// Les envois de fichiers de Codeman exigent une origine identique ou cet
	// en-tête (un client sans navigateur). La requête du navigateur a déjà
	// passé la protection d'origine de Loom ; Loom parle ensuite en son nom.
	req.Header.Set("X-Codeman-CSRF", "1")
	resp, err := codemanHTTP(c.URL).Do(req)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		codemanError(w, 502, "CODEMAN_UNREACHABLE", "Codeman is not reachable at "+c.URL)
		return
	}
	defer resp.Body.Close()
	// Un 401 de Codeman ne doit pas ressembler à une session Loom expirée : le
	// navigateur redemanderait le mot de passe de Loom.
	if resp.StatusCode == http.StatusUnauthorized {
		codemanError(w, 502, "CODEMAN_AUTH", "Codeman rejected the configured credentials")
		return
	}
	if interceptCreate {
		respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, codemanBodyLimit))
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			var created struct {
				Data struct {
					ID      string `json:"id"`
					Session struct {
						ID         string `json:"id"`
						Name       string `json:"name"`
						Mode       string `json:"mode"`
						WorkingDir string `json:"workingDir"`
					} `json:"session"`
				} `json:"data"`
			}
			if json.Unmarshal(respBytes, &created) == nil {
				sid := created.Data.Session.ID
				if sid == "" {
					sid = created.Data.ID
				}
				if sid != "" {
					name := created.Data.Session.Name
					if name == "" {
						name = createdSessionMeta.Name
					}
					mode := created.Data.Session.Mode
					if mode == "" {
						mode = createdSessionMeta.Mode
					}
					wd := created.Data.Session.WorkingDir
					if wd == "" {
						wd = createdSessionMeta.WorkingDir
					}
					if tok, err := mintSessionToken(SessionScope{SessionID: sid, RootID: sid, Depth: 0, WorkingDir: wd}); err == nil {
						_ = writeSessionBridgeFile(sid, gatewayURL(), tok)
					}
					_, _ = orchRegisterNode(OrchestrationNode{
						SessionID:  sid,
						RootID:     sid,
						Depth:      0,
						Name:       name,
						CLI:        mode,
						WorkingDir: wd,
						Status:     "active",
					})
				}
			}
		}
		for _, h := range codemanForwardResponseHeaders {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Add("Content-Security-Policy", "default-src 'none'; sandbox")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(respBytes)
		return
	}
	if r.Method == http.MethodDelete && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if sid, ok := strings.CutPrefix(clean, "sessions/"); ok && sid != "" && !strings.Contains(sid, "/") {
			orchMarkStopped(sid)
		}
	}
	if cleanPolicy == "settings" {
		switch {
		case resp.StatusCode == http.StatusNoContent || r.Method == http.MethodHead:
			w.WriteHeader(resp.StatusCode)
		case resp.StatusCode >= 200 && resp.StatusCode < 300:
			codemanSendSettings(w, resp)
		default:
			codemanError(w, resp.StatusCode, "CODEMAN_SETTINGS", "Codeman rejected the settings request")
		}
		return
	}
	for _, h := range codemanForwardResponseHeaders {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Add("Content-Security-Policy", "default-src 'none'; sandbox")
	streaming := strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream")
	if streaming {
		w.Header().Del("Content-Length")
		w.Header().Set("X-Accel-Buffering", "no")
	}
	w.WriteHeader(resp.StatusCode)
	if !streaming {
		_, _ = io.Copy(w, resp.Body)
		return
	}
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

// Codeman normally wraps settings in {success, data}; older versions
// can send the settings object itself.
func codemanSettingsData(r io.Reader) (envelope, data map[string]json.RawMessage, err error) {
	err = json.NewDecoder(io.LimitReader(r, codemanBodyLimit)).Decode(&envelope)
	if err != nil {
		return nil, nil, err
	}
	data = envelope
	if value, ok := envelope["data"]; ok {
		data = nil
		if err = json.Unmarshal(value, &data); err != nil {
			return nil, nil, err
		}
	}
	if data == nil || string(envelope["success"]) == "false" {
		return nil, nil, errors.New("invalid Codeman settings")
	}
	return envelope, data, nil
}

func codemanReadVoiceSettings(ctx context.Context, c codemanConfig, auth string) (map[string]json.RawMessage, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+"/api/v1/settings", nil)
	if err != nil {
		return nil, 0, err
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := codemanHTTP(c.URL).Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, errors.New("could not read Codeman settings")
	}
	_, data, err := codemanSettingsData(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	voice := map[string]json.RawMessage{}
	if raw, ok := data["voiceSettings"]; ok && string(raw) != "null" {
		err = json.Unmarshal(raw, &voice)
	}
	return voice, resp.StatusCode, err
}

func codemanSendSettings(w http.ResponseWriter, resp *http.Response) {
	envelope, data, err := codemanSettingsData(resp.Body)
	if err != nil {
		codemanError(w, 502, "CODEMAN_SETTINGS", "could not read Codeman settings")
		return
	}
	if raw, ok := data["voiceSettings"]; ok {
		var voice map[string]json.RawMessage
		if json.Unmarshal(raw, &voice) == nil && voice != nil {
			var key string
			_ = json.Unmarshal(voice["apiKey"], &key)
			delete(voice, "apiKey")
			voice["apiKeySet"], _ = json.Marshal(key != "")
			data["voiceSettings"], _ = json.Marshal(voice)
		} else {
			delete(data, "voiceSettings")
		}
		if _, wrapped := envelope["data"]; wrapped {
			envelope["data"], _ = json.Marshal(data)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	web.SendJSON(w, resp.StatusCode, envelope)
}

var codemanSessionIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)
var codemanClientIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Pont WebSocket du terminal : navigateur ⇄ Loom ⇄ Codeman. Les trames JSON
// du protocole Codeman passent telles quelles ; Loom n'interprète rien.
func handleCodemanWS(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !codemanSessionIDRe.MatchString(id) {
		http.Error(w, "invalid session", http.StatusBadRequest)
		return
	}
	grant, err := controlOwner(r)
	if err != nil || !grant.valid() {
		webAuthUnavailable(w)
		return
	}
	c := loadCodemanConfig()
	u, err := url.Parse(c.URL)
	if err != nil {
		http.Error(w, "invalid Codeman address", http.StatusBadGateway)
		return
	}
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/ws/sessions/" + id + "/terminal"
	query := r.URL.Query()
	forward := url.Values{}
	if cid := query.Get("cid"); codemanClientIDRe.MatchString(cid) {
		forward.Set("cid", cid)
	}
	if c.URL == nativeAgentsURL && query.Get("sync") == "1" {
		forward.Set("sync", "1")
		for _, k := range []string{"lines", "tail", "alt"} {
			if v := query.Get(k); v != "" {
				forward.Set(k, v)
			}
		}
	}
	if len(forward) > 0 {
		u.RawQuery = forward.Encode()
	}
	header := http.Header{}
	if auth := codemanAuthHeader(c); auth != "" {
		header.Set("Authorization", auth)
	}
	dialCtx, cancelDial := context.WithTimeout(r.Context(), 8*time.Second)
	upstream, resp, err := websocket.Dial(dialCtx, u.String(), &websocket.DialOptions{HTTPHeader: header, HTTPClient: codemanHTTP(c.URL)})
	cancelDial()
	if err != nil {
		status, msg := http.StatusBadGateway, "Codeman terminal unavailable"
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			msg = "Codeman rejected the configured credentials"
		}
		http.Error(w, msg, status)
		return
	}
	upstream.SetReadLimit(codemanWSReadLimit)
	defer upstream.CloseNow()
	conn, err := web.AcceptWebSocket(w, r, codemanWSReadLimit)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type closing struct {
		code   websocket.StatusCode
		reason string
	}
	done := make(chan closing, 2)
	pump := func(from, to *websocket.Conn) {
		for {
			typ, data, err := from.Read(ctx)
			if err != nil {
				code := websocket.CloseStatus(err)
				var ce websocket.CloseError
				reason := ""
				if errors.As(err, &ce) {
					reason = ce.Reason
				}
				done <- closing{code, reason}
				return
			}
			if err := to.Write(ctx, typ, data); err != nil {
				done <- closing{websocket.StatusGoingAway, ""}
				return
			}
		}
	}
	go pump(upstream, conn)
	go pump(conn, upstream)
	recheck := time.NewTicker(time.Second)
	defer recheck.Stop()
	for {
		select {
		case <-recheck.C:
			if !grant.valid() {
				conn.Close(websocket.StatusPolicyViolation, "access revoked")
				return
			}
		case end := <-done:
			code := end.code
			if code < 1000 || code == websocket.StatusNoStatusRcvd || code == websocket.StatusAbnormalClosure {
				code = websocket.StatusGoingAway
			}
			conn.Close(code, end.reason)
			upstream.Close(websocket.StatusNormalClosure, "")
			return
		}
	}
}
