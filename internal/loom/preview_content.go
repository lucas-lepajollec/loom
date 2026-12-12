package loom

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/tools"
)

const previewDocumentLimit = 96 << 10
const previewDocumentTTL = 20 * time.Minute

type previewDocument struct {
	html    string
	created time.Time
}

var previewDocuments = struct {
	sync.Mutex
	items map[string]previewDocument
}{items: make(map[string]previewDocument)}

func handlePreviewDocument(w http.ResponseWriter, r *http.Request) {
	if !usageVaultAccess(w) {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method == http.MethodPost {
		var req struct {
			HTML string `json:"html"`
		}
		if !workspaceDecode(w, r, &req) {
			return
		}
		if strings.TrimSpace(req.HTML) == "" || len(req.HTML) > previewDocumentLimit {
			filesError(w, errors.New("empty or oversized HTML preview"))
			return
		}
		now := time.Now()
		id := randomID(24)
		previewDocuments.Lock()
		for key, doc := range previewDocuments.items {
			if now.Sub(doc.created) >= previewDocumentTTL {
				delete(previewDocuments.items, key)
			}
		}
		if len(previewDocuments.items) >= 24 {
			oldestKey, oldest := "", now
			for key, doc := range previewDocuments.items {
				if doc.created.Before(oldest) {
					oldestKey, oldest = key, doc.created
				}
			}
			delete(previewDocuments.items, oldestKey)
		}
		previewDocuments.items[id] = previewDocument{html: req.HTML, created: now}
		previewDocuments.Unlock()
		sendJSON(w, 200, map[string]any{"ok": true, "url": "/api/previews/document?id=" + id})
		return
	}
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	if r.Header.Get("Sec-Fetch-Dest") != "iframe" {
		http.NotFound(w, r)
		return
	}
	previewDocuments.Lock()
	doc, ok := previewDocuments.items[r.URL.Query().Get("id")]
	previewDocuments.Unlock()
	if !ok || time.Since(doc.created) >= previewDocumentTTL {
		http.NotFound(w, r)
		return
	}
	// A separate response allows script execution inside the opaque document
	// without relaxing the main UI's CSP or granting any application origin.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; media-src data: blob:; font-src data:; frame-ancestors 'self'; base-uri 'none'; form-action 'none'; sandbox allow-scripts")
	_, _ = w.Write([]byte(doc.html))
}

func previewPublicURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || len(raw) > 2048 || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Hostname() == "" || u.User != nil || u.Port() != "" {
		return nil, errors.New("a public HTTP or HTTPS URL without a custom port is required")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if !strings.Contains(host, ".") || strings.HasSuffix(host, ".local") ||
		(net.ParseIP(host) != nil && !publicIP(net.ParseIP(host))) {
		return nil, errors.New("public URL required (private/local network destinations are not allowed)")
	}
	u.Fragment = ""
	return u, nil
}

func handlePreviewReader(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) || !usageVaultAccess(w) {
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if !workspaceDecode(w, r, &req) {
		return
	}
	u, err := previewPublicURL(req.URL)
	if err != nil {
		filesError(w, err)
		return
	}
	// Reuse the public-only dialer including on redirects. Do not share its
	// cookie jar with reads initiated by a model.
	client := *goHTTPClient
	client.Jar = nil
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		_, err := previewPublicURL(next.URL.String())
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	body, kind, finalURL, err := tools.GoFetch(&client, ctx, u.String())
	if err != nil {
		sendJSON(w, 502, map[string]any{"ok": false, "error": "page unavailable"})
		return
	}
	content, err := tools.PageMarkdown(body, kind, finalURL)
	if err != nil || strings.TrimSpace(content) == "" {
		sendJSON(w, 422, map[string]any{"ok": false, "error": "no readable page content"})
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	sendJSON(w, 200, map[string]any{"ok": true, "content": truncateRunes(content, 30000)})
}
