// Package nativeagent owns Loom's durable CLI sessions and conversation wire model.
package nativeagent

import "encoding/json"

type Session struct {
	mode     string
	Name     string `json:"name,omitempty"`
	Archive  bool   `json:"archive,omitempty"`
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Dir      string `json:"dir"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	Created  int64  `json:"created"`
}

type Option struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type Step struct {
	Text   string `json:"text"`
	Status string `json:"status,omitempty"`
}
type Event struct {
	Title   string   `json:"title,omitempty"`
	Status  string   `json:"status,omitempty"`
	Steps   []Step   `json:"steps,omitempty"`
	Fields  []Field  `json:"fields,omitempty"`
	Kind    string   `json:"kind"`
	Text    string   `json:"text,omitempty"`
	Key     string   `json:"key,omitempty"`
	Options []Option `json:"options,omitempty"`
}

type Action struct {
	Files  []string            `json:"files,omitempty"`
	Values map[string][]string `json:"values,omitempty"`
	ID     string              `json:"id"`
	Kind   string              `json:"kind"`
	Text   string              `json:"text,omitempty"`
	Key    string              `json:"key,omitempty"`
}

type frame = map[string]any

func obj(v any) frame  { m, _ := v.(map[string]any); return m }
func str(v any) string { s, _ := v.(string); return s }
func arr(v any) []any  { a, _ := v.([]any); return a }
func description(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil || v == nil {
		return ""
	}
	return string(b)
}
