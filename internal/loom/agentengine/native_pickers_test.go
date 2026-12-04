package agentengine

import (
	"slices"
	"strings"
	"testing"
)

func TestNativePickerFootersAndLists(t *testing.T) {
	oc, pi := profileFor("opencode"), profileFor("pi")
	footer := "  ┃  Build ·\x1b[38;2;255;255;255m Sample Model \x1b[38;2;128;128;128mSample Provider · deep\n  ╹▀▀▀\n  16 (0%)"
	if c := readControls(oc, footer); c.Mode != "build" || c.Model != "Sample Model" || c.Effort != "deep" {
		t.Fatalf("OpenCode controls: %+v", c)
	}
	if c := readControls(pi, "↑11 ↓5 0.0%/128k (auto)     (local) sample • thinking off"); c.Model != "sample" || c.Effort != "off" {
		t.Fatalf("Pi controls: %+v", c)
	}
	if !pi.WorkingLine.MatchString("── ⠹ Working ───────────────\n\n0.0%/128k (auto)     sample") {
		t.Fatal("Pi's working indicator must enable the interrupt button")
	}

	ocFrame := "      \x1b[48;2;20;20;20m    Select variant   esc\n" +
		"      \x1b[48;2;20;20;20m┃\x1b[48;2;35;52;75m   Default        \n" +
		"      \x1b[48;2;20;20;20m  ▪ deep           "
	l := oc.parseScreenList(ocFrame)
	if len(l.Options) != 2 || l.Cursor != 0 || l.Options[1].Label != "deep" {
		t.Fatalf("OpenCode must follow the cursor above the selected variant: %+v", l)
	}
	piFrame := "Thinking Level\n\n>\n\n→ ✓ off     No reasoning\n    low     Light reasoning\n\n  Enter to select · Ctrl+S to set as default · Escape/Ctrl+C to cancel"
	l = pi.parseScreenList(piFrame)
	if len(l.Options) != 2 || l.Cursor != 0 || l.Options[1].Label != "low" {
		t.Fatalf("Pi thinking picker: %+v", l)
	}
	permission := "  ┃  △ Permission required\n  ┃  $ printf hello\n  ┃   Allow once  \x1b[48;2;35;52;75m Always allow \x1b[48;2;32;32;32m  Reject  ctrl+f fullscreen  ⇆ select  enter confirm"
	l = oc.parseScreenList(permission)
	if len(l.Options) != 3 || l.Cursor != 1 {
		t.Fatalf("OpenCode permission choices: %+v", l)
	}
}

func TestNativeExactResumeArgs(t *testing.T) {
	for _, mode := range []string{"opencode", "pi"} {
		p := profileFor(mode)
		argv := p.Argv(mode, LaunchOptions{ResumeID: "older-session", Continue: true})
		if !slices.Equal(argv, []string{mode, "--session", "older-session"}) || p.Resume != "exact" {
			t.Fatalf("%s exact resume: %v", mode, argv)
		}
	}
	got := profileFor("pi").Argv("pi", LaunchOptions{Model: "local/test", Effort: "off"})
	if strings.Join(got, " ") != "pi --model local/test --thinking off" {
		t.Fatalf("Pi launch controls: %v", got)
	}
}
