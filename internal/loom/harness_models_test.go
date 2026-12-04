package loom

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testHarnessEnv(t *testing.T, installed map[string]bool, goos string) harnessEnv {
	t.Helper()
	home := t.TempDir()
	return harnessEnv{
		HomeDir:     home,
		KeyFilePath: filepath.Join(t.TempDir(), harnessKeyFilename),
		GOOS:        goos,
		LookBinary: func(name string) string {
			if installed[name] {
				return "/usr/local/bin/" + name
			}
			return ""
		},
	}
}

func TestOpenCodeAdapterMergeIdempotenceAndRemove(t *testing.T) {
	env := testHarnessEnv(t, map[string]bool{"opencode": true}, "linux")
	adapter, ok := findHarnessAdapter("opencode")
	if !ok {
		t.Fatal("opencode adapter missing")
	}

	cfgPath := adapter.ResolvePath(env)
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	initial := "{\n  \"theme\": \"dark\",\n  \"providers\": {\n    \"custom\": {\n      \"name\": \"Custom\",\n      \"settings\": {\n        \"baseURL\": \"http://127.0.0.1:9999/v1\"\n      }\n    }\n  }\n}\n"
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	spec := harnessApplySpec{
		BaseURL:     "http://127.0.0.1:2510/v1",
		Models:      []string{"qwen-coder", "llama-3.gguf"},
		KeyRequired: false,
		GOOS:        "linux",
	}
	if err := applyHarnessConfig(env, adapter, spec); err != nil {
		t.Fatalf("first apply failed: %v", err)
	}

	// Backup created once with original contents.
	backupPath := cfgPath + harnessBackupSuffix
	backupData, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("expected backup file: %v", err)
	}
	if string(backupData) != initial {
		t.Fatalf("backup contents mismatch:\ngot:  %q\nwant: %q", string(backupData), initial)
	}

	// Existing tighter 0600 permissions preserved.
	if runtime.GOOS != "windows" {
		st, err := os.Stat(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 permissions preserved, got %o", st.Mode().Perm())
		}
	}

	firstWritten, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	st, err := adapter.Inspect(firstWritten, cfgPath)
	if err != nil {
		t.Fatalf("inspect after apply: %v", err)
	}
	if !st.Present || st.BaseURL != spec.BaseURL || !sameStringSet(st.Models, spec.Models) || st.KeyStorage != "none" {
		t.Fatalf("unexpected inspect state: %+v", st)
	}
	if !strings.Contains(string(firstWritten), `"theme": "dark"`) || !strings.Contains(string(firstWritten), `"custom"`) {
		t.Fatalf("unrelated fields were lost:\n%s", string(firstWritten))
	}

	// Idempotent second apply must produce identical bytes and preserve original backup.
	if err := applyHarnessConfig(env, adapter, spec); err != nil {
		t.Fatalf("second apply failed: %v", err)
	}
	secondWritten, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(firstWritten, secondWritten) {
		t.Fatalf("apply is not idempotent:\nfirst:\n%s\nsecond:\n%s", string(firstWritten), string(secondWritten))
	}
	backupAfter, _ := os.ReadFile(backupPath)
	if string(backupAfter) != initial {
		t.Fatal("backup was overwritten on second apply")
	}

	// Remove deletes only loom and preserves theme + custom provider.
	changed, err := removeHarnessConfig(env, adapter)
	if err != nil || !changed {
		t.Fatalf("remove failed: changed=%v err=%v", changed, err)
	}
	afterRemove, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	stAfter, err := adapter.Inspect(afterRemove, cfgPath)
	if err != nil {
		t.Fatalf("inspect after remove: %v", err)
	}
	if stAfter.Present {
		t.Fatalf("loom provider still present after remove:\n%s", string(afterRemove))
	}
	if !strings.Contains(string(afterRemove), `"theme": "dark"`) || !strings.Contains(string(afterRemove), `"custom"`) {
		t.Fatalf("sibling config lost after remove:\n%s", string(afterRemove))
	}
}

func TestOpenCodeJSONCCommentsPreservedAndInvalidRefused(t *testing.T) {
	env := testHarnessEnv(t, map[string]bool{"opencode": true}, "linux")
	adapter, _ := findHarnessAdapter("opencode")

	dir := filepath.Join(env.HomeDir, ".config", "opencode")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	jsoncPath := filepath.Join(dir, "opencode.jsonc")
	jsoncInitial := `// Top user comment
{
  /* Keep block comment */
  "theme": "system", // inline theme note
  "providers": {
    // Keep personal provider
    "my-other": {
      "name": "Other",
      "settings": { "baseURL": "http://localhost:8080/v1" },
    },
  },
}
`
	if err := os.WriteFile(jsoncPath, []byte(jsoncInitial), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := adapter.ResolvePath(env); got != jsoncPath {
		t.Fatalf("expected .jsonc to be preferred, got %s", got)
	}

	spec := harnessApplySpec{
		BaseURL:     "http://127.0.0.1:2510/v1",
		Models:      []string{"coder-1"},
		KeyRequired: true,
		APIKey:      "sk-loom-fixture-secret",
		KeyFilePath: env.KeyFilePath,
		GOOS:        "linux",
	}
	if err := applyHarnessConfig(env, adapter, spec); err != nil {
		t.Fatalf("apply on JSONC failed: %v", err)
	}
	raw, err := os.ReadFile(jsoncPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, comment := range []string{"// Top user comment", "/* Keep block comment */", "// inline theme note", "// Keep personal provider"} {
		if !strings.Contains(text, comment) {
			t.Fatalf("JSONC comment %q was lost:\n%s", comment, text)
		}
	}
	// Secret must be referenced via {file:...}, never duplicated in plaintext.
	if strings.Contains(text, "sk-loom-fixture-secret") {
		t.Fatalf("secret leaked into opencode.jsonc:\n%s", text)
	}
	if !strings.Contains(text, "{file:"+env.KeyFilePath+"}") {
		t.Fatalf("expected {file:...} reference in opencode.jsonc:\n%s", text)
	}
	st, err := adapter.Inspect(raw, jsoncPath)
	if err != nil {
		t.Fatalf("inspect JSONC: %v", err)
	}
	if !st.Present || st.KeyStorage != "file_ref" || !sameStringSet(st.Models, []string{"coder-1"}) {
		t.Fatalf("unexpected JSONC inspect: %+v", st)
	}

	// Remove keeps every comment intact.
	if _, err := removeHarnessConfig(env, adapter); err != nil {
		t.Fatalf("remove JSONC: %v", err)
	}
	afterRemove, _ := os.ReadFile(jsoncPath)
	for _, comment := range []string{"// Top user comment", "/* Keep block comment */", "// inline theme note", "// Keep personal provider"} {
		if !strings.Contains(string(afterRemove), comment) {
			t.Fatalf("JSONC comment %q lost after remove:\n%s", comment, string(afterRemove))
		}
	}
	if _, err := parseJSONCObject(afterRemove); err != nil {
		t.Fatalf("invalid JSONC after remove: %v\n%s", err, string(afterRemove))
	}

	// Refuse safely on broken JSONC without modifying file.
	broken := "{ \"providers\": \"not-an-object\" }\n"
	if err := os.WriteFile(jsoncPath, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := applyHarnessConfig(env, adapter, spec); err == nil {
		t.Fatal("expected error when providers is not an object")
	}
	unchanged, _ := os.ReadFile(jsoncPath)
	if string(unchanged) != broken {
		t.Fatalf("broken config file was modified on refused apply")
	}
}

func TestOpenCodeLegacyProviderMigratedAndCleaned(t *testing.T) {
	env := testHarnessEnv(t, map[string]bool{"opencode": true}, "linux")
	adapter, _ := findHarnessAdapter("opencode")
	cfgPath := adapter.ResolvePath(env)
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := `{
  "provider": {
    "loom": {
      "npm": "@ai-sdk/openai-compatible",
      "name": "Loom",
      "options": { "baseURL": "http://127.0.0.1:2510/v1" },
      "models": { "old-model": { "name": "old-model" } }
    }
  }
}
`
	if err := os.WriteFile(cfgPath, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := adapter.Inspect([]byte(legacy), cfgPath)
	if err != nil || !st.Present || !sameStringSet(st.Models, []string{"old-model"}) {
		t.Fatalf("expected legacy v1 loom provider to be detected: st=%+v err=%v", st, err)
	}
	spec := harnessApplySpec{BaseURL: "http://127.0.0.1:2510/v1", Models: []string{"new-model"}, GOOS: "linux"}
	if err := applyHarnessConfig(env, adapter, spec); err != nil {
		t.Fatalf("apply over legacy failed: %v", err)
	}
	raw, _ := os.ReadFile(cfgPath)
	root, err := parseJSONCObject(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := extractSubObject(root, "provider", "loom"); ok {
		t.Fatalf("legacy provider.loom was not cleaned on apply:\n%s", string(raw))
	}
	if _, ok, _ := extractSubObject(root, "providers", "loom"); !ok {
		t.Fatalf("native providers.loom missing after apply:\n%s", string(raw))
	}
}

func TestPiAdapterMergeKeyModesAndPermissions(t *testing.T) {
	adapter, ok := findHarnessAdapter("pi")
	if !ok {
		t.Fatal("pi adapter missing")
	}

	// 1. Unix: uses !cat '<keyfile>' without duplicating plaintext key.
	envUnix := testHarnessEnv(t, map[string]bool{"pi": true}, "linux")
	cfgPath := adapter.ResolvePath(envUnix)
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	existing := "{\n  \"providers\": {\n    \"ollama\": {\n      \"baseUrl\": \"http://localhost:11434/v1\",\n      \"api\": \"openai-completions\",\n      \"apiKey\": \"ollama\",\n      \"models\": [{ \"id\": \"llama3\" }]\n    }\n  }\n}\n"
	if err := os.WriteFile(cfgPath, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}

	specUnix := harnessApplySpec{
		BaseURL:     "http://127.0.0.1:2510/v1",
		Models:      []string{"preset-a", "model-b.gguf"},
		KeyRequired: true,
		APIKey:      "sk-loom-unix-secret",
		KeyFilePath: envUnix.KeyFilePath,
		GOOS:        "linux",
	}
	if err := applyHarnessConfig(envUnix, adapter, specUnix); err != nil {
		t.Fatalf("pi unix apply failed: %v", err)
	}
	rawUnix, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(rawUnix), "sk-loom-unix-secret") {
		t.Fatalf("unix secret leaked into pi models.json:\n%s", string(rawUnix))
	}
	if !strings.Contains(string(rawUnix), `"!cat '`) || !strings.Contains(string(rawUnix), `"ollama"`) {
		t.Fatalf("unexpected pi models.json:\n%s", string(rawUnix))
	}
	stUnix, err := adapter.Inspect(rawUnix, cfgPath)
	if err != nil || !stUnix.Present || stUnix.KeyStorage != "command_ref" || !sameStringSet(stUnix.Models, specUnix.Models) {
		t.Fatalf("unexpected pi unix inspect: st=%+v err=%v", stUnix, err)
	}

	// Idempotence check.
	if err := applyHarnessConfig(envUnix, adapter, specUnix); err != nil {
		t.Fatal(err)
	}
	rawUnix2, _ := os.ReadFile(cfgPath)
	if !bytes.Equal(rawUnix, rawUnix2) {
		t.Fatalf("pi apply is not idempotent")
	}

	// Remove preserves sibling ollama provider.
	changed, err := removeHarnessConfig(envUnix, adapter)
	if err != nil || !changed {
		t.Fatalf("pi remove failed: changed=%v err=%v", changed, err)
	}
	afterRemove, _ := os.ReadFile(cfgPath)
	stRemoved, err := adapter.Inspect(afterRemove, cfgPath)
	if err != nil || stRemoved.Present {
		t.Fatalf("pi loom still present after remove")
	}
	if !strings.Contains(string(afterRemove), `"ollama"`) {
		t.Fatalf("sibling provider ollama lost after remove")
	}

	// 2. Windows fallback: inline secret with escaped $ / leading ! and 0600 permissions.
	envWin := testHarnessEnv(t, map[string]bool{"pi": true}, "windows")
	winPath := adapter.ResolvePath(envWin)
	specWin := harnessApplySpec{
		BaseURL:     "http://127.0.0.1:2510/v1",
		Models:      []string{"preset-a"},
		KeyRequired: true,
		APIKey:      "!sec$ret",
		KeyFilePath: envWin.KeyFilePath,
		GOOS:        "windows",
	}
	if err := applyHarnessConfig(envWin, adapter, specWin); err != nil {
		t.Fatalf("pi windows apply failed: %v", err)
	}
	rawWin, _ := os.ReadFile(winPath)
	if !strings.Contains(string(rawWin), `"$!sec$$ret"`) {
		t.Fatalf("expected escaped literal key in windows pi config:\n%s", string(rawWin))
	}
	stWin, err := adapter.Inspect(rawWin, winPath)
	if err != nil || stWin.KeyStorage != "inline" {
		t.Fatalf("expected inline key storage on windows fallback, got %+v err=%v", stWin, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(winPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 permissions for inline secret file, got %o", info.Mode().Perm())
		}
	}
}

func TestHarnessModelsHTTPEndpointsAndSync(t *testing.T) {
	loomHome := t.TempDir()
	t.Setenv("LOOM_HOME", loomHome)
	if err := setEngineNode(nil); err != nil {
		t.Fatal(err)
	}

	// Populate two fake GGUF files in LOOM_HOME/models so oaiCatalog() returns them.
	modelsDirPath := filepath.Join(loomHome, "models")
	if err := os.MkdirAll(modelsDirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modelsDirPath, "alpha-q4.gguf"), []byte("gguf"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modelsDirPath, "beta-q8.gguf"), []byte("gguf"), 0o644); err != nil {
		t.Fatal(err)
	}

	env := testHarnessEnv(t, map[string]bool{"opencode": true, "pi": false}, "linux")
	env.KeyFilePath = filepath.Join(loomHome, harnessKeyFilename)
	oldEnvFunc := harnessEnvFunc
	harnessEnvFunc = func() harnessEnv { return env }
	t.Cleanup(func() { harnessEnvFunc = oldEnvFunc })

	// Require an API key to verify secret handling & non-leakage over HTTP.
	if err := setAPIKeyRequired(true); err != nil {
		t.Fatal(err)
	}
	secretKey := readAPIKey()
	if secretKey == "" {
		t.Fatal("expected generated API key")
	}

	// 1. GET /api/models/harnesses
	rec := httptest.NewRecorder()
	handleHarnessModels(rec, httptest.NewRequest(http.MethodGet, "/api/models/harnesses", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secretKey) {
		t.Fatal("GET leaked API key")
	}
	var snap harnessModelsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if !snap.KeyRequired || len(snap.Models) != 2 || len(snap.Harnesses) < 2 {
		t.Fatalf("unexpected initial snapshot: %+v", snap)
	}
	var oc, pi harnessStatusItem
	for _, h := range snap.Harnesses {
		if h.ID == "opencode" {
			oc = h
		} else if h.ID == "pi" {
			pi = h
		}
	}
	if !oc.Installed || oc.Enabled {
		t.Fatalf("unexpected opencode state: %+v", oc)
	}
	if pi.Installed || pi.Enabled {
		t.Fatalf("unexpected pi state: %+v", pi)
	}

	// 2. POST /api/models/harnesses/apply (all models + auto_sync on)
	body := `{"id":"opencode","all":true,"auto_sync":true}`
	rec = httptest.NewRecorder()
	handleHarnessModelsApply(rec, httptest.NewRequest(http.MethodPost, "/api/models/harnesses/apply", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST apply status %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secretKey) {
		t.Fatal("POST apply leaked API key")
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	for _, h := range snap.Harnesses {
		if h.ID == "opencode" {
			oc = h
		}
	}
	if !oc.Enabled || !oc.AllModels || !oc.AutoSync || !oc.InSync || oc.KeyStorage != "file_ref" || len(oc.Models) != 2 {
		t.Fatalf("unexpected opencode after apply: %+v", oc)
	}
	if runtime.GOOS != "windows" {
		kf, err := os.Stat(env.KeyFilePath)
		if err != nil || kf.Mode().Perm() != 0o600 {
			t.Fatalf("expected key file with 0600 perms, got err=%v mode=%v", err, kf)
		}
	}

	// 3. Add a third model -> out of sync, then auto-sync brings it back in sync.
	if err := os.WriteFile(filepath.Join(modelsDirPath, "gamma-q4.gguf"), []byte("gguf"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	handleHarnessModels(rec, httptest.NewRequest(http.MethodGet, "/api/models/harnesses", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	for _, h := range snap.Harnesses {
		if h.ID == "opencode" {
			oc = h
		}
	}
	if oc.InSync {
		t.Fatalf("expected opencode to be out of sync after adding gamma model")
	}

	// Auto-sync pass updates opencode automatically.
	harnessModelsMu.Lock()
	err := syncHarnessesLocked(context.Background(), env, snap.BaseURL, snap.Models, snap.KeyRequired, "", true)
	harnessModelsMu.Unlock()
	if err != nil {
		t.Fatalf("auto sync failed: %v", err)
	}

	rec = httptest.NewRecorder()
	handleHarnessModels(rec, httptest.NewRequest(http.MethodGet, "/api/models/harnesses", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	for _, h := range snap.Harnesses {
		if h.ID == "opencode" {
			oc = h
		}
	}
	if !oc.InSync || len(oc.Models) != 3 {
		t.Fatalf("expected opencode in sync with 3 models after auto sync, got %+v", oc)
	}

	// 4. POST /api/models/harnesses/apply with a subset, then POST /api/models/harnesses/sync keeps subset.
	rec = httptest.NewRecorder()
	handleHarnessModelsApply(rec, httptest.NewRequest(http.MethodPost, "/api/models/harnesses/apply", strings.NewReader(`{"id":"opencode","all":false,"models":["alpha-q4.gguf"]}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("subset apply failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handleHarnessModelsSync(rec, httptest.NewRequest(http.MethodPost, "/api/models/harnesses/sync", strings.NewReader(`{"id":"opencode"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync failed: %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	for _, h := range snap.Harnesses {
		if h.ID == "opencode" {
			oc = h
		}
	}
	if oc.AllModels || !sameStringSet(oc.Models, []string{"alpha-q4.gguf"}) {
		t.Fatalf("expected subset preserved on sync, got %+v", oc)
	}

	// 5. POST /api/models/harnesses/remove disables and cleans config.
	rec = httptest.NewRecorder()
	handleHarnessModelsRemove(rec, httptest.NewRequest(http.MethodPost, "/api/models/harnesses/remove", strings.NewReader(`{"id":"opencode"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("remove failed: %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	for _, h := range snap.Harnesses {
		if h.ID == "opencode" {
			oc = h
		}
	}
	if oc.Enabled || oc.AutoSync || len(oc.Models) != 0 {
		t.Fatalf("expected opencode disabled after remove, got %+v", oc)
	}
}

func TestHarnessModelsRealCLIEndToEnd(t *testing.T) {
	if os.Getenv("LOOM_E2E_HARNESS_CLIS") != "1" {
		t.Skip("set LOOM_E2E_HARNESS_CLIS=1 to verify against locally installed opencode and pi CLIs")
	}
	opencodeBin := lookHarnessCLI("opencode")
	piBin := lookHarnessCLI("pi")
	if opencodeBin == "" {
		t.Fatal("opencode binary not found")
	}
	if piBin == "" {
		t.Fatal("pi binary not found")
	}

	loomHome := t.TempDir()
	tmpHome := t.TempDir()
	t.Setenv("LOOM_HOME", loomHome)
	if err := setEngineNode(nil); err != nil {
		t.Fatal(err)
	}

	modelsDirPath := filepath.Join(loomHome, "models")
	if err := os.MkdirAll(modelsDirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"e2e-alpha.gguf", "e2e-beta.gguf"} {
		if err := os.WriteFile(filepath.Join(modelsDirPath, name), []byte("gguf"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := setAPIKeyRequired(true); err != nil {
		t.Fatal(err)
	}

	env := harnessEnv{
		HomeDir:       tmpHome,
		XDGConfigHome: filepath.Join(tmpHome, ".config"),
		PiAgentDir:    filepath.Join(tmpHome, ".pi", "agent"),
		KeyFilePath:   filepath.Join(loomHome, harnessKeyFilename),
		GOOS:          runtime.GOOS,
		LookBinary:    lookHarnessCLI,
	}
	oldEnvFunc := harnessEnvFunc
	harnessEnvFunc = func() harnessEnv { return env }
	t.Cleanup(func() { harnessEnvFunc = oldEnvFunc })

	runOpenCodeModels := func() string {
		t.Helper()
		cmd := exec.Command(opencodeBin, "--standalone", "models")
		cmd.Env = append(os.Environ(),
			"HOME="+tmpHome,
			"XDG_CONFIG_HOME="+env.XDGConfigHome,
			"XDG_DATA_HOME="+filepath.Join(tmpHome, ".local", "share"),
			"XDG_CACHE_HOME="+filepath.Join(tmpHome, ".cache"),
			"XDG_STATE_HOME="+filepath.Join(tmpHome, ".local", "state"),
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("opencode models failed: %v\n%s", err, string(out))
		}
		return string(out)
	}

	runPiModels := func() string {
		t.Helper()
		cmd := exec.Command(piBin, "--agent-dir", env.PiAgentDir, "--offline", "--list-models", "loom")
		cmd.Env = append(os.Environ(), "HOME="+tmpHome, "PI_CODING_AGENT_DIR="+env.PiAgentDir)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("pi --list-models failed: %v\n%s", err, string(out))
		}
		return string(out)
	}

	// Enable both OpenCode and Pi via the HTTP apply handler.
	for _, id := range []string{"opencode", "pi"} {
		rec := httptest.NewRecorder()
		handleHarnessModelsApply(rec, httptest.NewRequest(http.MethodPost, "/api/models/harnesses/apply", strings.NewReader(`{"id":"`+id+`","all":true}`)))
		if rec.Code != http.StatusOK {
			t.Fatalf("apply %s failed (%d): %s", id, rec.Code, rec.Body.String())
		}
	}

	// Verify Loom models appear in real OpenCode and Pi model listings.
	ocOut := runOpenCodeModels()
	for _, want := range []string{"loom/e2e-alpha.gguf", "loom/e2e-beta.gguf"} {
		if !strings.Contains(ocOut, want) {
			t.Fatalf("opencode models missing %q:\n%s", want, ocOut)
		}
	}
	piOut := runPiModels()
	for _, want := range []string{"e2e-alpha.gguf", "e2e-beta.gguf"} {
		if !strings.Contains(piOut, want) {
			t.Fatalf("pi --list-models missing %q:\n%s", want, piOut)
		}
	}

	// Remove both via the HTTP remove handler and confirm models disappear.
	for _, id := range []string{"opencode", "pi"} {
		rec := httptest.NewRecorder()
		handleHarnessModelsRemove(rec, httptest.NewRequest(http.MethodPost, "/api/models/harnesses/remove", strings.NewReader(`{"id":"`+id+`"}`)))
		if rec.Code != http.StatusOK {
			t.Fatalf("remove %s failed (%d): %s", id, rec.Code, rec.Body.String())
		}
	}

	ocAfter := runOpenCodeModels()
	if strings.Contains(ocAfter, "loom/e2e-alpha.gguf") || strings.Contains(ocAfter, "loom/e2e-beta.gguf") {
		t.Fatalf("opencode still lists loom models after remove:\n%s", ocAfter)
	}
	piAfter := runPiModels()
	if strings.Contains(piAfter, "e2e-alpha.gguf") || strings.Contains(piAfter, "e2e-beta.gguf") {
		t.Fatalf("pi still lists loom models after remove:\n%s", piAfter)
	}
}
