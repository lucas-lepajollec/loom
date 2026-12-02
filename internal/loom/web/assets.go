package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

func contentETag(b []byte) string {
	sum := sha256.Sum256(b)
	return `"` + hex.EncodeToString(sum[:8]) + `"`
}

func etagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		tag := strings.TrimSpace(part)
		tag = strings.TrimPrefix(tag, "W/")
		if tag == "*" || tag == etag {
			return true
		}
	}
	return false
}

const offlineCSP = "default-src 'self'; script-src 'none'; style-src 'self' 'unsafe-inline'; img-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"

// importmapHash computes the CSP 'sha256-...' source for an inline
// <script type="importmap"> element in html, or "" when absent.
func importmapHash(html []byte) string {
	const openTag = `<script type="importmap">`
	const closeTag = `</script>`
	i := bytes.Index(html, []byte(openTag))
	if i < 0 {
		return ""
	}
	rest := html[i+len(openTag):]
	j := bytes.Index(rest, []byte(closeTag))
	if j < 0 {
		return ""
	}
	sum := sha256.Sum256(rest[:j])
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// UIContentSecurityPolicy builds the restrictive CSP for the Loom UI HTML,
// pinning the inline importmap hash when present without allowing unsafe-inline scripts.
func UIContentSecurityPolicy(html []byte) string {
	scriptSrc := "'self'"
	if h := importmapHash(html); h != "" {
		scriptSrc += " " + h
	}
	return "default-src 'self'; script-src " + scriptSrc +
		"; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self' ws: wss:; media-src 'self' blob:; worker-src 'self' blob:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
}

// Assets serves the public UI from supplied filesystems and brand icon bytes.
// It owns no conversation data, application state or mutable package globals.
type Assets struct {
	PreviewFrameSource func(*http.Request) string
	UI                 fs.FS
	NextFS             fs.FS
	Icons              func() map[string][]byte
}

func nextContentType(ext string) string {
	switch ext {
	case ".html":
		return "text/html; charset=utf-8"
	case ".mjs", ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".txt":
		return "text/plain; charset=utf-8"
	}
	return ""
}

func (a Assets) Next(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	rel := strings.TrimPrefix(path.Clean("/"+strings.TrimPrefix(r.URL.Path, "/next")), "/")
	name := "ui/next/" + rel
	if rel == "" || rel == "." {
		name = "ui/next/index.html"
	}
	b, err := fs.ReadFile(a.NextFS, name)
	ext := path.Ext(name)
	if err != nil || nextContentType(ext) == "" {
		// Routes de l'application (#/… n'arrive pas ici, mais /next/chat oui).
		if ext != "" {
			http.NotFound(w, r)
			return
		}
		b, err = fs.ReadFile(a.NextFS, "ui/next/index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ext = ".html"
	}
	if ext == ".html" {
		b = cachedModulePreload(b, a.NextFS)
	}
	ApplySecurityHeaders(w)
	w.Header().Set("Content-Type", nextContentType(ext))
	if ext == ".html" {
		// Developer previews have their own origin and must not embed the
		// control plane to trick the owner into interacting with it.
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		policy := UIContentSecurityPolicy(b)
		if a.PreviewFrameSource != nil {
			policy += "; frame-src 'self'"
			if source := a.PreviewFrameSource(r); source != "" {
				policy += " " + source
			}
		}
		w.Header().Set("Content-Security-Policy", policy)
	}
	w.Header().Set("Cache-Control", "no-cache")
	etag := contentETag(b)
	w.Header().Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if r.Method == http.MethodGet {
		_, _ = w.Write(b)
	}
}

var (
	staticImportRe = regexp.MustCompile(`(?m)^\s*(?:import|export)\s[^'";]*?\bfrom\s*['"]([^'"]+)['"]|^\s*import\s*['"]([^'"]+)['"]`)
	importmapRe    = regexp.MustCompile(`<script type="importmap">([^<]*)</script>`)
	moduleEntryRe  = regexp.MustCompile(`<script type="module" src="(/next/[^"]+)"></script>`)
)

var preloadCache struct {
	sync.Mutex
	key  string
	at   time.Time
	html []byte
}

// cachedModulePreload reuses the import graph for a few seconds: reading
// every module on each page load would cost more than it saves.
func cachedModulePreload(html []byte, nextFS fs.FS) []byte {
	key := contentETag(html)
	preloadCache.Lock()
	defer preloadCache.Unlock()
	if preloadCache.key != key || time.Since(preloadCache.at) > 10*time.Second {
		preloadCache.key, preloadCache.at, preloadCache.html = key, time.Now(), withModulePreload(html, nextFS)
	}
	return preloadCache.html
}

// withModulePreload adds a <link rel="modulepreload"> for every module the
// entry point imports statically. The UI ships as plain ES modules: without
// the list, the browser discovers them one import level at a time, one round
// trip per level, on every reload.
func withModulePreload(html []byte, nextFS fs.FS) []byte {
	m := moduleEntryRe.FindSubmatchIndex(html)
	if m == nil || bytes.Contains(html, []byte(`rel="modulepreload"`)) {
		return html
	}
	bare := map[string]string{}
	if im := importmapRe.FindSubmatch(html); im != nil {
		var spec struct {
			Imports map[string]string `json:"imports"`
		}
		if json.Unmarshal(im[1], &spec) == nil {
			bare = spec.Imports
		}
	}
	entry := string(html[m[2]:m[3]])
	seen := map[string]bool{entry: true}
	queue := []string{entry}
	for len(queue) > 0 {
		url := queue[0]
		queue = queue[1:]
		b, err := fs.ReadFile(nextFS, "ui"+url)
		if err != nil {
			continue
		}
		for _, sm := range staticImportRe.FindAllSubmatch(b, -1) {
			spec := string(sm[1])
			if spec == "" {
				spec = string(sm[2])
			}
			var dep string
			switch {
			case strings.HasPrefix(spec, "./"), strings.HasPrefix(spec, "../"):
				dep = path.Join(path.Dir(url), spec)
			case strings.HasPrefix(spec, "/next/"):
				dep = spec
			default:
				dep = bare[spec]
			}
			if dep != "" && strings.HasPrefix(dep, "/next/") && !seen[dep] {
				seen[dep] = true
				queue = append(queue, dep)
			}
		}
	}
	delete(seen, entry)
	list := make([]string, 0, len(seen))
	for u := range seen {
		list = append(list, u)
	}
	sort.Strings(list)
	var links bytes.Buffer
	for _, u := range list {
		links.WriteString(`<link rel="modulepreload" href="` + u + "\">\n")
	}
	out := make([]byte, 0, len(html)+links.Len())
	out = append(out, html[:m[0]]...)
	out = append(out, links.Bytes()...)
	return append(out, html[m[0]:]...)
}

// handleIndex sert l'interface à la racine.
func (a Assets) Index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.NotFound(w, r)
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/next/"
	a.Next(w, r2)
}

func (a Assets) RegisterPWA(mux *http.ServeMux) {
	for path, b := range a.Icons() {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.WriteHeader(405)
				return
			}
			ApplySecurityHeaders(w)
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "public, max-age=86400")
			if r.Method == http.MethodGet {
				w.Write(b)
			}
		})
	}
	// Polices Geist (OFL) embarquées : Loom reste utilisable hors ligne et
	// n'appelle aucun CDN de polices.
	for path, file := range map[string]string{"/fonts/geist.woff2": "ui/fonts/geist.woff2", "/fonts/geist-mono.woff2": "ui/fonts/geist-mono.woff2"} {
		file := file
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.WriteHeader(405)
				return
			}
			b, err := fs.ReadFile(a.UI, file)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			ApplySecurityHeaders(w)
			w.Header().Set("Content-Type", "font/woff2")
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			if r.Method == http.MethodGet {
				w.Write(b)
			}
		})
	}
	mux.HandleFunc("/offline.html", func(w http.ResponseWriter, r *http.Request) {
		b, _ := fs.ReadFile(a.UI, "ui/offline.html")
		ApplySecurityHeaders(w)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", offlineCSP)
		w.Write(b)
	})
}

// Register installs every historical public UI route and its cache policy.
func (a Assets) Register(mux *http.ServeMux) {
	// Pages publiques : le HTML et le JS ne contiennent aucun secret. Toute la
	// donnée et toutes les actions passent par /api/* qui, lui, exige la clé.
	mux.HandleFunc("/", a.Index)
	mux.HandleFunc("/next/", a.Next)
	mux.HandleFunc("/next", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/next/", http.StatusFound) })
	a.RegisterPWA(mux)
	mux.HandleFunc("/marked.min.js", func(w http.ResponseWriter, r *http.Request) {
		b, _ := fs.ReadFile(a.UI, "ui/marked.min.js")
		ApplySecurityHeaders(w)
		w.Header().Set("Content-Type", "application/javascript")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Write(b)
	})
	// Service worker et manifeste PWA, avec notifications Web Push (push.go / sw.js).
	// PUBLICS (aucun secret) et servis en clair à la RACINE : un service worker doit
	// venir de l'origine même, et son scope est celui de son URL. no-store sur le SW
	// pour qu'une mise à jour du worker soit toujours reprise (pas de cache figé).
	mux.HandleFunc("/sw.js", func(w http.ResponseWriter, r *http.Request) {
		b, _ := fs.ReadFile(a.UI, "ui/sw.js")
		ApplySecurityHeaders(w)
		w.Header().Set("Content-Type", "application/javascript")
		w.Header().Set("Cache-Control", "no-store, max-age=0")
		w.Header().Set("Service-Worker-Allowed", "/")
		w.Write(b)
	})
	mux.HandleFunc("/manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		b, _ := fs.ReadFile(a.UI, "ui/manifest.webmanifest")
		ApplySecurityHeaders(w)
		w.Header().Set("Content-Type", "application/manifest+json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Write(b)
	})
}
