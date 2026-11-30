package loom

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillEditsAreRestorable(t *testing.T) {
	folder, _ := capabilitiesFixture(t)
	if err := SetConfigKey(capabilitiesDirKey, folder); err != nil {
		t.Fatal(err)
	}
	connHistory.Lock()
	connHistory.loaded, connHistory.list = false, nil
	connHistory.Unlock()

	if _, err := applySkillEdit(skillEdit{Action: "create", Name: "Bad Name", Description: "x", Body: "y"}, ""); err == nil {
		t.Fatal("invalid name accepted")
	}
	if _, err := applySkillEdit(skillEdit{Action: "create", Name: "deploy", Description: "Use when deploying.", Body: "# Deploy\nRun it."}, ""); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(folder, "skills/deploy/SKILL.md"))
	if !strings.Contains(string(raw), "name: deploy") || !strings.Contains(string(raw), "# Deploy") {
		t.Fatalf("created: %s", raw)
	}
	path := filepath.Join(folder, "skills/network-map/SKILL.md")
	old, _ := os.ReadFile(path)
	if _, err := applySkillEdit(skillEdit{Action: "save", Name: "network-map", Raw: "no front matter"}, ""); err == nil {
		t.Fatal("invalid SKILL.md accepted")
	}
	if _, err := applySkillEdit(skillEdit{Action: "save", Name: "network-map", Raw: string(old), Expect: "stale"}, ""); err == nil {
		t.Fatal("stale edit accepted")
	}
	edited := strings.Replace(string(old), "# Map", "# Map v2", 1)
	if _, err := applySkillEdit(skillEdit{Action: "save", Name: "network-map", Raw: edited, Expect: string(old)}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := applySkillEdit(skillEdit{Action: "delete", Name: "network-map"}, "agent"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(folder, "skills/network-map")); !os.IsNotExist(err) {
		t.Fatal("skill not deleted")
	}
	hist := listConnRevisions()
	if len(hist) != 2 || hist[0].Action != "deleted" || hist[0].By != "agent" || hist[1].Action != "changed" {
		t.Fatalf("history: %+v", hist)
	}
	if _, err := restoreConnRevision(hist[0].ID, ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != edited {
		t.Fatalf("restored delete: %s", b)
	}
	if info, err := os.Stat(filepath.Join(folder, "skills/network-map/scripts/collect.sh")); err != nil || info.Mode().Perm()&0100 == 0 {
		t.Fatalf("script not restored executable: %v", err)
	}
	// Revenir à la version d'avant la modification ; l'actuelle reste restaurable.
	if _, err := restoreConnRevision(hist[1].ID, ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != string(old) {
		t.Fatalf("restored edit: %s", b)
	}
	if got := listConnRevisions(); len(got) != 1 || got[0].Action != "changed" {
		t.Fatalf("history after restores: %+v", got)
	}
}

func TestMCPChangesAreRestorable(t *testing.T) {
	testHome(t)
	connHistory.Lock()
	connHistory.loaded, connHistory.list = false, nil
	connHistory.Unlock()
	mcpConfigMu.Lock()
	err := saveMCPConfigLocked(map[string]MCPServerConfig{"tools": {Type: "stdio", Command: "tools-mcp", Enabled: true}})
	if err == nil {
		err = saveMCPConfigLocked(map[string]MCPServerConfig{})
	}
	mcpConfigMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	hist := listConnRevisions()
	if len(hist) != 1 || hist[0].Kind != "mcp" || hist[0].Name != "tools" || hist[0].Action != "deleted" {
		t.Fatalf("history: %+v", hist)
	}
	if _, err := restoreConnRevision(hist[0].ID, ""); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadMCPConfig()
	if err != nil || cfg["tools"].Command != "tools-mcp" {
		t.Fatalf("restored: %+v %v", cfg, err)
	}
}

func TestConnectionLogosAcceptOnlyImages(t *testing.T) {
	testHome(t)
	png := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 32))
	if err := setConnLogo("mcp:tools", png); err != nil {
		t.Fatal(err)
	}
	if err := setConnLogo("mcp:tools", []byte("<script>alert(1)</script>")); err == nil {
		t.Fatal("non-image accepted")
	}
	if err := setConnLogo("../x", png); err == nil {
		t.Fatal("bad key accepted")
	}
	svg := "<svg xmlns='http://www.w3.org/2000/svg'/>"
	data, err := decodeLogoData("data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg)))
	if err != nil || setConnLogo("skill:deploy", data) != nil {
		t.Fatalf("svg: %v", err)
	}
	if logos := listConnLogos(); len(logos) != 2 || logos["skill:deploy"] == 0 || logos["mcp:tools"] == 0 {
		t.Fatalf("logos: %v", logos)
	}
}

func TestSkillLogoHTTPAcceptsAdvertisedSizeAndQualifiedName(t *testing.T) {
	testHome(t)
	key := "skill:outils-équipe-Revue doc"
	png := "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", connLogoMax-8)
	upload := func(data string) *httptest.ResponseRecorder {
		body, err := json.Marshal(map[string]string{
			"key": key, "data": "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(data)),
		})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/connections/logo", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		r := httptest.NewRecorder()
		handleConnLogo(r, req)
		return r
	}
	if w := upload(png); w.Code != http.StatusOK {
		t.Fatalf("valid logo failed: %d %s", w.Code, w.Body)
	}
	if w := upload(png + "x"); w.Code != http.StatusBadRequest {
		t.Fatalf("oversized logo accepted: %d", w.Code)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/connections/logo", nil)
	q := req.URL.Query()
	q.Set("key", key)
	req.URL.RawQuery = q.Encode()
	handleConnLogo(w, req)
	if w.Code != http.StatusOK || w.Body.String() != png || w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("stored logo failed: status %d, bytes %d", w.Code, w.Body.Len())
	}
}
