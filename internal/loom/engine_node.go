package loom

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	engineNodeState     = "engine_node"
	engineNodeWebKeyAAD = "loom/engine-node/web-key"
	engineNodeAPIKeyAAD = "loom/engine-node/api-key"
)

func sealEngineNode(n *engineNode) (*engineNode, error) {
	if n == nil {
		return nil, nil
	}
	cp := *n
	var err error
	if cp.WebKey != "" {
		cp.WebKey, err = sealInlineSecret(engineNodeWebKeyAAD, cp.WebKey)
		if err != nil {
			return nil, err
		}
	}
	if cp.APIKey != "" {
		cp.APIKey, err = sealInlineSecret(engineNodeAPIKeyAAD, cp.APIKey)
		if err != nil {
			return nil, err
		}
	}
	return &cp, nil
}

func unsealEngineNode(n *engineNode) (bool, error) {
	if n == nil {
		return false, nil
	}
	var migrated bool
	if n.WebKey != "" {
		plain, wasPlain, err := openInlineSecret(engineNodeWebKeyAAD, n.WebKey)
		if err != nil {
			return false, err
		}
		n.WebKey = plain
		migrated = migrated || wasPlain
	}
	if n.APIKey != "" {
		plain, wasPlain, err := openInlineSecret(engineNodeAPIKeyAAD, n.APIKey)
		if err != nil {
			return false, err
		}
		n.APIKey = plain
		migrated = migrated || wasPlain
	}
	return migrated, nil
}

// engineNode preserves wire/bbolt compatibility with paired Loom Nodes.
type engineNode struct {
	ProfileID string   `json:"profile_id,omitempty"`
	NodeID    string   `json:"node_id,omitempty"`
	Modules   []string `json:"modules,omitempty"`
	Handshake int      `json:"handshake,omitempty"`
	URL       string   `json:"url"`
	WebKey    string   `json:"web_key"`
	V1        string   `json:"v1,omitempty"`
	APIKey    string   `json:"api_key,omitempty"`
	Hostname  string   `json:"hostname"`
	Role      string   `json:"role,omitempty"`
	Version   string   `json:"version"`
	LinkedAt  int64    `json:"linked_at"`
	Direct    bool     `json:"direct,omitempty"`
}

var (
	engineNodeMu    sync.Mutex
	engineNodeCache *engineNode
	engineNodeRead  bool
	engineNodePath  string
)

// currentEngineNode returns any legacy linked node stored in engine_node state.
func currentEngineNode() *engineNode {
	engineNodeMu.Lock()
	defer engineNodeMu.Unlock()
	if path := dbPath(); engineNodePath != path {
		engineNodePath = path
		engineNodeCache, engineNodeRead = nil, false
	}
	if !engineNodeRead {
		var n engineNode
		if getStoreJSON(bkState, engineNodeState, &n) && n.URL != "" {
			if migrated, err := unsealEngineNode(&n); err == nil {
				engineNodeCache = &n
				if migrated {
					if sealed, serr := sealEngineNode(&n); serr == nil {
						_ = putStoreJSON(bkState, engineNodeState, sealed)
					}
				}
			}
		}
		engineNodeRead = true
	}
	return engineNodeCache
}

// nodeControlGet sends an authenticated GET to an allowlisted control endpoint
// on a linked Loom node.
func nodeControlGet(ctx context.Context, n *engineNode, endpoint string) (*http.Response, error) {
	if n == nil {
		return nil, errors.New("missing node")
	}
	req, err := nodeControlRequest(ctx, http.MethodGet, n.URL, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+n.WebKey)
	return nodeControlClient(n).Do(req)
}

// nodeControlRequest builds a request to an allowlisted control endpoint of a
// node on the local network.
func nodeControlRequest(ctx context.Context, method, rawURL, endpoint string, body io.Reader) (*http.Request, error) {
	_, parsed, err := cleanNodeURL(rawURL)
	if err != nil {
		return nil, err
	}
	var scheme string
	var defaultPort int
	switch strings.ToLower(parsed.Scheme) {
	case "http":
		scheme, defaultPort = "http", 80
	case "https":
		scheme, defaultPort = "https", 443
	default:
		return nil, errors.New("unsupported scheme")
	}
	portNum := defaultPort
	if p := parsed.Port(); p != "" {
		num, err := strconv.Atoi(p)
		if err != nil || num < 1 || num > 65535 {
			return nil, errors.New("invalid node port")
		}
		portNum = num
	}
	host := parsed.Hostname()
	if host == "" {
		return nil, errors.New("missing node host")
	}
	var resolvedIP net.IP
	hostHeader := ""
	if ip := net.ParseIP(host); ip != nil {
		resolvedIP = ip
	} else {
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil || len(ips) == 0 {
			return nil, errors.New("cannot resolve node host")
		}
		resolvedIP = ips[0].IP
		hostHeader = parsed.Host
	}
	if !localNetworkHost(resolvedIP.String()) {
		return nil, errors.New("node host must be on the local network")
	}
	var query string
	if path, raw, found := strings.Cut(endpoint, "?"); found {
		if path != "/api/node/folders" {
			return nil, errors.New("unsupported node control query")
		}
		values, err := url.ParseQuery(raw)
		if err != nil || len(values) != 1 || len(values["path"]) != 1 {
			return nil, errors.New("invalid node folder query")
		}
		endpoint, query = path, values.Encode()
	}
	var fixedPath string
	switch endpoint {
	case "/api/status", "/api/ping", "/api/node/folders", nodeExecPath,
		"/api/node/observe", "/api/node/inventory", "/api/node/ssh",
		"/api/node/local-ai", "/api/node/agents", "/api/node/modules",
		"/api/startup", "/api/update", "/api/update/apply":
		fixedPath = endpoint
	default:
		return nil, errors.New("unsupported node control endpoint")
	}
	target := url.URL{
		Scheme:   scheme,
		Host:     net.JoinHostPort(resolvedIP.String(), strconv.Itoa(portNum)),
		Path:     fixedPath,
		RawQuery: query,
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, err
	}
	if hostHeader != "" {
		req.Host = hostHeader
	}
	return req, nil
}

func handleNodeInfo(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	hash, err := webKeyHashErr()
	if err != nil {
		webAuthUnavailable(w)
		return
	}
	if hash == "" || !checkBearer(r, hash) || r.Header.Get("Origin") != "" {
		sendJSON(w, 403, map[string]any{"ok": false, "error": "machine access requires the Loom control key"})
		return
	}
	host, _ := os.Hostname()
	sendJSON(w, 200, map[string]any{
		"ok":        true,
		"hostname":  host,
		"version":   Version,
		"handshake": nodeHandshake,
		"modules":   nodeModules(),
	})
}

var nodeClient = &http.Client{
	Timeout:       15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func tuneDefaultHTTPTransport() {
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		if tr.MaxIdleConns < 64 {
			tr.MaxIdleConns = 64
		}
		if tr.MaxIdleConnsPerHost < 16 {
			tr.MaxIdleConnsPerHost = 16
		}
	}
}

func cleanNodeURL(raw string) (string, *url.URL, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return "", nil, errors.New("invalid address (e.g. http://192.168.1.20:2511)")
	}
	if u.Scheme == "http" && !localNetworkHost(u.Hostname()) {
		return "", nil, errors.New("http is only accepted on the local network; use https elsewhere")
	}
	u.Path, u.RawQuery, u.Fragment = "", "", ""
	return u.String(), u, nil
}
