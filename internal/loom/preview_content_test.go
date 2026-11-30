package loom

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPreviewDocumentOnlyServesSandboxedIframes(t *testing.T) {
	testHome(t)
	const body = "<title>Fixture</title><script>document.body.dataset.ready = '1'</script>"
	payload, err := json.Marshal(map[string]string{"html": body})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/previews/document", strings.NewReader(string(payload)))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handlePreviewDocument(w, r)
	var ticket struct{ URL string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &ticket) != nil || ticket.URL == "" {
		t.Fatalf("preview ticket failed: %d %s", w.Code, w.Body.String())
	}
	for _, dest := range []string{"document", "iframe"} {
		r = httptest.NewRequest(http.MethodGet, ticket.URL, nil)
		r.Header.Set("Sec-Fetch-Dest", dest)
		w = httptest.NewRecorder()
		handlePreviewDocument(w, r)
		if dest == "document" {
			if w.Code != http.StatusNotFound {
				t.Fatal("preview became a standalone document")
			}
			continue
		}
		policy := w.Header().Get("Content-Security-Policy")
		if w.Code != http.StatusOK || w.Body.String() != body ||
			!strings.Contains(policy, "sandbox allow-scripts") || strings.Contains(policy, "allow-same-origin") ||
			!strings.Contains(policy, "default-src 'none'") || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("unexpected preview response: %d, cache %q, body %q, policy %q", w.Code, w.Header().Get("Cache-Control"), w.Body.String(), policy)
		}
	}
}

func TestPreviewPublicURLLimits(t *testing.T) {
	for _, addr := range []string{"http://localhost/page", "http://127.0.0.1/page", "http://169.254.169.254/", "http://intranet.local/", "file:///tmp/file", "https://user:password@example.org/", "https://example.org:8443/"} {
		if _, err := previewPublicURL(addr); err == nil {
			t.Errorf("accepted ineligible reader URL %q", addr)
		}
	}
	u, err := previewPublicURL("https://example.org/doc?q=1#heading")
	if err != nil || u.String() != "https://example.org/doc?q=1" {
		t.Fatalf("invalid public URL resolution: %v, %v", u, err)
	}
}
