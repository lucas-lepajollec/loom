package nativeagent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDurableReceipts(t *testing.T) {
	dir := t.TempDir()
	a := Action{ID: NewID(), Kind: "send", Text: "private synthetic prompt"}
	calls := 0
	send := func() error { calls++; return nil }
	if e := deliverOnce(dir, a, send); e != nil {
		t.Fatal(e)
	}
	if e := deliverOnce(dir, a, send); e != nil || calls != 1 {
		t.Fatal(e, calls)
	}
	a.Text = "changed"
	if e := deliverOnce(dir, a, send); e == nil {
		t.Fatal("ID reuse accepted")
	}
	a.ID = NewID()
	if e := deliverOnce(dir, a, func() error { return &deliveryError{errors.New("pipe closed")} }); e == nil {
		t.Fatal("lost error")
	}
	if e := deliverOnce(dir, a, send); e == nil || calls != 1 {
		t.Fatal("ambiguous action replayed")
	}
	a.ID = NewID()
	if e := deliverOnce(dir, a, func() error { return errors.New("invalid input") }); e == nil {
		t.Fatal("lost validation")
	}
	if _, e := os.Stat(filepath.Join(dir, a.ID)); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}
func TestQuestionChoices(t *testing.T) {
	fields := []Field{{ID: "choice", Required: true, Choices: []string{"a", "b"}}, {ID: "count", Type: "integer"}}
	if _, e := validateFields(fields, map[string][]string{"choice": {"c"}}); e == nil {
		t.Fatal("unoffered choice")
	}
	if _, e := validateFields(fields, nil); e == nil {
		t.Fatal("missing answer")
	}
	v, e := validateFields(fields, map[string][]string{"choice": {"b"}, "count": {"3"}})
	if e != nil || v["count"] != int64(3) {
		t.Fatal(v, e)
	}
}

func TestOnlyAcceptedModelChangeIsRestored(t *testing.T) {
	dir := t.TempDir()
	s := Session{Provider: "claude", Model: "initial"}
	p := newProtocol(s, func(Event) {}, func(frame) error { return nil })
	p.saveSettings = func(v sessionSettings) error { return saveSettings(dir, v) }
	p.status("ready")
	p.models = []Option{{"replacement", "Replacement"}}
	choose := Action{Kind: "model", Text: "replacement"}
	if err := p.action(choose); err != nil {
		t.Fatal(err)
	}
	p.settingReply(p.sequence, false)
	v, err := loadSettings(dir, s)
	if err != nil || v.Model != "initial" {
		t.Fatal(v, err)
	}
	if err := p.action(choose); err != nil {
		t.Fatal(err)
	}
	p.settingReply(p.sequence, true)
	v, err = loadSettings(dir, s)
	if err != nil || v.Model != "replacement" {
		t.Fatal(v, err)
	}
}
