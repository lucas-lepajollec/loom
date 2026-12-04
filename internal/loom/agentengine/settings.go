package agentengine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// Settings are the engine-wide defaults. Raw keeps every key the interface
// saved, so settings the engine does not interpret round-trip unchanged.
type Settings struct {
	ClaudeMode        string
	CodexBypass       bool
	AntigravityBypass bool
	RunMode           string
	DefaultDir        string
	DisabledCLIs      map[string]bool
	Raw               map[string]any
}

var settingsMu sync.Mutex

func (e *Engine) settingsPath() string { return filepath.Join(e.cfg.Home, "settings.json") }

func defaultSettingsRaw() map[string]any {
	return map[string]any{
		"claudeMode":                      "dangerously-skip-permissions",
		"codexDangerouslyBypassApprovals": false,
		"antigravitySkipPermissions":      false,
		"runMode":                         "claude",
		"autoNameSessions":                false,
		"approvalsInboxEnabled":           true,
		"subagentTrackingEnabled":         true,
		"disabledClis":                    []any{},
	}
}

func (e *Engine) loadSettings() Settings {
	raw := defaultSettingsRaw()
	if b, err := os.ReadFile(e.settingsPath()); err == nil {
		var saved map[string]any
		if json.Unmarshal(b, &saved) == nil {
			for k, v := range saved {
				raw[k] = v
			}
		}
	}
	return settingsFromRaw(raw)
}

func settingsFromRaw(raw map[string]any) Settings {
	s := Settings{Raw: raw, DisabledCLIs: map[string]bool{}}
	s.ClaudeMode, _ = raw["claudeMode"].(string)
	s.CodexBypass, _ = raw["codexDangerouslyBypassApprovals"].(bool)
	s.AntigravityBypass, _ = raw["antigravitySkipPermissions"].(bool)
	s.RunMode, _ = raw["runMode"].(string)
	s.DefaultDir, _ = raw["defaultWorkingDir"].(string)
	if list, ok := raw["disabledClis"].([]any); ok {
		for _, v := range list {
			if id, ok := v.(string); ok {
				s.DisabledCLIs[id] = true
			}
		}
	}
	return s
}

// Settings returns a copy of the current settings.
func (e *Engine) Settings() Settings {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return e.settings
}

// SettingsMap is the JSON form served by GET /settings.
func (e *Engine) SettingsMap() map[string]any {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	out := make(map[string]any, len(e.settings.Raw)+2)
	for k, v := range e.settings.Raw {
		out[k] = v
	}
	out["engine"] = "loom"
	return out
}

// PatchSettings merges keys into the settings and saves them.
func (e *Engine) PatchSettings(patch map[string]any) (map[string]any, error) {
	settingsMu.Lock()
	raw := make(map[string]any, len(e.settings.Raw))
	for k, v := range e.settings.Raw {
		raw[k] = v
	}
	for k, v := range patch {
		if k == "engine" {
			continue
		}
		if v == nil {
			delete(raw, k)
			continue
		}
		if sub, ok := v.(map[string]any); ok {
			if cur, ok := raw[k].(map[string]any); ok {
				merged := map[string]any{}
				for kk, vv := range cur {
					merged[kk] = vv
				}
				for kk, vv := range sub {
					merged[kk] = vv
				}
				raw[k] = merged
				continue
			}
		}
		raw[k] = v
	}
	b, err := json.MarshalIndent(raw, "", " ")
	if err == nil {
		err = writeFileAtomic(e.settingsPath(), b, 0o600)
	}
	if err == nil {
		e.settings = settingsFromRaw(raw)
	}
	settingsMu.Unlock()
	if err != nil {
		return nil, err
	}
	out := e.SettingsMap()
	e.bus.publish("settings:updated", out)
	return out, nil
}

// SetCLIEnabled turns a CLI on or off in the new-session picker.
func (e *Engine) SetCLIEnabled(id string, enabled bool) error {
	s := e.Settings()
	var list []any
	for k := range s.DisabledCLIs {
		if k != id {
			list = append(list, k)
		}
	}
	if !enabled {
		list = append(list, id)
	}
	if list == nil {
		list = []any{}
	}
	_, err := e.PatchSettings(map[string]any{"disabledClis": list})
	return err
}

// CLIInfo is one entry of GET /clis.
type CLIInfo struct {
	ID             string   `json:"id"`
	Label          string   `json:"label"`
	ShortBadge     string   `json:"shortBadge"`
	Kind           string   `json:"kind"`
	Installed      bool     `json:"installed"`
	Enabled        bool     `json:"enabled"`
	Version        string   `json:"version,omitempty"`
	Path           string   `json:"path,omitempty"`
	InstallCommand string   `json:"installCommand,omitempty"`
	Transcript     string   `json:"transcript"`
	Conversation   bool     `json:"conversation"`
	Resume         string   `json:"resume"`
	ModelAtLaunch  bool     `json:"modelAtLaunch"`
	Efforts        []string `json:"efforts,omitempty"`
	Hooks          bool     `json:"hooks"`
	Controls       bool     `json:"controls"`
	ActiveTools    bool     `json:"activeTools"`
	Edits          bool     `json:"edits"`
	Interrupt      bool     `json:"interrupt"`
	ScreenAnswers  bool     `json:"screenAnswers"`
}

// CLIs reports every known CLI and whether it is installed, probing installed
// binary versions in parallel so cold cache lookups stay fast.
func (e *Engine) CLIs() []CLIInfo {
	s := e.Settings()
	out := make([]CLIInfo, len(profiles))
	var wg sync.WaitGroup
	for i, p := range profiles {
		path := ""
		installed := true
		if p.Binary != "" {
			path = lookCLI(p.Binary)
			installed = path != ""
		}
		out[i] = CLIInfo{ID: p.ID, Label: p.Label, ShortBadge: p.ShortBadge, Kind: p.Kind, Installed: installed,
			Enabled: !s.DisabledCLIs[p.ID], Path: path, InstallCommand: p.Install, Transcript: p.Transcript,
			Conversation: p.Transcript == "claude-jsonl" || p.Transcript == "codex-rollout" || p.Transcript == "antigravity-db" || p.Transcript == "opencode-db" || p.Transcript == "pi-jsonl",
			Resume:       p.Resume, ModelAtLaunch: p.ModelFlag, Efforts: p.Efforts, Hooks: p.Hooks,
			Controls: p.hasControls(), ActiveTools: p.ActiveTools, Edits: p.Edits, Interrupt: p.Interrupt,
			ScreenAnswers: p.ScreenAnswers || p.DigitAnswers}
		if installed && p.Binary != "" {
			wg.Add(1)
			go func(idx int, prof *Profile) {
				defer wg.Done()
				out[idx].Version = versionOf(prof)
			}(i, p)
		}
	}
	wg.Wait()
	return out
}
