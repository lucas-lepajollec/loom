package nativeagent

import (
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/lucas-lepajollec/loom/internal/loom/store"
)

type sessionSettings struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	Mode   string `json:"mode,omitempty"`
}

func loadSettings(dir string, s Session) (sessionSettings, error) {
	v := sessionSettings{Model: s.Model, Effort: s.Effort}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if os.IsNotExist(err) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	err = json.Unmarshal(b, &v)
	return v, err
}
func (p *protocol) selected(a Action) {
	switch a.Kind {
	case "model":
		p.session.Model = a.Text
	case "permissions":
		p.session.mode = a.Text
		p.approvalPolicy = a.Text
	case "effort":
		p.session.Effort = a.Text
	}
	if p.saveSettings != nil {
		if err := p.saveSettings(sessionSettings{Model: p.session.Model, Effort: p.session.Effort, Mode: p.session.mode}); err != nil {
			p.event("diagnostic", "Could not save CLI settings for resume: "+err.Error())
		}
	}
}
func saveSettings(dir string, v sessionSettings) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return store.WriteFileAtomic(filepath.Join(dir, "settings.json"), b, 0600)
}

type setting struct {
	value   string
	options []Option
	remote  string
}

func (p *protocol) offer(key, value, remote string, opts []Option) {
	if len(opts) == 0 {
		return
	}
	p.settings[key] = setting{value, opts, remote}
	p.emit(Event{Kind: "setting", Key: key, Text: value, Options: opts})
}
func options(values ...string) []Option {
	items := make([]Option, 0, len(values))
	for _, v := range values {
		items = append(items, Option{v, v})
	}
	return items
}
func (p *protocol) configure(a Action) error {
	if p.state != "ready" {
		return errors.New("CLI is not ready")
	}
	cfg, ok := p.settings[a.Kind]
	if !ok {
		return errors.New("setting unavailable")
	}
	permitted := false
	for _, option := range cfg.options {
		if option.ID == a.Text {
			permitted = true
			break
		}
	}
	if !permitted {
		return errors.New("invalid setting")
	}
	switch p.session.Provider {
	case "codex":
		p.selected(a)
		p.offer(a.Kind, a.Text, cfg.remote, cfg.options)
		return nil
	case "claude":
		return p.changeSetting(a, func() error { return p.control("set_permission_mode", frame{"mode": a.Text}) })
	default:
		return p.agyChange(a)
	}
}
func (p *protocol) agyChange(a Action) error {
	return p.changeSetting(a, func() error {
		if cfg := p.settings[a.Kind]; cfg.remote != "" {
			return p.rpc("session/set_config_option", frame{"sessionId": p.nativeID, "configId": cfg.remote, "value": a.Text})
		}
		if a.Kind == "model" {
			return p.rpc("session/set_model", frame{"sessionId": p.nativeID, "modelId": a.Text})
		}
		return p.rpc("session/set_mode", frame{"sessionId": p.nativeID, "modeId": a.Text})
	})
}

// A restored session becomes writable only after ACP confirms each saved
// setting against the choices advertised by this particular session.
func (p *protocol) restoreAgySettings() error {
	for len(p.restoreQueue) > 0 {
		a := p.restoreQueue[0]
		p.restoreQueue = p.restoreQueue[1:]
		cfg := p.settings[a.Kind]
		if a.Text == "" || cfg.value == a.Text {
			continue
		}
		for _, option := range cfg.options {
			if option.ID == a.Text {
				return p.agyChange(a)
			}
		}
		p.fail("Antigravity no longer offers the saved " + a.Kind + " setting. Open the terminal to review it.")
		return nil
	}
	p.status("ready")
	return nil
}

func (p *protocol) changeSetting(a Action, send func() error) error {
	if e := send(); e != nil {
		return e
	}
	p.changes[p.sequence] = a
	return nil
}
func (p *protocol) settingReply(n int, ok bool) {
	a, exists := p.changes[n]
	if !exists {
		return
	}
	delete(p.changes, n)
	if !ok {
		return
	}
	p.selected(a)
	if a.Kind == "model" {
		p.event("model", a.Text)
		return
	}
	cfg := p.settings[a.Kind]
	p.offer(a.Kind, a.Text, cfg.remote, cfg.options)
}
func (p *protocol) agySettings(r frame) {
	modes := obj(r["modes"])
	var modesList []Option
	for _, v := range arr(modes["availableModes"]) {
		m := obj(v)
		if id := str(m["id"]); id != "" {
			modesList = append(modesList, Option{id, str(m["name"])})
		}
	}
	p.offer("permissions", str(modes["currentModeId"]), "", modesList)
	for _, v := range arr(r["configOptions"]) {
		m := obj(v)
		id := str(m["id"])
		var key string
		switch str(m["category"]) {
		case "mode":
			key = "permissions"
		case "thought_level":
			key = "effort"
		case "model":
			key = "model"
		default:
			continue
		}
		var list []Option
		for _, v := range arr(m["options"]) {
			option := obj(v)
			value := str(option["value"])
			if value != "" {
				list = append(list, Option{value, str(option["name"])})
			}
		}
		p.offer(key, str(m["currentValue"]), id, list)
		if key == "model" && len(list) > 0 {
			p.models = list
			p.emit(Event{Kind: "models", Options: list})
			p.event("model", str(m["currentValue"]))
		}
	}
}

// Audited identifies the protocol baselines exercised by tools/check-agent-clis.py.
//
//go:embed compatibility.json
var compatibilityJSON []byte

var audited = func() map[string]string {
	var versions map[string]string
	if err := json.Unmarshal(compatibilityJSON, &versions); err != nil {
		panic(err)
	}
	return versions
}()
