package agentengine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Controls are the settings a running CLI shows in its footer: model,
// reasoning effort and permission mode. Loom reads them off the screen and
// changes them by driving the CLI's own keys and pickers, always for this
// session only, so the conversation needs no terminal to adjust an agent.
type Controls struct {
	Model   string   `json:"model,omitempty"`
	Effort  string   `json:"effort,omitempty"`
	Mode    string   `json:"mode,omitempty"`
	Modes   []string `json:"modes,omitempty"`
	Efforts []string `json:"efforts,omitempty"`
	Pickers []string `json:"pickers,omitempty"`
}

var (
	claudeModeRe   = regexp.MustCompile(`(?:⏸|⏵⏵|⏵)\s+(manual mode|accept edits|plan mode|auto mode|bypass permissions)\s+on`)
	claudeEffortRe = regexp.MustCompile(`\b(low|medium|high|xhigh|max)\s+·\s+/effort`)
	codexModelRe   = regexp.MustCompile(`(?m)^\s{1,3}(\S[^·\n]*?)\s+(minimal|low|medium|high|xhigh|extra high|max|ultra)\s+·\s`)
	agyFooterRe    = regexp.MustCompile(`(?m)(?:^|\s{2,})(?:(auto|plan|accept-edits)\s+·\s+)?([^·\n]*?\S)\s+·\s+(low|medium|high|xhigh|max)\s*$`)
)

var claudeModes = map[string]string{"manual mode": "default", "accept edits": "acceptEdits", "plan mode": "plan", "auto mode": "auto", "bypass permissions": "bypass"}

// readControls parses the footer of a CLI's screen. Fields it cannot see
// (a dialog covers the footer) are left empty.
func readControls(p *Profile, text string) Controls {
	tail := bottom(text, 6)
	var c Controls
	switch p.ID {
	case "claude":
		if m := claudeModeRe.FindStringSubmatch(tail); m != nil {
			c.Mode = claudeModes[m[1]]
		}
		if m := claudeEffortRe.FindStringSubmatch(tail); m != nil {
			c.Effort = m[1]
		}
	case "codex":
		if m := codexModelRe.FindStringSubmatch(bottom(text, 4)); m != nil && !strings.HasPrefix(strings.TrimSpace(m[1]), "›") {
			c.Model = strings.TrimSpace(m[1])
			c.Effort = codexEffort(m[2])
			c.Mode = "default"
			if strings.Contains(bottom(text, 3), "Plan mode") {
				c.Mode = "plan"
			}
		}
	case "antigravity":
		if m := agyFooterRe.FindStringSubmatch(bottom(text, 2)); m != nil {
			c.Model, c.Effort = strings.TrimSpace(m[2]), m[3]
			c.Mode = map[string]string{"auto": "auto", "plan": "plan", "accept-edits": "acceptEdits", "": "default"}[m[1]]
		}
	case "opencode":
		c = readOpenCodeControls(text)
	case "pi":
		c = readPiControls(text)
	}
	return c
}

func codexEffort(s string) string {
	if s == "extra high" {
		return "xhigh"
	}
	return s
}

// modesOf lists the permission modes Shift+Tab cycles through.
func modesOf(p *Profile, launch LaunchOptions) []string {
	switch p.ID {
	case "claude":
		m := []string{"default", "acceptEdits", "plan", "auto"}
		if launch.ClaudeMode != "auto" && launch.ClaudeMode != "default" && launch.ClaudeMode != "normal" {
			m = append(m, "bypass")
		}
		return m
	case "codex":
		return []string{"default", "plan"}
	case "antigravity":
		return []string{"default", "acceptEdits", "plan", "auto"}
	}
	return nil
}

// noteControls refreshes Session.Controls from a frame, at most every two
// seconds, and publishes a change.
func (rs *runtimeSession) noteControls(p *Profile, text string) {
	if !p.hasControls() {
		return
	}
	rs.mu.Lock()
	if time.Since(rs.controlsAt) < 2*time.Second || (len(p.NativePickers) > 0 && rs.dialog != "") {
		rs.mu.Unlock()
		return
	}
	rs.controlsAt = time.Now()
	cur := Controls{}
	if rs.s.Controls != nil {
		cur = *rs.s.Controls
	}
	launch := rs.s.Launch
	rs.mu.Unlock()
	got := readControls(p, text)
	next := cur
	if got.Mode != "" {
		next.Mode = got.Mode
	}
	if got.Effort != "" {
		next.Effort = got.Effort
	}
	if got.Model != "" {
		next.Model = got.Model
		if len(p.NativePickers) > 0 {
			next.Effort = got.Effort // A new model can have no thinking control.
		}
	}
	next.Modes = modesOf(p, launch)
	next.Efforts = p.Efforts
	if len(p.NativePickers) > 0 && next.Model != "" {
		next.Pickers = []string{"model"}
		if _, ok := p.NativePickers["effort"]; ok && next.Effort != "" {
			next.Pickers = append(next.Pickers, "effort")
		}
		if _, ok := p.NativePickers["mode"]; ok {
			next.Pickers = append(next.Pickers, "mode")
		}
	} else if len(p.NativePickers) > 0 {
		next.Pickers = []string{"model"}
	}
	if next.Mode == cur.Mode && next.Effort == cur.Effort && next.Model == cur.Model && slices.Equal(next.Modes, cur.Modes) && slices.Equal(next.Pickers, cur.Pickers) {
		return
	}
	rs.mu.Lock()
	rs.s.Controls = &next
	if next.Model != "" && p.ID != "claude" && (rs.s.DisplayModel == nil || rs.s.DisplayModel.Model != next.Model) {
		rs.s.DisplayModel = &DisplayModel{Model: next.Model, Source: "screen"}
	}
	rs.mu.Unlock()
	rs.e.publishUpdate(rs)
}

func (p *Profile) hasControls() bool {
	return len(p.NativePickers) > 0 || p.ID == "claude" || p.ID == "codex" || p.ID == "antigravity"
}

// ControlsRequest changes one or more settings of a running CLI.
type ControlsRequest struct {
	Mode   string `json:"mode"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
	Picker string `json:"picker"`
}

// SetControls applies a change by driving the CLI, then reads the footer
// back. The CLI must be waiting at its prompt.
func (e *Engine) SetControls(id string, req ControlsRequest) (*Controls, error) {
	rs := e.get(id)
	if rs == nil {
		return nil, errNotFound
	}
	s := rs.snapshot()
	p := profileFor(s.Mode)
	if p == nil || s.PID == nil || !p.hasControls() {
		return nil, &apiError{400, "INVALID_INPUT", "this session's settings are changed in its terminal"}
	}
	if !rs.driveMu.TryLock() {
		return nil, &apiError{409, "CONFLICT", "Loom is already answering this session"}
	}
	defer rs.driveMu.Unlock()
	rs.mu.Lock()
	busy := rs.dialog != ""
	working := rs.working
	rs.mu.Unlock()
	if busy {
		return nil, &apiError{409, "CONFLICT", "Answer the request on screen first"}
	}
	if (req.Model != "" || req.Effort != "" || req.Picker != "" || (len(p.NativePickers) > 0 && req.Mode != "")) && working {
		return nil, &apiError{409, "CONFLICT", "Wait for the end of the turn to change the model"}
	}
	if req.Picker != "" {
		if req.Model != "" || req.Effort != "" || req.Mode != "" {
			return nil, &apiError{400, "INVALID_INPUT", "Open a picker or select a value"}
		}
		if _, err := rs.nativePicker(p, req.Picker); err != nil {
			return nil, err
		}
		return s.Controls, nil
	}
	if len(p.NativePickers) > 0 {
		for _, change := range []struct{ field, value string }{{"mode", req.Mode}, {"model", req.Model}, {"effort", req.Effort}} {
			if change.value != "" {
				if err := rs.applyNativeControl(p, change.field, change.value); err != nil {
					rs.keys("Escape")
					return nil, err
				}
			}
		}
	} else if err := rs.setClassicControls(p, req); err != nil {
		return nil, err
	}
	time.Sleep(300 * time.Millisecond)
	rs.mu.Lock()
	rs.controlsAt = time.Time{}
	rs.mu.Unlock()
	frame := rs.frame()
	if p.ID == "opencode" {
		if styled, err := rs.tmux().captureStyled(s.MuxName); err == nil {
			frame = styled
		}
	}
	rs.noteControls(p, frame)
	return rs.snapshot().Controls, nil
}

func (rs *runtimeSession) setClassicControls(p *Profile, req ControlsRequest) error {
	if req.Mode != "" {
		if err := rs.cycleMode(p, req.Mode); err != nil {
			return err
		}
	}
	if req.Model != "" || req.Effort != "" {
		var err error
		switch p.ID {
		case "claude":
			err = rs.claudeModel(p, req.Model, req.Effort)
		case "codex":
			err = rs.codexModel(p, req.Model, req.Effort)
		case "antigravity":
			err = rs.agyModel(p, req.Model, req.Effort)
		}
		if err != nil {
			rs.keys("Escape")
			return err
		}
	}
	return nil
}

// cycleMode presses Shift+Tab until the footer shows the wanted mode.
func (rs *runtimeSession) cycleMode(p *Profile, want string) error {
	for i := 0; i < 7; i++ {
		f := rs.frame()
		if readControls(p, f).Mode == want {
			return nil
		}
		rs.keys("BTab")
		time.Sleep(450 * time.Millisecond)
	}
	if readControls(p, rs.frame()).Mode == want {
		return nil
	}
	return &apiError{422, "OPERATION_FAILED", "This mode is not available in this session"}
}

// openPicker types a / command and waits for its list.
func (rs *runtimeSession) openPicker(cmd string, ready func(string) bool) (string, error) {
	rs.typeText(cmd)
	time.Sleep(150 * time.Millisecond)
	rs.keys("Enter")
	f, ok := rs.waitFrame(4*time.Second, ready)
	if !ok {
		return "", &apiError{422, "OPERATION_FAILED", "The CLI did not open " + cmd}
	}
	return f, nil
}

// findOption returns the index of the option whose label names want
// ("sonnet", "claude-sonnet-5-5", "Sonnet 5.5"…).
func findOption(opts []ApprovalOption, want string) int {
	w := normLabel(want)
	if w == "" {
		return -1
	}
	best, bestLen := -1, 0
	for i, o := range opts {
		l := normLabel(o.Label)
		if l == w {
			return i
		}
		if l != "" && (strings.Contains(l, w) || strings.Contains(w, l)) && len(l) > bestLen {
			best, bestLen = i, len(l)
		}
	}
	return best
}

func normLabel(s string) string {
	s = strings.ToLower(s)
	for _, cut := range []string{"(current)", "(default)", "(recommended)", "✔", "claude-", "claude "} {
		s = strings.ReplaceAll(s, cut, "")
	}
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func effortIndex(efforts []string, e string) int {
	for i, x := range efforts {
		if x == e {
			return i
		}
	}
	return -1
}

// claudeModel: /model then "s" keeps the choice to this session; /effort
// moves its slider with ←/→ then "s".
func (rs *runtimeSession) claudeModel(p *Profile, model, effort string) error {
	if model != "" {
		if _, err := rs.openPicker("/model", func(f string) bool {
			return strings.Contains(f, "Select model") && len(parseList(bottom(f, 30)).Options) > 0
		}); err != nil {
			return err
		}
		if !rs.moveToLabel(model) {
			return &apiError{400, "INVALID_INPUT", "Unknown model: " + model}
		}
		rs.keys("s")
		rs.waitFrame(2*time.Second, func(f string) bool { return !strings.Contains(f, "Select model") })
	}
	if effort != "" {
		cur := readControls(p, rs.frame()).Effort
		f, err := rs.openPicker("/effort", func(f string) bool { return strings.Contains(f, "←/→ to adjust") })
		if err != nil {
			return err
		}
		from, to := effortIndex(p.Efforts, cur), effortIndex(p.Efforts, effort)
		if to < 0 {
			return &apiError{400, "INVALID_INPUT", "Unknown effort: " + effort}
		}
		if from < 0 {
			from = effortIndex(p.Efforts, sliderEffort(f, p.Efforts))
		}
		if from < 0 {
			from = 0
			for i := 0; i < len(p.Efforts); i++ {
				rs.keys("Left")
			}
		}
		for ; from < to; from++ {
			rs.keys("Right")
		}
		for ; from > to; from-- {
			rs.keys("Left")
		}
		rs.keys("s")
		rs.waitFrame(2*time.Second, func(f string) bool { return !strings.Contains(f, "←/→ to adjust") })
	}
	return nil
}

// sliderEffort reads the level under the ▲ of Claude's effort slider.
func sliderEffort(frame string, efforts []string) string {
	lines := strings.Split(frame, "\n")
	for i := 0; i+1 < len(lines); i++ {
		col := strings.Index(lines[i], "▲")
		if col < 0 {
			continue
		}
		mark := len([]rune(lines[i][:col]))
		labels := []rune(lines[i+1])
		best, dist := "", 1<<30
		for _, e := range efforts {
			j := strings.Index(string(labels), e)
			for j >= 0 {
				c := len([]rune(string(labels)[:j])) + len(e)/2
				if d := abs(c - mark); d < dist {
					best, dist = e, d
				}
				k := strings.Index(string(labels)[j+1:], e)
				if k < 0 {
					break
				}
				j += 1 + k
			}
		}
		return best
	}
	return ""
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

var codexEffortLabels = map[string]string{"low": "Low", "medium": "Medium", "high": "High", "xhigh": "Extra high", "max": "Max", "ultra": "Ultra", "minimal": "Minimal"}

// codexModel: /model lists models (Enter opens its reasoning levels), then
// "s" applies the level to this session.
func (rs *runtimeSession) codexModel(p *Profile, model, effort string) error {
	keep := effort == ""
	if keep {
		// A new model keeps the session's reasoning level when it has it.
		effort = readControls(p, rs.frame()).Effort
	}
	if _, err := rs.openPicker("/model", func(f string) bool {
		return strings.Contains(f, "Select Model") && len(parseList(bottom(f, 30)).Options) > 0
	}); err != nil {
		return err
	}
	if model != "" && !rs.moveToLabel(model) {
		return &apiError{400, "INVALID_INPUT", "Unknown model: " + model}
	}
	l := parseList(bottom(rs.frame(), 30))
	if l.Cursor < 0 {
		return errMoveFailed
	}
	rs.keys("Enter")
	f, ok := rs.waitFrame(3*time.Second, func(f string) bool { return strings.Contains(f, "Select Reasoning Level") })
	if !ok {
		// A model without reasoning levels is applied at once.
		return nil
	}
	l = parseList(bottom(f, 30))
	j := l.Cursor
	if effort != "" {
		j = findOption(l.Options, codexEffortLabels[effort])
		if j < 0 && !keep && (effort == "max" || effort == "ultra") {
			if k := findOption(l.Options, "More reasoning"); k >= 0 && rs.moveTo(l.Options[k].N) {
				rs.keys("Enter")
				if f, ok = rs.waitFrame(3*time.Second, func(f string) bool { return strings.Contains(f, "Advanced Reasoning") }); ok {
					l = parseList(bottom(f, 30))
					j = findOption(l.Options, codexEffortLabels[effort])
				}
			}
		}
		if j < 0 && keep {
			j = l.Cursor
		} else if j < 0 {
			return &apiError{400, "INVALID_INPUT", "Unknown effort: " + effort}
		}
	}
	if j < 0 || !rs.moveTo(l.Options[j].N) {
		return errMoveFailed
	}
	rs.keys("s")
	rs.waitFrame(2*time.Second, func(f string) bool { return !strings.Contains(f, "Reasoning") || strings.Contains(f, "Model changed") })
	return nil
}

// agyModel: /model is a list with a cursor and an effort slider (←/→).
// Antigravity saves the pick as its default for every session: Loom puts
// the previous default back once the session runs the new model.
func (rs *runtimeSession) agyModel(p *Profile, model, effort string) error {
	restore := keepAgyDefault()
	defer restore()
	cur := readControls(p, rs.frame()).Effort
	if _, err := rs.openPicker("/model", func(f string) bool { return strings.Contains(f, "Switch Model") }); err != nil {
		return err
	}
	if model != "" && !rs.moveToLabel(model) {
		return &apiError{400, "INVALID_INPUT", "Unknown model: " + model}
	}
	if effort != "" {
		from, to := effortIndex(p.Efforts, cur), effortIndex(p.Efforts, effort)
		if to < 0 {
			return &apiError{400, "INVALID_INPUT", "Unknown effort: " + effort}
		}
		if from < 0 {
			from = 0
			for i := 0; i < len(p.Efforts); i++ {
				rs.keys("Left")
			}
		}
		for ; from < to; from++ {
			rs.keys("Right")
		}
		for ; from > to; from-- {
			rs.keys("Left")
		}
	}
	rs.keys("Enter")
	rs.waitFrame(2*time.Second, func(f string) bool { return !strings.Contains(f, "Switch Model") })
	return nil
}

// keepAgyDefault snapshots the "model" of Antigravity's settings and returns
// a function that writes it back if the CLI changed it.
func keepAgyDefault() func() {
	path := filepath.Join(antigravityDir(), "settings.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return func() {}
	}
	var before map[string]json.RawMessage
	if json.Unmarshal(raw, &before) != nil || before["model"] == nil {
		return func() {}
	}
	return func() {
		time.Sleep(400 * time.Millisecond)
		now, err := os.ReadFile(path)
		if err != nil {
			return
		}
		var after map[string]json.RawMessage
		if json.Unmarshal(now, &after) != nil || string(after["model"]) == string(before["model"]) {
			return
		}
		after["model"] = before["model"]
		out, err := json.MarshalIndent(after, "", "  ")
		if err != nil {
			return
		}
		st, _ := os.Stat(path)
		mode := os.FileMode(0o644)
		if st != nil {
			mode = st.Mode().Perm()
		}
		_ = os.WriteFile(path, append(out, '\n'), mode)
	}
}

// ---------- model lists ----------

type modelList struct {
	at   time.Time
	list []ApprovalOption
}

var modelLists sync.Map // cli id → modelList

// ModelOptions lists the models a CLI offers, read from its own /model
// picker (opened then closed) and kept for six hours.
func (e *Engine) ModelOptions(id string) ([]ApprovalOption, error) {
	rs := e.get(id)
	if rs == nil {
		return nil, errNotFound
	}
	s := rs.snapshot()
	p := profileFor(s.Mode)
	if p == nil || !p.hasControls() {
		return nil, nil
	}
	if v, ok := modelLists.Load(p.ID); ok && len(p.NativePickers) == 0 && time.Since(v.(modelList).at) < 6*time.Hour {
		return v.(modelList).list, nil
	}
	if s.PID == nil {
		return nil, nil
	}
	if !rs.driveMu.TryLock() {
		return nil, &apiError{409, "CONFLICT", "Loom is already answering this session"}
	}
	defer rs.driveMu.Unlock()
	rs.mu.Lock()
	busy := rs.dialog != "" || rs.working
	rs.mu.Unlock()
	if busy {
		return nil, &apiError{409, "CONFLICT", "The session is busy"}
	}
	if len(p.NativePickers) > 0 {
		f, err := rs.nativePicker(p, "model")
		if err != nil {
			return nil, err
		}
		rs.keys("Escape")
		return p.parseScreenList(f).Options, nil
	}
	title := map[string]string{"claude": "Select model", "codex": "Select Model", "antigravity": "Switch Model"}[p.ID]
	if _, err := rs.openPicker("/model", func(f string) bool { return strings.Contains(f, title) && len(parseList(bottom(f, 40)).Options) > 0 }); err != nil {
		rs.keys("Escape")
		return nil, err
	}
	list := rs.wholeList()
	rs.keys("Escape")
	var out []ApprovalOption
	for _, o := range list {
		o.Label = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(o.Label), "✔"), "(current)"))
		o.Hint = strings.TrimSpace(strings.TrimPrefix(o.Hint, "(current)"))
		if o.Label == "" || strings.HasPrefix(o.Label, "Default") {
			continue
		}
		o.Checked, o.Multi, o.Text = false, false, false
		out = append(out, o)
	}
	if len(out) > 0 {
		modelLists.Store(p.ID, modelList{at: time.Now(), list: out})
	}
	return out, nil
}
