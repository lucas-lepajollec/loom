package loom

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Cloud provider sync: centralizes API keys and curated model lists in Loom
// and pushes or exports ready-to-use snippets/configs to external agents
// (Hermes, Claude/Codex env, OpenAI-compatible env, T3 Code custom models).

type cloudSyncTarget struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Detected bool   `json:"detected"`
	Path     string `json:"path,omitempty"`
	CanWrite bool   `json:"can_write"`
	Note     string `json:"note"`
}

func detectCloudSyncTargets() []cloudSyncTarget {
	home, _ := os.UserHomeDir()
	hermesEnv := filepath.Join(home, ".hermes", ".env")
	t3Path := t3SettingsPath()
	shellEnv := filepath.Join(LoomHome(), "cloud-providers.env")

	_, hermesErr := os.Stat(filepath.Join(home, ".hermes"))
	_, t3Err := os.Stat(t3Path)

	return []cloudSyncTarget{
		{
			ID:       "env_file",
			Name:     "Fichier env Loom (sourceable par agents/terminaux)",
			Detected: true,
			Path:     shellEnv,
			CanWrite: true,
			Note:     "Écrit les variables OPENAI_BASE_URL / API_KEY dans un fichier 0600 pour tes agents et terminaux.",
		},
		{
			ID:       "hermes",
			Name:     "Hermes Agent (~/.hermes/.env)",
			Detected: hermesErr == nil,
			Path:     hermesEnv,
			CanWrite: hermesErr == nil,
			Note:     "Met à jour la clé fournisseur correspondante dans ~/.hermes/.env.",
		},
		{
			ID:       "t3_snippet",
			Name:     "T3 Code / Agent OpenAI-compatible (snippet)",
			Detected: t3Err == nil,
			Path:     t3Path,
			CanWrite: false,
			Note:     "Génère la configuration prête à importer (endpoint, modèles sélectionnés, variable d'environnement).",
		},
	}
}

func envKeyNameForProvider(p CloudProvider) string {
	low := strings.ToLower(p.Endpoint + " " + p.Name + " " + p.ID)
	switch {
	case strings.Contains(low, "openrouter"):
		return "OPENROUTER_API_KEY"
	case strings.Contains(low, "anthropic"):
		return "ANTHROPIC_API_KEY"
	case strings.Contains(low, "deepseek"):
		return "DEEPSEEK_API_KEY"
	case strings.Contains(low, "mistral"):
		return "MISTRAL_API_KEY"
	case strings.Contains(low, "groq"):
		return "GROQ_API_KEY"
	case strings.Contains(low, "generativelanguage.googleapis") || strings.Contains(low, "gemini"):
		return "GEMINI_API_KEY"
	case strings.Contains(low, "openai.com"):
		return "OPENAI_API_KEY"
	default:
		slug := strings.ToUpper(strings.ReplaceAll(slugID(p.Name), "-", "_"))
		if slug == "" {
			return "OPENAI_API_KEY"
		}
		return slug + "_API_KEY"
	}
}

// GET /api/cloud/sync/targets
func handleCloudSyncTargets(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "targets": detectCloudSyncTargets()})
}

// POST /api/cloud/sync/apply  { provider_id, target, include_key? }
func handleCloudSyncApply(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		ProviderID string `json:"provider_id"`
		Target     string `json:"target"`
	}
	if !workspaceDecode(w, r, &req) {
		return
	}
	p, ok := workspaceSessions.providerByID(req.ProviderID)
	if !ok {
		sendJSON(w, 404, map[string]any{"ok": false, "error": "provider not found"})
		return
	}
	key := workspaceSessions.keyFor(p.ID)
	envVar := envKeyNameForProvider(p)

	switch req.Target {
	case "env_file":
		if key == "" {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "provider API key is not loaded in Loom"})
			return
		}
		path := filepath.Join(LoomHome(), "cloud-providers.env")
		existing := map[string]string{}
		if b, err := os.ReadFile(path); err == nil {
			existing = parseEnv(string(b))
		}
		existing[envVar] = key
		existing[strings.TrimSuffix(envVar, "_API_KEY")+"_BASE_URL"] = p.Endpoint
		if p.Model != "" {
			existing[strings.TrimSuffix(envVar, "_API_KEY")+"_MODEL"] = p.Model
		}
		if err := memWriteFileAtomic(path, []byte(formatEnv(existing)), 0600); err != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{
			"ok":      true,
			"written": path,
			"env_var": envVar,
			"message": fmt.Sprintf("Exported %s (%s) to %s", p.Name, envVar, path),
		})
	case "hermes":
		if key == "" {
			sendJSON(w, 400, map[string]any{"ok": false, "error": "provider API key is not loaded in Loom"})
			return
		}
		home, _ := os.UserHomeDir()
		hermesDir := filepath.Join(home, ".hermes")
		if !isDir(hermesDir) {
			sendJSON(w, 404, map[string]any{"ok": false, "error": "~/.hermes directory not found on this machine"})
			return
		}
		path := filepath.Join(hermesDir, ".env")
		existing := map[string]string{}
		if b, err := os.ReadFile(path); err == nil {
			existing = parseEnv(string(b))
		}
		existing[envVar] = key
		if err := memWriteFileAtomic(path, []byte(formatEnv(existing)), 0600); err != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{
			"ok":      true,
			"written": path,
			"env_var": envVar,
			"message": fmt.Sprintf("Synced %s to %s", envVar, path),
		})
	case "t3_snippet":
		snippet, _ := json.MarshalIndent(map[string]any{
			"provider": p.Name,
			"base_url": p.Endpoint,
			"env_var":  envVar,
			"default":  p.Model,
			"models":   p.Models,
		}, "", "  ")
		sendJSON(w, 200, map[string]any{
			"ok":      true,
			"env_var": envVar,
			"snippet": string(snippet),
		})
	default:
		sendJSON(w, 400, map[string]any{"ok": false, "error": "unknown sync target"})
	}
}
