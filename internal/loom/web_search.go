package loom

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/tools"
)

type searchSettings struct {
	Provider string `json:"provider"`
	URL      string `json:"url,omitempty"`
	Engines  string `json:"engines,omitempty"`
}

var engineName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9 _-]{0,39}$`)
var searchMu sync.Mutex
var searchHTTP = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func readSearchSettings() searchSettings {
	p := searchSettings{Provider: "duckduckgo"}
	getStoreJSON(bkState, "web_search_settings", &p)
	return p
}
func validateSearchSettings(p searchSettings) (searchSettings, error) {
	switch p.Provider {
	case "duckduckgo", "brave", "tavily":
		p.URL, p.Engines = "", ""
	case "searxng":
		p.Engines = strings.TrimSpace(p.Engines)
		if p.Engines != "" {
			engines := strings.Split(p.Engines, ",")
			if len(engines) > 8 {
				return p, errors.New("select up to eight SearXNG engines")
			}
			for i, name := range engines {
				engines[i] = strings.TrimSpace(name)
				if !engineName.MatchString(engines[i]) {
					return p, errors.New("enter valid SearXNG engine names separated by commas")
				}
			}
			p.Engines = strings.Join(engines, ",")
		}
		u, err := url.Parse(strings.TrimSpace(p.URL))
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(p.URL) > 2048 || u.Opaque != "" || (u.Scheme != "https" && !(u.Scheme == "http" && localNetworkHost(u.Hostname()))) {
			return p, errors.New("SearXNG needs an HTTPS URL, or HTTP on your LAN, without credentials/query/fragment")
		}
		if ip := net.ParseIP(u.Hostname()); ip != nil && (ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast()) {
			return p, errors.New("invalid SearXNG host")
		}
		u.Path = strings.TrimRight(u.Path, "/")
		if !strings.HasSuffix(u.Path, "/search") {
			u.Path += "/search"
		}
		p.URL = u.String()
	default:
		return p, errors.New("unknown search provider")
	}
	return p, nil
}
func configuredWebSearch(ctx context.Context, query string, limit int) ([]searchResult, error) {
	p := readSearchSettings()
	key, err := searchKey(p.Provider)
	if err != nil {
		return nil, errors.New("search credential unavailable; reconnect in Settings → Internet")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return tools.Search(ctx, searchHTTP, tools.SearchConfig{Provider: p.Provider, URL: p.URL, Engines: p.Engines, Key: key}, query, limit)
}
func searchKey(provider string) (string, error) {
	if provider == "duckduckgo" {
		return "", nil
	}
	id := "web-search-" + provider
	if _, err := os.Lstat(filepath.Join(providerSecretRoot(), id+".sealed")); os.IsNotExist(err) {
		return "", nil
	}
	return readProviderSecret(id)
}
func handleSearchSettings(w http.ResponseWriter, r *http.Request) {
	if !usageVaultAccess(w) {
		return
	}
	if r.Method == http.MethodPost {
		var req struct {
			Provider string  `json:"provider"`
			URL      string  `json:"url"`
			Engines  string  `json:"engines"`
			Key      *string `json:"key"`
		}
		if !workspaceDecode(w, r, &req) {
			return
		}
		p, err := validateSearchSettings(searchSettings{Provider: req.Provider, URL: req.URL, Engines: req.Engines})
		if err != nil {
			sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		searchMu.Lock()
		defer searchMu.Unlock()
		if req.Key != nil {
			id := "web-search-" + p.Provider
			if len(*req.Key) > 4096 || strings.ContainsAny(*req.Key, "\r\n") {
				sendJSON(w, 400, map[string]any{"ok": false, "error": "invalid search key"})
				return
			}
			if strings.TrimSpace(*req.Key) == "" {
				err = deleteProviderSecret(id)
			} else {
				err = sealProviderSecret(id, strings.TrimSpace(*req.Key))
			}
			if err != nil {
				sendJSON(w, 500, map[string]any{"ok": false, "error": "could not store search credential"})
				return
			}
		}
		if putStoreJSON(bkState, "web_search_settings", p) != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": "could not save search configuration"})
			return
		}
	} else if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	p := readSearchSettings()
	key, err := searchKey(p.Provider)
	if err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": "search credential unavailable"})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "provider": p.Provider, "url": p.URL, "engines": p.Engines, "key_set": key != ""})
}
func handleSearchTest(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) || !usageVaultAccess(w) {
		return
	}
	var req struct {
		Query string `json:"query"`
	}
	if !workspaceDecode(w, r, &req) {
		return
	}
	results, err := configuredWebSearch(r.Context(), req.Query, 3)
	if err != nil {
		sendJSON(w, 502, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "results": results})
}

// Cloud inference gets only web_search. It cannot invoke the local shell,
// filesystem, private memory, MCP or arbitrary URL fetches through this seam.
type cloudWebSearch struct{}

// cloudTools provides the web search and MCP capabilities selected for a turn.
type cloudTools struct {
	web, mcp bool
	hub      *mcpHub
}

func (c cloudTools) Definitions() any {
	defs := []Tool{}
	if c.web {
		defs = append(defs, webSearchTool())
	}
	if c.mcp {
		hub := c.hub
		if hub == nil {
			snapshot := externalMCPHub()
			hub = &snapshot
		}
		defs = append(defs, hub.discussionTools()...)
	}
	return defs
}
func (c cloudTools) Execute(ctx context.Context, name string, args map[string]any) (string, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	return c.ExecuteJSON(ctx, name, raw)
}

func (c cloudTools) ExecuteJSON(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	switch {
	case c.web && name == "web_search":
		var args map[string]any
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", err
		}
		return cloudWebSearch{}.Execute(ctx, name, args)
	case c.mcp && isMCPMetaTool(name):
		return discussionMCPResult(ctx, name, raw), nil
	case c.mcp && isMCPTool(name):
		return discussionDirectMCP(ctx, name, raw)
	}
	return "", errors.New("tool not enabled for this discussion: " + name)
}

func (cloudWebSearch) Definitions() any { return []Tool{webSearchTool()} }

type cloudSearchSource struct {
	nativeWebSource
	ctx context.Context
}

func (s cloudSearchSource) SearchPages(query string, limit int) ([]searchResult, error) {
	return configuredWebSearch(s.ctx, query, limit)
}
func (cloudWebSearch) Execute(ctx context.Context, name string, args map[string]any) (string, error) {
	if name != "web_search" {
		return "", errors.New("this cloud connector only permits web_search")
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return capWebOutput(tools.ToolWebSearch(cloudSearchSource{ctx: ctx}, args)), nil
}
