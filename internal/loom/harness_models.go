package loom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	harnessModelsPrefsKey = "harness_models_prefs"
	harnessModelsKeyID    = "loom-harnesses"
	harnessModelsKeyName  = "Agent harnesses"
	harnessBackupSuffix   = ".loom-backup"
	harnessKeyFilename    = "harness-api-key"
)

// harnessEnv parameterizes host paths and binary lookup so tests run against
// isolated temporary HOME directories without touching real user configs.
type harnessEnv struct {
	HomeDir       string
	XDGConfigHome string
	PiAgentDir    string
	KeyFilePath   string
	GOOS          string
	LookBinary    func(name string) string
}

var harnessEnvFunc = defaultHarnessEnv

func defaultHarnessEnv() harnessEnv {
	home, _ := os.UserHomeDir()
	return harnessEnv{
		HomeDir:       home,
		XDGConfigHome: os.Getenv("XDG_CONFIG_HOME"),
		PiAgentDir:    os.Getenv("PI_CODING_AGENT_DIR"),
		KeyFilePath:   filepath.Join(LoomHome(), harnessKeyFilename),
		GOOS:          runtime.GOOS,
		LookBinary:    lookHarnessCLI,
	}
}

func (e harnessEnv) goos() string {
	if e.GOOS != "" {
		return e.GOOS
	}
	return runtime.GOOS
}

func (e harnessEnv) lookBinary(name string) string {
	if e.LookBinary != nil {
		return e.LookBinary(name)
	}
	return lookHarnessCLI(name)
}

func lookHarnessCLI(name string) string {
	if name == "" {
		return ""
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	dirs := []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, ".bun", "bin"),
		filepath.Join(home, "bin"),
		filepath.Join(home, ".cargo", "bin"),
		filepath.Join(home, "go", "bin"),
		filepath.Join(home, ".opencode", "bin"),
		filepath.Join(home, ".pi", "agent", "bin"),
		"/usr/local/bin", "/opt/homebrew/bin", "/usr/bin",
	}
	candidates := []string{name}
	if runtime.GOOS == "windows" {
		candidates = append(candidates, name+".exe", name+".cmd", name+".bat")
	}
	for _, dir := range dirs {
		for _, cand := range candidates {
			p := filepath.Join(dir, cand)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				if runtime.GOOS == "windows" || st.Mode()&0o111 != 0 {
					return p
				}
			}
		}
	}
	return ""
}

type harnessAvailableModel struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

type harnessConfigState struct {
	Present    bool
	Models     []string
	BaseURL    string
	KeyStorage string // "none" | "file_ref" | "command_ref" | "env_ref" | "inline"
}

type harnessApplySpec struct {
	BaseURL     string
	Models      []string
	KeyRequired bool
	APIKey      string
	KeyFilePath string
	GOOS        string
}

// harnessAdapter describes one CLI whose user configuration can register Loom's
// OpenAI-compatible API as a custom provider. Adding another harness (e.g.
// Codex) only requires appending one entry to harnessAdapters.
type harnessAdapter struct {
	ID          string
	Label       string
	Binary      string
	ResolvePath func(env harnessEnv) string
	Inspect     func(raw []byte, path string) (harnessConfigState, error)
	Apply       func(raw []byte, path string, spec harnessApplySpec) (out []byte, inlineSecret bool, err error)
	Remove      func(raw []byte, path string) (out []byte, changed bool, err error)
}

var harnessAdapters = []harnessAdapter{
	{
		ID:          "opencode",
		Label:       "OpenCode",
		Binary:      "opencode",
		ResolvePath: resolveOpenCodeConfigPath,
		Inspect:     inspectOpenCodeConfig,
		Apply:       applyOpenCodeConfig,
		Remove:      removeOpenCodeConfig,
	},
	{
		ID:          "pi",
		Label:       "Pi",
		Binary:      "pi",
		ResolvePath: resolvePiConfigPath,
		Inspect:     inspectPiConfig,
		Apply:       applyPiConfig,
		Remove:      removePiConfig,
	},
}

func findHarnessAdapter(id string) (harnessAdapter, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, a := range harnessAdapters {
		if a.ID == id {
			return a, true
		}
	}
	return harnessAdapter{}, false
}

// --- OpenCode adapter (verified against OpenCode 2.4.2) ---
// OpenCode reads $XDG_CONFIG_HOME/opencode/{config.json,opencode.json,opencode.jsonc}
// (later overrides earlier). Native v2 uses "providers" with package
// "@opencode/ai/providers/openai-compatible", "settings.baseURL", "settings.apiKey"
// (which supports "{file:<path>}" and "{env:<NAME>}"), and "models".
// Legacy v1 "provider" entries are also detected and cleaned on apply/remove so
// OpenCode never reports a legacy/native conflict.

func resolveOpenCodeConfigPath(env harnessEnv) string {
	base := strings.TrimSpace(env.XDGConfigHome)
	if base == "" {
		base = filepath.Join(env.HomeDir, ".config")
	}
	dir := filepath.Join(base, "opencode")
	jsoncPath := filepath.Join(dir, "opencode.jsonc")
	if st, err := os.Stat(jsoncPath); err == nil && !st.IsDir() {
		return jsoncPath
	}
	return filepath.Join(dir, "opencode.json")
}

func inspectOpenCodeConfig(raw []byte, _ string) (harnessConfigState, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return harnessConfigState{KeyStorage: "none"}, nil
	}
	root, err := parseJSONCObject(raw)
	if err != nil {
		return harnessConfigState{}, err
	}
	// Check native v2 "providers.loom" first, then legacy v1 "provider.loom".
	if prov, ok, err := extractSubObject(root, "providers", "loom"); err != nil {
		return harnessConfigState{}, err
	} else if ok {
		return parseOpenCodeProvider(prov, true), nil
	}
	if prov, ok, err := extractSubObject(root, "provider", "loom"); err != nil {
		return harnessConfigState{}, err
	} else if ok {
		return parseOpenCodeProvider(prov, false), nil
	}
	return harnessConfigState{KeyStorage: "none"}, nil
}

func parseOpenCodeProvider(raw json.RawMessage, v2 bool) harnessConfigState {
	var p struct {
		Env      []string                   `json:"env"`
		Settings map[string]json.RawMessage `json:"settings"`
		Options  map[string]json.RawMessage `json:"options"`
		Models   map[string]json.RawMessage `json:"models"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return harnessConfigState{Present: true, KeyStorage: "none"}
	}
	opts := p.Settings
	if !v2 || len(opts) == 0 {
		if len(p.Options) > 0 {
			opts = p.Options
		}
	}
	var baseURL, apiKey string
	if rawURL, ok := opts["baseURL"]; ok {
		_ = json.Unmarshal(rawURL, &baseURL)
	}
	if rawKey, ok := opts["apiKey"]; ok {
		_ = json.Unmarshal(rawKey, &apiKey)
	}
	models := make([]string, 0, len(p.Models))
	for id := range p.Models {
		if strings.TrimSpace(id) != "" {
			models = append(models, id)
		}
	}
	sort.Strings(models)
	storage := "none"
	switch {
	case strings.HasPrefix(apiKey, "{file:") && strings.HasSuffix(apiKey, "}"):
		storage = "file_ref"
	case strings.HasPrefix(apiKey, "{env:") && strings.HasSuffix(apiKey, "}"):
		storage = "env_ref"
	case apiKey != "":
		storage = "inline"
	case len(p.Env) > 0:
		storage = "env_ref"
	}
	return harnessConfigState{
		Present:    true,
		Models:     models,
		BaseURL:    baseURL,
		KeyStorage: storage,
	}
}

func applyOpenCodeConfig(raw []byte, _ string, spec harnessApplySpec) ([]byte, bool, error) {
	settings := map[string]any{"baseURL": spec.BaseURL}
	inlineSecret := false
	if spec.KeyRequired {
		if spec.KeyFilePath != "" && !strings.Contains(spec.KeyFilePath, "}") {
			settings["apiKey"] = "{file:" + spec.KeyFilePath + "}"
		} else {
			settings["apiKey"] = spec.APIKey
			inlineSecret = true
		}
	}
	modelsMap := make(map[string]any, len(spec.Models))
	for _, id := range spec.Models {
		modelsMap[id] = map[string]any{"name": id}
	}
	provider := map[string]any{
		"name":     "Loom",
		"package":  "@opencode/ai/providers/openai-compatible",
		"settings": settings,
		"models":   modelsMap,
	}

	if len(bytes.TrimSpace(raw)) == 0 {
		doc := map[string]any{
			"$schema":   "https://opencode.ai/config.json",
			"providers": map[string]any{"loom": provider},
		}
		out, err := formatJSONIndented(doc, "", "  ")
		if err != nil {
			return nil, false, err
		}
		return append(out, '\n'), inlineSecret, nil
	}

	out, err := jsoncSetNestedObjectKey(raw, "providers", "loom", provider)
	if err != nil {
		return nil, false, err
	}
	// Remove any legacy v1 "provider.loom" entry so OpenCode does not warn on conflict.
	if cleaned, _, err := jsoncDeleteNestedObjectKey(out, "provider", "loom"); err == nil {
		out = cleaned
	}
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	return out, inlineSecret, nil
}

func removeOpenCodeConfig(raw []byte, _ string) ([]byte, bool, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return raw, false, nil
	}
	out, changedV2, err := jsoncDeleteNestedObjectKey(raw, "providers", "loom")
	if err != nil {
		return nil, false, err
	}
	out2, changedV1, err := jsoncDeleteNestedObjectKey(out, "provider", "loom")
	if err != nil {
		return nil, false, err
	}
	return out2, changedV2 || changedV1, nil
}

// --- Pi adapter (verified against Pi 1.8.0) ---
// Pi reads $PI_CODING_AGENT_DIR/models.json (default ~/.pi/agent/models.json).
// Schema: { "$schema": "https://pi.dev/schemas/models.schema.json", "providers": {
//   "loom": { "name": "Loom", "baseUrl": "...", "api": "openai-completions",
//             "apiKey": "...", "models": [{ "id": "...", "name": "..." }] } } }
// Pi requires a non-empty apiKey (dummy "loom" when unauthenticated) so the
// provider appears in /model and --list-models. On Unix, "!cat '<keyfile>'"
// resolves the secret at request time without duplicating it into models.json.

func resolvePiConfigPath(env harnessEnv) string {
	dir := strings.TrimSpace(env.PiAgentDir)
	if dir == "" {
		dir = filepath.Join(env.HomeDir, ".pi", "agent")
	}
	return filepath.Join(dir, "models.json")
}

func inspectPiConfig(raw []byte, _ string) (harnessConfigState, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return harnessConfigState{KeyStorage: "none"}, nil
	}
	root, err := parseJSONCObject(raw)
	if err != nil {
		return harnessConfigState{}, err
	}
	prov, ok, err := extractSubObject(root, "providers", "loom")
	if err != nil {
		return harnessConfigState{}, err
	}
	if !ok {
		return harnessConfigState{KeyStorage: "none"}, nil
	}
	var p struct {
		BaseURL string `json:"baseUrl"`
		APIKey  string `json:"apiKey"`
		Models  []struct {
			ID string `json:"id"`
		} `json:"models"`
	}
	if err := json.Unmarshal(prov, &p); err != nil {
		return harnessConfigState{Present: true, KeyStorage: "none"}, nil
	}
	seen := map[string]bool{}
	models := make([]string, 0, len(p.Models))
	for _, m := range p.Models {
		id := strings.TrimSpace(m.ID)
		if id != "" && !seen[id] {
			seen[id] = true
			models = append(models, id)
		}
	}
	storage := "none"
	switch {
	case p.APIKey == "" || p.APIKey == "loom":
		storage = "none"
	case strings.HasPrefix(p.APIKey, "!"):
		storage = "command_ref"
	case isPiEnvRef(p.APIKey):
		storage = "env_ref"
	default:
		storage = "inline"
	}
	return harnessConfigState{
		Present:    true,
		Models:     models,
		BaseURL:    p.BaseURL,
		KeyStorage: storage,
	}, nil
}

func isPiEnvRef(s string) bool {
	if !strings.HasPrefix(s, "$") {
		return false
	}
	rest := s[1:]
	if strings.HasPrefix(rest, "{") && strings.HasSuffix(rest, "}") {
		rest = rest[1 : len(rest)-1]
	}
	if len(rest) == 0 {
		return false
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		isLetter := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if i > 0 && !isLetter && !isDigit {
			return false
		}
	}
	return true
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// escapePiLiteralKey escapes $ and a leading ! so Pi's template resolver
// treats the API key as a literal string rather than a variable or command.
func escapePiLiteralKey(key string) string {
	escaped := strings.ReplaceAll(key, "$", "$$")
	if strings.HasPrefix(escaped, "!") {
		escaped = "$!" + escaped[1:]
	}
	return escaped
}

func applyPiConfig(raw []byte, _ string, spec harnessApplySpec) ([]byte, bool, error) {
	apiKey := "loom"
	inlineSecret := false
	if spec.KeyRequired {
		if spec.GOOS != "windows" && spec.KeyFilePath != "" {
			apiKey = "!cat " + shellSingleQuote(spec.KeyFilePath)
		} else {
			apiKey = escapePiLiteralKey(spec.APIKey)
			inlineSecret = true
		}
	}
	models := make([]map[string]any, 0, len(spec.Models))
	for _, id := range spec.Models {
		models = append(models, map[string]any{"id": id, "name": id})
	}
	provider := map[string]any{
		"name":    "Loom",
		"baseUrl": spec.BaseURL,
		"api":     "openai-completions",
		"apiKey":  apiKey,
		"models":  models,
	}

	if len(bytes.TrimSpace(raw)) == 0 {
		doc := map[string]any{
			"$schema":   "https://pi.dev/schemas/models.schema.json",
			"providers": map[string]any{"loom": provider},
		}
		out, err := formatJSONIndented(doc, "", "  ")
		if err != nil {
			return nil, false, err
		}
		return append(out, '\n'), inlineSecret, nil
	}

	out, err := jsoncSetNestedObjectKey(raw, "providers", "loom", provider)
	if err != nil {
		return nil, false, err
	}
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	return out, inlineSecret, nil
}

func removePiConfig(raw []byte, _ string) ([]byte, bool, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return raw, false, nil
	}
	return jsoncDeleteNestedObjectKey(raw, "providers", "loom")
}

func extractSubObject(root map[string]json.RawMessage, sectionKey, entryKey string) (json.RawMessage, bool, error) {
	rawSec, ok := root[sectionKey]
	if !ok {
		return nil, false, nil
	}
	trimmed := bytes.TrimSpace(rawSec)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, false, nil
	}
	var sec map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &sec); err != nil {
		return nil, false, fmt.Errorf("config key %q is not a JSON object", sectionKey)
	}
	entry, exists := sec[entryKey]
	if !exists {
		return nil, false, nil
	}
	return entry, true, nil
}

// --- Persistence, atomic write, one-time backup, key management ---

type harnessModelPref struct {
	AllModels bool     `json:"all_models"`
	Models    []string `json:"models,omitempty"`
	AutoSync  bool     `json:"auto_sync"`
}

func loadHarnessModelPrefs() map[string]harnessModelPref {
	out := map[string]harnessModelPref{}
	b, err := getBytesErr(bkState, harnessModelsPrefsKey)
	if err != nil || len(b) == 0 {
		return out
	}
	_ = json.Unmarshal(b, &out)
	if out == nil {
		return map[string]harnessModelPref{}
	}
	return out
}

func saveHarnessModelPrefs(prefs map[string]harnessModelPref) error {
	return putJSON(bkState, harnessModelsPrefsKey, prefs)
}

func ensureHarnessBackup(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	backupPath := path + harnessBackupSuffix
	if _, err := os.Stat(backupPath); err == nil {
		return nil // One-time backup already exists; never overwrite it.
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	mode := st.Mode().Perm()
	if mode == 0 {
		mode = 0o600
	}
	f, err := os.OpenFile(backupPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		if os.IsExist(err) {
			return nil
		}
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(backupPath)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(backupPath)
		return err
	}
	return f.Close()
}

func writeFileAtomicPerm(path string, data []byte, targetMode os.FileMode, forceTight bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	mode := targetMode
	if st, err := os.Stat(path); err == nil {
		existing := st.Mode().Perm()
		if forceTight {
			mode = existing & targetMode
			if mode == 0 {
				mode = targetMode
			}
		} else if existing != 0 {
			mode = existing
		}
	}
	tmp, err := os.CreateTemp(dir, ".loom-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// --- Loom API resolution (base URL, models, key requirement) ---

func harnessLoomBaseURL(r *http.Request) string {
	n := currentEngineNode()
	if n == nil && !isEngineWorker() {
		return fmt.Sprintf("http://127.0.0.1:%d/v1", LLMPort())
	}
	port := webBound.port
	if port == 0 {
		port = 2510
		if r != nil {
			if _, p, err := net.SplitHostPort(r.Host); err == nil {
				if parsed, err := strconv.Atoi(p); err == nil && parsed > 0 {
					port = parsed
				}
			}
		}
	}
	return fmt.Sprintf("http://127.0.0.1:%d/v1", port)
}

func harnessKeyRequired() bool {
	if legacyEngineKey() != "" || apiKeyRequired() || getBool(bkState, "engine_named_keys_required") || lanExposed() || isEngineWorker() {
		return true
	}
	engineKeysMu.Lock()
	keys, err := loadEngineKeysLocked()
	engineKeysMu.Unlock()
	if err != nil {
		return true
	}
	return slices.ContainsFunc(keys, func(k engineKeyRecord) bool { return k.ID != "default" })
}

// ensureHarnessAPIKey returns an active Loom API key for local agent harnesses
// and writes it to keyFilePath with 0600 permissions so adapters can reference
// the file instead of duplicating the secret inside each CLI config.
func ensureHarnessAPIKey(keyFilePath string) (string, error) {
	if legacy := strings.TrimSpace(legacyEngineKey()); legacy != "" {
		if keyFilePath != "" {
			if err := writeFileAtomicPerm(keyFilePath, []byte(legacy+"\n"), 0o600, true); err != nil {
				return "", err
			}
		}
		return legacy, nil
	}

	engineKeysMu.Lock()
	defer engineKeysMu.Unlock()
	keys, err := loadEngineKeysLocked()
	if err != nil {
		return "", err
	}

	// Reuse the existing key file if its secret still matches a stored named key.
	if keyFilePath != "" {
		if raw, err := os.ReadFile(keyFilePath); err == nil {
			existing := strings.TrimSpace(string(raw))
			if existing != "" {
				hash := hashWebKey(existing)
				for _, k := range keys {
					if k.ID != "default" && k.Hash == hash {
						// Tighten permissions in case they drifted.
						_ = os.Chmod(keyFilePath, 0o600)
						return existing, nil
					}
				}
			}
		}
	}

	// Mint or rotate a dedicated named key for agent harnesses (only called
	// when API keys are already required).
	secret, err := newEngineSecret()
	if err != nil {
		return "", err
	}
	rec := engineKeyRecord{
		engineAPIIdentity: engineAPIIdentity{
			ID:       harnessModelsKeyID,
			Name:     harnessModelsKeyName,
			Created:  engineKeyNow(),
			Allowed:  []string{},
			Priority: "interactive",
		},
		Hash: hashWebKey(secret),
	}
	updated := false
	for i := range keys {
		if keys[i].ID == harnessModelsKeyID {
			keys[i].Hash = rec.Hash
			keys[i].Allowed = []string{}
			updated = true
			break
		}
	}
	if !updated {
		keys = append(keys, rec)
	}
	if err := saveEngineKeysLocked(keys, false); err != nil {
		return "", err
	}
	if keyFilePath != "" {
		if err := writeFileAtomicPerm(keyFilePath, []byte(secret+"\n"), 0o600, true); err != nil {
			return "", err
		}
	}
	return secret, nil
}

func harnessAvailableModels(ctx context.Context) []harnessAvailableModel {
	n := currentEngineNode()
	if n == nil {
		cat := oaiCatalog()
		out := make([]harnessAvailableModel, 0, len(cat))
		for _, e := range cat {
			out = append(out, harnessAvailableModel{ID: e.ID, Kind: e.Kind})
		}
		return out
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if code, err := directGET(probeCtx, n.V1, "/v1/models", n.APIKey, &list); err == nil && code == 200 {
		out := make([]harnessAvailableModel, 0, len(list.Data))
		seen := map[string]bool{}
		for _, m := range list.Data {
			id := strings.TrimSpace(m.ID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, harnessAvailableModel{ID: id, Kind: "engine"})
		}
		if len(out) > 0 {
			return out
		}
	}
	if n.Direct && strings.TrimSpace(n.Model) != "" {
		return []harnessAvailableModel{{ID: strings.TrimSpace(n.Model), Kind: "engine"}}
	}
	return []harnessAvailableModel{}
}

// --- Snapshot & operations ---

type harnessStatusItem struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Installed    bool     `json:"installed"`
	ConfigPath   string   `json:"config_path"`
	ConfigExists bool     `json:"config_exists"`
	BackupExists bool     `json:"backup_exists"`
	Enabled      bool     `json:"enabled"`
	Models       []string `json:"models"`
	AllModels    bool     `json:"all_models"`
	AutoSync     bool     `json:"auto_sync"`
	BaseURL      string   `json:"base_url,omitempty"`
	KeyStorage   string   `json:"key_storage"`
	InSync       bool     `json:"in_sync"`
	Error        string   `json:"error,omitempty"`
}

type harnessModelsResponse struct {
	OK          bool                    `json:"ok"`
	BaseURL     string                  `json:"base_url"`
	KeyRequired bool                    `json:"key_required"`
	Models      []harnessAvailableModel `json:"models"`
	Harnesses   []harnessStatusItem     `json:"harnesses"`
}

var harnessModelsMu sync.Mutex

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	sa := append([]string(nil), a...)
	sb := append([]string(nil), b...)
	sort.Strings(sa)
	sort.Strings(sb)
	return slices.Equal(sa, sb)
}

func expectedKeyStorage(adapterID string, keyRequired bool, env harnessEnv) string {
	if !keyRequired {
		return "none"
	}
	switch adapterID {
	case "opencode":
		if env.KeyFilePath != "" && !strings.Contains(env.KeyFilePath, "}") {
			return "file_ref"
		}
		return "inline"
	case "pi":
		if env.goos() != "windows" && env.KeyFilePath != "" {
			return "command_ref"
		}
		return "inline"
	default:
		return "inline"
	}
}

func buildHarnessModelsSnapshot(ctx context.Context, env harnessEnv, baseURL string, available []harnessAvailableModel, keyRequired bool) harnessModelsResponse {
	prefs := loadHarnessModelPrefs()
	availIDs := make([]string, 0, len(available))
	for _, m := range available {
		availIDs = append(availIDs, m.ID)
	}

	items := make([]harnessStatusItem, 0, len(harnessAdapters))
	for _, a := range harnessAdapters {
		cfgPath := a.ResolvePath(env)
		installed := env.lookBinary(a.Binary) != ""
		_, statErr := os.Stat(cfgPath)
		exists := statErr == nil
		_, bErr := os.Stat(cfgPath + harnessBackupSuffix)
		backupExists := bErr == nil

		pref, hasPref := prefs[a.ID]
		item := harnessStatusItem{
			ID:           a.ID,
			Label:        a.Label,
			Installed:    installed,
			ConfigPath:   cfgPath,
			ConfigExists: exists,
			BackupExists: backupExists,
			Models:       []string{},
			AllModels:    !hasPref || pref.AllModels,
			AutoSync:     pref.AutoSync,
			KeyStorage:   "none",
		}
		if exists {
			raw, err := os.ReadFile(cfgPath)
			if err != nil {
				item.Error = err.Error()
			} else {
				st, err := a.Inspect(raw, cfgPath)
				if err != nil {
					item.Error = err.Error()
				} else {
					item.Enabled = st.Present
					if st.Models != nil {
						item.Models = st.Models
					}
					item.BaseURL = st.BaseURL
					item.KeyStorage = st.KeyStorage
					if st.Present {
						expectedModels := availIDs
						if hasPref && !pref.AllModels {
							expectedModels = filterAvailableModels(pref.Models, availIDs)
						}
						expectedKey := expectedKeyStorage(a.ID, keyRequired, env)
						item.InSync = st.BaseURL == baseURL &&
							st.KeyStorage == expectedKey &&
							sameStringSet(st.Models, expectedModels)
					}
				}
			}
		}
		items = append(items, item)
	}

	if available == nil {
		available = []harnessAvailableModel{}
	}
	return harnessModelsResponse{
		OK:          true,
		BaseURL:     baseURL,
		KeyRequired: keyRequired,
		Models:      available,
		Harnesses:   items,
	}
}

func filterAvailableModels(selected, available []string) []string {
	availSet := make(map[string]bool, len(available))
	for _, id := range available {
		availSet[id] = true
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(selected))
	for _, id := range selected {
		id = strings.TrimSpace(id)
		if id != "" && availSet[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func sanitizeModelSelection(models []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(models))
	for _, id := range models {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func applyHarnessConfig(env harnessEnv, adapter harnessAdapter, spec harnessApplySpec) error {
	cfgPath := adapter.ResolvePath(env)
	var existing []byte
	if raw, err := os.ReadFile(cfgPath); err == nil {
		existing = raw
	} else if !os.IsNotExist(err) {
		return err
	}
	out, inlineSecret, err := adapter.Apply(existing, cfgPath, spec)
	if err != nil {
		return err
	}
	if len(existing) > 0 {
		if err := ensureHarnessBackup(cfgPath); err != nil {
			return fmt.Errorf("create backup: %w", err)
		}
	}
	targetMode := os.FileMode(0o644)
	if inlineSecret {
		targetMode = 0o600
	}
	return writeFileAtomicPerm(cfgPath, out, targetMode, inlineSecret)
}

func removeHarnessConfig(env harnessEnv, adapter harnessAdapter) (bool, error) {
	cfgPath := adapter.ResolvePath(env)
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	out, changed, err := adapter.Remove(raw, cfgPath)
	if err != nil {
		return false, err
	}
	if !changed {
		return false, nil
	}
	if err := ensureHarnessBackup(cfgPath); err != nil {
		return false, fmt.Errorf("create backup: %w", err)
	}
	if err := writeFileAtomicPerm(cfgPath, out, 0o644, false); err != nil {
		return false, err
	}
	return true, nil
}

// --- HTTP handlers ---

func decodeLimitedJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	return nil
}

func handleHarnessModels(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	env := harnessEnvFunc()
	baseURL := harnessLoomBaseURL(r)
	available := harnessAvailableModels(r.Context())
	keyRequired := harnessKeyRequired()

	harnessModelsMu.Lock()
	snap := buildHarnessModelsSnapshot(r.Context(), env, baseURL, available, keyRequired)
	harnessModelsMu.Unlock()
	sendJSON(w, http.StatusOK, snap)
}

type harnessApplyRequest struct {
	ID       string   `json:"id"`
	All      *bool    `json:"all"`
	Models   []string `json:"models"`
	AutoSync *bool    `json:"auto_sync"`
}

func handleHarnessModelsApply(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req harnessApplyRequest
	if err := decodeLimitedJSON(w, r, &req); err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request body"})
		return
	}
	adapter, ok := findHarnessAdapter(req.ID)
	if !ok {
		sendJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unknown harness"})
		return
	}

	env := harnessEnvFunc()
	baseURL := harnessLoomBaseURL(r)
	available := harnessAvailableModels(r.Context())
	availIDs := make([]string, 0, len(available))
	for _, m := range available {
		availIDs = append(availIDs, m.ID)
	}
	keyRequired := harnessKeyRequired()

	harnessModelsMu.Lock()
	defer harnessModelsMu.Unlock()

	prefs := loadHarnessModelPrefs()
	pref := prefs[adapter.ID]

	useAll := req.All != nil && *req.All
	if req.All == nil && req.Models == nil {
		useAll = true
	}
	var chosen []string
	if useAll {
		chosen = append([]string(nil), availIDs...)
	} else {
		chosen = sanitizeModelSelection(req.Models)
	}
	if len(chosen) == 0 {
		sendJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "select at least one Loom model to publish"})
		return
	}

	var apiKey string
	if keyRequired {
		var err error
		apiKey, err = ensureHarnessAPIKey(env.KeyFilePath)
		if err != nil {
			sendJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": fmt.Sprintf("prepare API key: %v", err)})
			return
		}
	}

	spec := harnessApplySpec{
		BaseURL:     baseURL,
		Models:      chosen,
		KeyRequired: keyRequired,
		APIKey:      apiKey,
		KeyFilePath: env.KeyFilePath,
		GOOS:        env.goos(),
	}
	if err := applyHarnessConfig(env, adapter, spec); err != nil {
		sendJSON(w, http.StatusUnprocessableEntity, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	pref.AllModels = useAll || sameStringSet(chosen, availIDs)
	if pref.AllModels {
		pref.Models = nil
	} else {
		pref.Models = chosen
	}
	if req.AutoSync != nil {
		pref.AutoSync = *req.AutoSync
	}
	prefs[adapter.ID] = pref
	_ = saveHarnessModelPrefs(prefs)

	snap := buildHarnessModelsSnapshot(r.Context(), env, baseURL, available, keyRequired)
	sendJSON(w, http.StatusOK, snap)
}

type harnessIDRequest struct {
	ID string `json:"id"`
}

func handleHarnessModelsRemove(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req harnessIDRequest
	if err := decodeLimitedJSON(w, r, &req); err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request body"})
		return
	}
	adapter, ok := findHarnessAdapter(req.ID)
	if !ok {
		sendJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unknown harness"})
		return
	}

	env := harnessEnvFunc()
	baseURL := harnessLoomBaseURL(r)
	available := harnessAvailableModels(r.Context())
	keyRequired := harnessKeyRequired()

	harnessModelsMu.Lock()
	defer harnessModelsMu.Unlock()

	if _, err := removeHarnessConfig(env, adapter); err != nil {
		sendJSON(w, http.StatusUnprocessableEntity, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	prefs := loadHarnessModelPrefs()
	delete(prefs, adapter.ID)
	_ = saveHarnessModelPrefs(prefs)

	snap := buildHarnessModelsSnapshot(r.Context(), env, baseURL, available, keyRequired)
	sendJSON(w, http.StatusOK, snap)
}

func handleHarnessModelsSync(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req harnessIDRequest
	if err := decodeLimitedJSON(w, r, &req); err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request body"})
		return
	}
	if req.ID != "" {
		if _, ok := findHarnessAdapter(req.ID); !ok {
			sendJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unknown harness"})
			return
		}
	}

	env := harnessEnvFunc()
	baseURL := harnessLoomBaseURL(r)
	available := harnessAvailableModels(r.Context())
	keyRequired := harnessKeyRequired()

	harnessModelsMu.Lock()
	defer harnessModelsMu.Unlock()

	if err := syncHarnessesLocked(r.Context(), env, baseURL, available, keyRequired, req.ID, false); err != nil {
		sendJSON(w, http.StatusUnprocessableEntity, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	snap := buildHarnessModelsSnapshot(r.Context(), env, baseURL, available, keyRequired)
	sendJSON(w, http.StatusOK, snap)
}

func syncHarnessesLocked(ctx context.Context, env harnessEnv, baseURL string, available []harnessAvailableModel, keyRequired bool, onlyID string, onlyAuto bool) error {
	availIDs := make([]string, 0, len(available))
	for _, m := range available {
		availIDs = append(availIDs, m.ID)
	}
	if len(availIDs) == 0 {
		if onlyAuto {
			return nil
		}
		return errors.New("no Loom models available to publish")
	}

	prefs := loadHarnessModelPrefs()
	snap := buildHarnessModelsSnapshot(ctx, env, baseURL, available, keyRequired)

	var apiKey string
	var apiKeyReady bool
	var firstErr error

	for _, item := range snap.Harnesses {
		if onlyID != "" && item.ID != onlyID {
			continue
		}
		if !item.Enabled {
			continue
		}
		pref, hasPref := prefs[item.ID]
		if onlyAuto && (!hasPref || !pref.AutoSync) {
			continue
		}
		if item.InSync {
			continue
		}
		adapter, ok := findHarnessAdapter(item.ID)
		if !ok {
			continue
		}
		chosen := availIDs
		if hasPref && !pref.AllModels {
			chosen = filterAvailableModels(pref.Models, availIDs)
		}
		if len(chosen) == 0 {
			continue
		}
		if keyRequired && !apiKeyReady {
			var err error
			apiKey, err = ensureHarnessAPIKey(env.KeyFilePath)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			apiKeyReady = true
		}
		spec := harnessApplySpec{
			BaseURL:     baseURL,
			Models:      chosen,
			KeyRequired: keyRequired,
			APIKey:      apiKey,
			KeyFilePath: env.KeyFilePath,
			GOOS:        env.goos(),
		}
		if err := applyHarnessConfig(env, adapter, spec); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// watchHarnessModels keeps harnesses with AutoSync enabled updated when Loom's
// model catalog, endpoint, or API-key policy changes.
func watchHarnessModels(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			prefs := loadHarnessModelPrefs()
			hasAuto := false
			for _, p := range prefs {
				if p.AutoSync {
					hasAuto = true
					break
				}
			}
			if !hasAuto {
				continue
			}
			env := harnessEnvFunc()
			baseURL := harnessLoomBaseURL(nil)
			available := harnessAvailableModels(ctx)
			keyRequired := harnessKeyRequired()

			harnessModelsMu.Lock()
			_ = syncHarnessesLocked(ctx, env, baseURL, available, keyRequired, "", true)
			harnessModelsMu.Unlock()
		}
	}
}
