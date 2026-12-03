package agentengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Frames captured from Codex 0.172.0, Claude Code 2.1.334 and Antigravity
// CLI 1.5.23 on 3 December 2026.

const codexModelPicker = `  Select Model and Effort
  1. GPT-6.2-Sol              Fast, go-to model for coding and everyday work.
› 2. GPT-6.2-Astra (current)  Our most capable model for complex coding and professional work.
  3. GPT-6.1 Terra            Efficient model that excels at visual understanding and computer use.
  4. GPT-6.1-Sol              Previous generation model for coding and everyday work.
  5. GPT-6-Astra              Previous generation model for complex coding and professional work.
  6. GPT-6-Sol                Legacy model for coding and everyday work.
  7. GPT-6-Luna               Fast and affordable model for easier tasks.
  8. GPT-5.6-Luna             Legacy fast model for simpler tasks.
  enter select · esc back`

const codexQuestion = `• Explored · 1 nonzero exit
  └ List d.txt (exit 2)
  Question 1/2 (2 unanswered)
  Quelle couleur ?
  › 1. Rouge              Écrire « Rouge » sur la première ligne.
    2. Bleu               Écrire « Bleu » sur la première ligne.
    3. None of the above  Optionally, add details in notes (tab)
  tab to add notes | enter to submit answer | ←/→ to navigate questions | esc to interrupt`

const claudeMulti = `←  ☒ Couleur  ☐ Fruits  ✔ Submit  →
Quels fruits ?
❯ 1. [✔] Pomme
         Pomme
  2. [ ] Poire
         Poire
  3. [✔] Kiwi
         Kiwi
  4. [ ] Type something
     Submit
────────────────────────────────────────────────────────
  5. Chat about this
Enter to select · Tab/Arrow keys to navigate · Esc to cancel`

const claudePlan = ` Claude has written up a plan and is ready to execute. Would you like to proceed?
 ❯ 1. Yes, and use auto mode
   2. Yes, manually approve edits
   3. Tell Claude what to change
      shift+tab to approve with this feedback
 ctrl+g to edit in Vim · ~/.…/plan.md`

const agyModel = `────────────────────────────────────────────────────────────
Switch Model
  Search:
          ────────────────────
> Gemini 4 Neon     (current)
  Gemini 4 Carbon
  Gemini 4 Hydrogen
  Orchestrator
  Claude Opus 5.5
  Claude Sonnet 5.5
  Effort  ◂      ●━━━━━━━━━━◉──────────○──────────○      ▸
                low      medium      high       xhigh
            Balanced speed and reasoning quality for most tasks
Keyboard: ↑/↓ Navigate  ←/→ Effort  enter Select  esc Go Back
                                                                                           plan · Gemini 4 Neon · medium`

const agyQuestion = `? Which color would you like to write to e.txt?
Question
────────────────────────────────────────────────────────────
Question 1/1: Which color would you like to write to e.txt?
> 1. (Recommended) Red
  2. Blue
  3. Write-in...
  ↑/↓ Navigate · enter Select · esc Skip
esc to cancel                                                                              plan · Gemini 4 Neon · medium`

func labels(opts []ApprovalOption) string {
	var out []string
	for _, o := range opts {
		out = append(out, o.Label)
	}
	return strings.Join(out, "|")
}

func TestParseListNumberedWithCursor(t *testing.T) {
	l := parseList(codexModelPicker)
	if len(l.Options) != 8 || l.Cursor != 1 || !l.Numbered {
		t.Fatalf("codex picker: %d options, cursor %d", len(l.Options), l.Cursor)
	}
	if l.Options[1].Label != "GPT-6.2-Astra (current)" || !strings.HasPrefix(l.Options[1].Hint, "Our most capable") {
		t.Fatalf("option 2 = %+v", l.Options[1])
	}
	if i := findOption(l.Options, "gpt-6.2-sol"); i != 0 {
		t.Fatalf("findOption sol = %d", i)
	}
	if !profileFor("codex").Dialogs[0].MatchString(codexModelPicker + "\n") {
		t.Fatal("codex picker with the cursor on option 2 is not detected")
	}
}

func TestParseListQuestionsAndPlans(t *testing.T) {
	q := parseList(codexQuestion)
	if labels(q.Options) != "Rouge|Bleu|None of the above" || !q.Options[2].Text || q.Options[0].Text {
		t.Fatalf("codex question: %+v", q.Options)
	}
	if !questionScreen.MatchString(codexQuestion) {
		t.Fatal("codex question kind")
	}
	detected := false
	for _, re := range profileFor("codex").Dialogs {
		detected = detected || re.MatchString(codexQuestion)
	}
	if !detected {
		t.Fatal("codex question is not detected")
	}
	m := parseList(claudeMulti)
	if len(m.Options) != 5 || !m.Options[0].Multi || !m.Options[0].Checked || m.Options[1].Checked || !m.Options[3].Text {
		t.Fatalf("claude multi: %+v", m.Options)
	}
	if m.Options[0].Hint != "" {
		t.Fatalf("a description equal to the label is dropped: %q", m.Options[0].Hint)
	}
	p := parseList(claudePlan)
	if len(p.Options) != 3 || !p.Options[2].Text || !strings.Contains(p.Options[2].Hint, "shift+tab") {
		t.Fatalf("claude plan: %+v", p.Options)
	}
	if !planScreen.MatchString(claudePlan) {
		t.Fatal("claude plan kind")
	}
	a := parseList(agyQuestion)
	if labels(a.Options) != "(Recommended) Red|Blue|Write-in..." || !a.Options[2].Text || a.Cursor != 0 {
		t.Fatalf("antigravity question: %+v cursor %d", a.Options, a.Cursor)
	}
}

func TestParseCursorList(t *testing.T) {
	l := parseList(agyModel)
	if l.Numbered || l.Cursor != 0 || labels(l.Options) != "Gemini 4 Neon|Gemini 4 Carbon|Gemini 4 Hydrogen|Orchestrator|Claude Opus 5.5|Claude Sonnet 5.5" {
		t.Fatalf("antigravity /model: %q cursor %d", labels(l.Options), l.Cursor)
	}
	if l.Options[0].Hint != "(current)" {
		t.Fatalf("current hint: %+v", l.Options[0])
	}
	if i := findOption(l.Options, "Claude Sonnet 5.5"); i != 5 {
		t.Fatalf("findOption = %d", i)
	}
	// A composer prompt alone is no list.
	if l := parseList("> hello\n? for shortcuts"); len(l.Options) != 0 {
		t.Fatalf("composer read as a list: %+v", l.Options)
	}
}

func TestReadControls(t *testing.T) {
	claude := "❯ \n──────\n  ⏸ plan mode on (shift+tab to cycle) · ← 1 agent\n                                       ● high · /effort"
	if c := readControls(profileFor("claude"), claude); c.Mode != "plan" || c.Effort != "high" {
		t.Fatalf("claude: %+v", c)
	}
	if c := readControls(profileFor("claude"), "  ⏸ manual mode on · ? for shortcuts · ← 1 agent      ◐ medium · /effort"); c.Mode != "default" || c.Effort != "medium" {
		t.Fatalf("claude manual: %+v", c)
	}
	codex := "› Ask Codex to do anything\n  GPT-6.2-Astra medium · /tmp/exp\n  ← for agents · ? for shortcuts       Plan mode (shift+tab to cycle) · ⚠ 1 warning"
	if c := readControls(profileFor("codex"), codex); c.Model != "GPT-6.2-Astra" || c.Effort != "medium" || c.Mode != "plan" {
		t.Fatalf("codex: %+v", c)
	}
	if c := readControls(profileFor("codex"), "› Ask Codex\n  GPT-6.2-Sol extra high · ~/x\n  ← for agents"); c.Effort != "xhigh" || c.Mode != "default" {
		t.Fatalf("codex xhigh: %+v", c)
	}
	agy := "────\n? for shortcuts                                                accept-edits · Gemini 4 Neon · medium"
	if c := readControls(profileFor("antigravity"), agy); c.Mode != "acceptEdits" || c.Model != "Gemini 4 Neon" || c.Effort != "medium" {
		t.Fatalf("antigravity: %+v", c)
	}
	if c := readControls(profileFor("antigravity"), "? for shortcuts                       Gemini 4 Neon · high"); c.Mode != "default" || c.Effort != "high" {
		t.Fatalf("antigravity default: %+v", c)
	}
}

func TestSliderEffort(t *testing.T) {
	frame := "                                       ──────────▲───────────────────────────────\n                                       low     medium     high     xhigh      max"
	if got := sliderEffort(frame, []string{"low", "medium", "high", "xhigh", "max"}); got != "medium" {
		t.Fatalf("slider = %q", got)
	}
}

func TestCodexPendingQuestions(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "rollout.jsonl")
	call := `{"type":"response_item","payload":{"type":"function_call","name":"request_user_input","call_id":"c1","arguments":"{\"questions\":[{\"header\":\"Couleur\",\"id\":\"c\",\"question\":\"Quelle couleur ?\",\"options\":[{\"label\":\"Rouge\",\"description\":\"r\"},{\"label\":\"Bleu\",\"description\":\"b\"}]}]}"}}`
	if err := os.WriteFile(p, []byte(call+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	qs := codexPendingQuestions(p)
	if len(qs) != 1 || qs[0].Question != "Quelle couleur ?" || labels(qs[0].Options) != "Rouge|Bleu" || qs[0].Options[1].Hint != "b" {
		t.Fatalf("pending: %+v", qs)
	}
	out := `{"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"{}"}}`
	if err := os.WriteFile(p, []byte(call+"\n"+out+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if qs := codexPendingQuestions(p); qs != nil {
		t.Fatalf("answered question still pending: %+v", qs)
	}
}

func TestScreenAddition(t *testing.T) {
	before := "> /model\n  ⎿  Exited /model command\n────\n>\n────\n? for shortcuts"
	after := "> /model\n  ⎿  Exited /model command\n> /usage\n  Plan usage\n    5h   12%\n    week  3%\n────\n>\n────\n? for shortcuts"
	if got := screenAddition(before, after, "/usage"); got != "Plan usage\n  5h   12%\n  week  3%" {
		t.Fatalf("addition = %q", got)
	}
}

func TestClaudeLocalCommands(t *testing.T) {
	p := newClaudeParser().(*claudeParser)
	lines := []string{
		`{"type":"user","message":{"content":"<command-name>/effort</command-name>\n<command-message>effort</command-message>\n<command-args>high</command-args>"},"timestamp":"2026-12-03T10:00:00Z"}`,
		`{"type":"user","message":{"content":"<local-command-stdout>Set effort level to high (this session only)</local-command-stdout>"},"timestamp":"2026-12-03T10:00:01Z"}`,
		`{"type":"system","subtype":"local_command","content":"<command-name>/model</command-name>\n<command-args></command-args>","timestamp":"2026-12-03T10:00:02Z"}`,
		`{"type":"system","subtype":"local_command","content":"<local-command-stdout>Kept model as Opus</local-command-stdout>","timestamp":"2026-12-03T10:00:03Z"}`,
		`{"type":"user","message":{"content":"<bash-input>ls</bash-input>"},"timestamp":"2026-12-03T10:00:04Z"}`,
		`{"type":"user","message":{"content":"<bash-stdout>a.txt</bash-stdout><bash-stderr></bash-stderr>"},"timestamp":"2026-12-03T10:00:05Z"}`,
		`{"type":"system","subtype":"compact_boundary","content":"Conversation compacted","timestamp":"2026-12-03T10:00:06Z"}`,
	}
	for _, l := range lines {
		p.line([]byte(l))
	}
	b := p.blocks()
	if len(b) != 4 || b[0].Kind != "command" || b[0].Text != "/effort high" || b[0].Tool.Output != "Set effort level to high (this session only)" {
		t.Fatalf("blocks: %+v", b)
	}
	if b[1].Tool.Name != "/model" || b[1].Tool.Output != "Kept model as Opus" {
		t.Fatalf("system local command: %+v", b[1].Tool)
	}
	if b[2].Text != "! ls" || b[2].Tool.Output != "a.txt" || b[3].Kind != "compact" {
		t.Fatalf("bash and compaction: %+v %+v", b[2], b[3])
	}
}

func TestCodexPlanAndCompaction(t *testing.T) {
	p := newCodexParser()
	for _, l := range []string{
		`{"type":"event_msg","timestamp":"2026-12-03T10:00:00Z","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"plan it"}]}}}`,
		`{"type":"event_msg","timestamp":"2026-12-03T10:00:01Z","payload":{"type":"item_completed","item":{"type":"Plan","text":"1. Do it\n"}}}`,
		`{"type":"event_msg","timestamp":"2026-12-03T10:00:02Z","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"text","text":"<proposed_plan>\n1. Do it\n</proposed_plan>"}]}}}`,
		`{"type":"event_msg","timestamp":"2026-12-03T10:00:03Z","payload":{"type":"item_completed","item":{"type":"ContextCompaction","id":"x"}}}`,
	} {
		p.line([]byte(l))
	}
	b := p.blocks()
	if len(b) != 3 || b[1].Kind != "plan" || b[1].Text != "1. Do it" || b[2].Kind != "compact" {
		t.Fatalf("codex blocks: %+v", b)
	}
}

const claudeModelScrolled = `  Select model
  Your pick is the default for new sessions. For other models, use --model.
    ↑ 1 more
    2.  Opus 5.5 ✔             For complex work and everyday tasks
  ❯ 3.  Sonnet 5.5             Most efficient for simpler tasks
    ↓ 3 more
  ◐ Medium effort (default) ←/→ to adjust
  s to use this session only · Enter to save · Esc to cancel`

const claudeEffort = `  Effort
                                       Faster                             Smarter
                                       ──────────▲───────────────────────────────
                                       low     medium     high     xhigh      max
                                            The default effort for this model
  ←/→ to adjust · s to use this session only · Enter to save · Esc to cancel`

const claudeConfirm = `  Switch to Fable 5.2?
  Fable 5.2 runs on usage credits, purchased separately from your plan.
  ❯ No, keep my current model
    Set up usage credits on claude.ai
  Enter to confirm · Esc to cancel`

func TestLiveMenus(t *testing.T) {
	l := parseList(claudeModelScrolled)
	if len(l.Options) != 2 || l.Options[0].N != 2 || l.Cursor != 1 {
		t.Fatalf("scrolled list: %+v cursor %d", l.Options, l.Cursor)
	}
	if m := moreOptions(claudeModelScrolled); len(m) != 2 || m[0] != 1 || m[1] != 3 {
		t.Fatalf("more = %v", m)
	}
	efforts := profileFor("claude").Efforts
	if s := parseSlider(claudeModelScrolled, efforts); s == nil || s.Current != "medium" || len(s.Values) != 5 {
		t.Fatalf("inline slider: %+v", s)
	}
	if s := parseSlider(claudeEffort, efforts); s == nil || s.Current != "medium" {
		t.Fatalf("claude /effort slider: %+v", s)
	}
	if s := parseSlider(agyModel, profileFor("antigravity").Efforts); s == nil || s.Current != "medium" || strings.Join(s.Values, ",") != "low,medium,high,xhigh" {
		t.Fatalf("antigravity slider: %+v", s)
	}
	if s := searchField(agyModel); s == nil || *s != "" {
		t.Fatalf("search = %v", s)
	}
	if h := menuHeading(agyModel, parseList(agyModel).Options); h != "Switch Model" {
		t.Fatalf("heading = %q", h)
	}
	c := parseList(claudeConfirm)
	if labels(c.Options) != "No, keep my current model|Set up usage credits on claude.ai" || c.Cursor != 0 {
		t.Fatalf("confirm: %+v", c)
	}
	if !menuScreen.MatchString(claudeModelScrolled) || !menuLegend.MatchString(bottom(claudeConfirm, 6)) {
		t.Fatal("menu screens")
	}
	if menuLegend.MatchString("❯ \n  ⏸ manual mode on · ? for shortcuts") || menuLegend.MatchString("› Ask Codex\n  ← for agents · ? for shortcuts") {
		t.Fatal("an idle composer is not a menu")
	}
}

// Antigravity in a short terminal (85x18): one model row and the effort slider.
const agyModelShort = `────────────────────────────────────────────────────────────────────────────
>
────────────────────────────────────────────────────────────────────────────
Switch Model

  Search:  
          ────────────────────

> Gemini 4 Neon     (current)

  Effort  ◂      ●━━━━━━━━━━◉──────────○──────────○      ▸
                low      medium      high       xhigh   
            Balanced speed and reasoning quality for most tasks
  [1-1 of 6 items]

Keyboard: ↑/↓ Navigate  ←/→ Effort  enter Select  esc Go Back

                                                        auto · Gemini 4 Neon · medium`

const agyEffort = `────────────────────────────────────────────────────────────────────────────
>
────────────────────────────────────────────────────────────────────────────
Set Effort

  ◂      ●━━━━━━━━━━◉──────────○──────────○      ▸
        low      medium      high       xhigh   
    Balanced speed and reasoning quality for most tasks  (current)

Keyboard: ←/→ Effort  enter Select  esc Go Back

                                                        auto · Gemini 4 Neon · medium`

func TestShortTerminalMenus(t *testing.T) {
	l := parseList(agyModelShort)
	if len(l.Options) != 1 || !strings.HasPrefix(l.Options[0].Label, "Gemini 4 Neon") || l.Cursor != 0 {
		t.Fatalf("one-row list: %+v cursor %d", l.Options, l.Cursor)
	}
	if m := moreOptions(agyModelShort); len(m) != 2 || m[0] != 0 || m[1] != 5 {
		t.Fatalf("more = %v", m)
	}
	if h := menuHeading(agyModelShort, l.Options); h != "Switch Model" {
		t.Fatalf("heading = %q", h)
	}
	if h := menuHeading(agyEffort, parseList(agyEffort).Options); h != "Set Effort" {
		t.Fatalf("slider heading = %q", h)
	}
	if s := parseSlider(agyEffort, profileFor("antigravity").Efforts); s == nil || s.Current != "medium" {
		t.Fatalf("slider: %+v", s)
	}
	// A lone "> " row without a scroll hint is not a list.
	if l := parseList("> /model\n  ⎿  Exited /model command\n"); len(l.Options) != 0 {
		t.Fatalf("history line read as a list: %+v", l.Options)
	}
}

func TestParseTabs(t *testing.T) {
	styled := "  \x1b[1mPermissions\x1b[0m  Recently blocked  \x1b[1m\x1b[38;5;16m\x1b[48;5;153m Allow \x1b[0m  Ask   Deny   Auto mode   Workspace\n\n" +
		"  Claude Code won't ask for these.\n  ❯ Add a new rule…\n\n  ↓ to navigate · ←/→ to switch · / to search · Esc to close"
	head, tabs := parseTabs(styled)
	if head != "Permissions" || tabs == nil || strings.Join(tabs.Labels, "|") != "Recently blocked|Allow|Ask|Deny|Auto mode|Workspace" || tabs.Current != 1 {
		t.Fatalf("tabs: %q %+v", head, tabs)
	}
	plain := anyEscRe.ReplaceAllString(styled, "")
	if l := parseList(plain); len(l.Options) != 1 || l.Options[0].Label != "Add a new rule…" || l.Cursor != 0 {
		t.Fatalf("one-option menu: %+v", l)
	}
	if _, tabs := parseTabs("\x1b[48;5;4m Footer \x1b[0m  a  b  c"); tabs != nil {
		t.Fatal("no tab legend, no tabs")
	}
}
