package agentengine

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// A list of choices a CLI draws while it waits: numbered (Claude, Codex,
// Antigravity questions) or a plain list with a cursor (Antigravity menus).
// Loom shows it as a card in the conversation and answers it with the keys
// the CLI expects, so the terminal is never needed to unblock an agent.

type screenList struct {
	Options  []ApprovalOption
	Cursor   int // index of the highlighted option, -1 when unknown
	Numbered bool
}

// cursorMark matches the highlight a CLI puts before the selected line.
var cursorMark = regexp.MustCompile(`^\s*(?:[│┃]\s*)?(❯|›|>|▶|→)\s`)

// textOption is a choice that takes the user's own words.
var textOption = regexp.MustCompile(`(?i)^(?:\[[ ✔x]\]\s*)?(?:type something\.?|tell \S+ what to change|write-in\W*|none of the above|other|something else)$`)

// checkBox is the [ ] / [✔] of a multiple-choice option.
var checkBox = regexp.MustCompile(`^\[([ ✔x✓])\]\s*`)

// navHint is the key legend of a cursor list (no digits to type).
var navHint = regexp.MustCompile(`↑/↓|(?i)\bNavigate\b|\bEnter to (?:confirm|select|continue)\b`)

// sessionScopeHint: the picker can apply a choice to this session only.
var sessionScopeHint = regexp.MustCompile(`(?i)\bs (?:to use this session only|session)\b`)

// parseList reads the choices of the dialog in frame.
func parseList(frame string) screenList {
	if l := parseNumbered(frame); len(l.Options) > 0 {
		return l
	}
	if navHint.MatchString(frame) {
		return parseCursorList(frame)
	}
	return screenList{Cursor: -1}
}

func optionLine(line string) (n int, label string, cursor bool) {
	l := strings.TrimSpace(strings.Trim(line, "│┃ "))
	if m := cursorMark.FindStringSubmatch(" " + l); m != nil {
		cursor = true
	}
	l = strings.TrimSpace(strings.TrimLeft(l, "❯›>▶"))
	if len(l) > 3 && l[0] >= '1' && l[0] <= '9' {
		i := 1
		if l[1] >= '0' && l[1] <= '9' {
			i = 2
		}
		if len(l) > i+1 && (l[i] == '.' || l[i] == ')') && l[i+1] == ' ' {
			for _, c := range l[:i] {
				n = n*10 + int(c-'0')
			}
			return n, strings.TrimSpace(l[i+2:]), cursor
		}
	}
	return 0, "", false
}

func makeOption(n int, label string) ApprovalOption {
	o := ApprovalOption{N: n}
	if m := checkBox.FindStringSubmatch(label); m != nil {
		o.Checked = m[1] != " "
		o.Multi = true
		label = strings.TrimSpace(label[len(m[0]):])
	}
	title, hint := splitOption(label)
	o.Label, o.Hint = clip(title, 120), clip(hint, 240)
	o.Text = textOption.MatchString(o.Label)
	return o
}

// parseNumbered reads the last run of numbered options (1. … 2. …).
func parseNumbered(frame string) screenList {
	var best screenList
	run := screenList{Cursor: -1, Numbered: true}
	gap := 0
	commit := func() {
		if len(run.Options) >= 2 && len(run.Options) <= 12 {
			best = run
		}
		run = screenList{Cursor: -1, Numbered: true}
		gap = 0
	}
	scrolled := false
	for _, line := range strings.Split(frame, "\n") {
		if moreAbove.MatchString(line) {
			scrolled = true
		}
		n, label, cur := optionLine(line)
		switch {
		case n > 1 && len(run.Options) == 0 && scrolled:
			// A list scrolled by the CLI starts below 1 ("↑ 2 more").
			if cur {
				run.Cursor = 0
			}
			run.Options = []ApprovalOption{makeOption(n, label)}
			gap = 0
		case n > 0 && len(run.Options) > 0 && n == run.Options[len(run.Options)-1].N+1:
			if cur {
				run.Cursor = len(run.Options)
			}
			run.Options = append(run.Options, makeOption(n, label))
			gap = 0
		case n == 1:
			commit()
			if cur {
				run.Cursor = 0
			}
			run.Options = []ApprovalOption{makeOption(1, label)}
		default:
			l := strings.TrimSpace(strings.Trim(line, "│┃ "))
			indent := len(line) - len(strings.TrimLeft(line, " "))
			if len(run.Options) > 0 && l != "" && gap == 0 && indent >= 5 && !startsOption(l) {
				// Description printed under the option (Claude) or wrapped
				// from its second column (Codex).
				last := &run.Options[len(run.Options)-1]
				if last.Hint == "" && !strings.EqualFold(l, last.Label) {
					last.Hint = clip(l, 240)
				} else if last.Hint != "" && !strings.EqualFold(l, last.Label) {
					last.Hint = clip(last.Hint+" "+l, 240)
				}
				continue
			}
			if len(run.Options) > 0 {
				gap++
				if gap > 3 {
					commit()
				}
			}
		}
	}
	commit()
	return best
}

// parseCursorList reads a list without numbers: consecutive lines at the
// same indent, one of them highlighted with a cursor.
func parseCursorList(frame string) screenList {
	lines := strings.Split(frame, "\n")
	at := -1
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimRight(lines[i], " ")
		if cursorMark.MatchString(l) && len(strings.TrimSpace(l)) > 2 {
			at = i
			break
		}
	}
	if at < 0 {
		return screenList{Cursor: -1}
	}
	// Options line up with the text of the highlighted one.
	curLine := strings.TrimRight(lines[at], " ")
	loc := cursorMark.FindStringIndex(curLine)
	col := len([]rune(curLine[:loc[1]]))
	piPicker := piSelectKeys.MatchString(frame)
	item := func(l string) (string, bool) {
		raw := strings.TrimRight(l, " ")
		if raw == "" {
			return "", false
		}
		if m := cursorMark.FindStringIndex(raw); m != nil {
			return strings.TrimSpace(raw[m[1]:]), true
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " "))
		t := strings.TrimSpace(raw)
		if (indent != col && !(piPicker && indent == col+2)) || strings.HasPrefix(t, "─") || menuLegend.MatchString(t) || piSelectKeys.MatchString(t) || strings.HasPrefix(t, "Effort") {
			return "", false
		}
		return t, true
	}
	start, end := at, at
	for start > 0 {
		if _, ok := item(lines[start-1]); !ok {
			break
		}
		start--
	}
	for end < len(lines)-1 {
		if _, ok := item(lines[end+1]); !ok {
			break
		}
		end++
	}
	out := screenList{Cursor: at - start}
	for i := start; i <= end; i++ {
		label, _ := item(lines[i])
		if piPicker {
			label = strings.TrimSpace(strings.TrimPrefix(label, "✓ "))
		}
		out.Options = append(out.Options, makeOption(i-start+1, label))
	}
	// A list scrolled down to one visible row (a short terminal) still
	// counts when the screen says more are hidden.
	min := 2
	if moreOptions(frame) != nil || navLegend.MatchString(bottom(frame, 6)) || piSelectKeys.MatchString(frame) || piStructuredMenu.MatchString(frame) {
		min = 1
	}
	if len(out.Options) < min || len(out.Options) > 30 {
		return screenList{Cursor: -1}
	}
	return out
}

// parseDialogOptions keeps the older name used by hooks and tests.
func parseDialogOptions(frame string) []ApprovalOption { return parseList(frame).Options }

// ---------- driving the CLI ----------

// frame reads the pane's visible text.
func (rs *runtimeSession) frame() string {
	rs.mu.Lock()
	name := rs.s.MuxName
	rs.mu.Unlock()
	text, _ := rs.tmux().captureText(name)
	return text
}

func (rs *runtimeSession) keys(k ...string) {
	rs.mu.Lock()
	name := rs.s.MuxName
	rs.mu.Unlock()
	for _, key := range k {
		_ = rs.tmux().sendKeys(name, key)
		time.Sleep(70 * time.Millisecond)
	}
}

func (rs *runtimeSession) typeText(s string) {
	rs.mu.Lock()
	name := rs.s.MuxName
	rs.mu.Unlock()
	_ = rs.tmux().sendLiteral(name, s)
	time.Sleep(enterDelay(s))
}

// waitFrame polls the pane until ok accepts it or the timeout passes.
func (rs *runtimeSession) waitFrame(timeout time.Duration, ok func(string) bool) (string, bool) {
	deadline := time.Now().Add(timeout)
	for {
		f := rs.frame()
		if ok(f) {
			return f, true
		}
		if time.Now().After(deadline) {
			return f, false
		}
		time.Sleep(120 * time.Millisecond)
	}
}

// moveTo puts the cursor of the list on screen onto the option numbered n
// (its position in a list without numbers). A long list scrolls as the
// cursor moves, so the screen is read again after each key.
func (rs *runtimeSession) moveTo(n int) bool {
	return rs.moveToScreenOption(profileFor(rs.snapshot().Mode), n)
}

func (rs *runtimeSession) moveToScreenOption(p *Profile, n int) bool {
	for step := 0; step < 60; step++ {
		l := p.parseScreenList(bottom(rs.pickerFrame(p), 40))
		if l.Cursor < 0 || l.Cursor >= len(l.Options) {
			return false
		}
		cur := l.Options[l.Cursor].N
		if cur == n {
			return true
		}
		if cur < n {
			rs.keys("Down")
		} else {
			rs.keys("Up")
		}
		time.Sleep(60 * time.Millisecond)
	}
	return false
}

// moveToLabel moves the cursor onto the option named want, scrolling through
// a list longer than the terminal shows.
func (rs *runtimeSession) moveToLabel(want string) bool {
	dir := "Down"
	for step := 0; step < 80; step++ {
		f := bottom(rs.frame(), 40)
		l := parseList(f)
		if l.Cursor < 0 || l.Cursor >= len(l.Options) {
			return false
		}
		i := findOption(l.Options, want)
		if i == l.Cursor {
			return true
		}
		key := dir
		switch {
		case i > l.Cursor:
			key = "Down"
		case i >= 0:
			key = "Up"
		case l.Cursor == len(l.Options)-1 && dir == "Down" && noneBelow(f):
			dir, key = "Up", "Up"
		}
		rs.keys(key)
		time.Sleep(60 * time.Millisecond)
	}
	return false
}

func noneBelow(f string) bool {
	m := moreOptions(f)
	return m == nil || m[1] == 0
}

// wholeList reads every option of the list on screen, scrolling down
// through the rows a short terminal hides. The cursor is left where the
// scroll ended: the caller closes the list.
func (rs *runtimeSession) wholeList() []ApprovalOption {
	var out []ApprovalOption
	seen := map[string]bool{}
	for step := 0; step < 40; step++ {
		f := bottom(rs.frame(), 40)
		l := parseList(f)
		for _, o := range l.Options {
			if !seen[o.Label] {
				seen[o.Label] = true
				o.N = len(out) + 1
				out = append(out, o)
			}
		}
		if noneBelow(f) || l.Cursor < 0 {
			break
		}
		for i := l.Cursor; i < len(l.Options); i++ {
			rs.keys("Down")
		}
		time.Sleep(80 * time.Millisecond)
	}
	return out
}

// pick chooses option n (1-based) of the list on screen. scope "session"
// applies it to this session only when the picker offers it; text is typed
// into an option that takes the user's own words.
func (rs *runtimeSession) pick(p *Profile, n int, scope, text string) error {
	frame := bottom(rs.pickerFrame(p), 40)
	l := p.parseScreenList(frame)
	var opt *ApprovalOption
	for i := range l.Options {
		if l.Options[i].N == n {
			opt = &l.Options[i]
		}
	}
	if opt == nil {
		return &apiError{409, "CONFLICT", "The dialog is no longer on screen"}
	}
	if p.ID == "opencode" && openCodePermission.MatchString(anyEscRe.ReplaceAllString(frame, "")) {
		if text != "" || l.Cursor < 0 {
			return errMoveFailed
		}
		for i := l.Cursor; i < n-1; i++ {
			rs.keys("Right")
		}
		for i := l.Cursor; i > n-1; i-- {
			rs.keys("Left")
		}
		if current := openCodePermissionList(rs.pickerFrame(p)); current.Cursor != n-1 {
			return errMoveFailed
		}
		rs.keys("Enter")
		return nil
	}
	digit := p.DigitAnswers && l.Numbered && n <= 9
	switch {
	case text != "" && p.ID == "codex":
		// Codex: notes are added to the highlighted option with Tab.
		if !rs.moveTo(n) {
			return errMoveFailed
		}
		rs.keys("Tab")
		rs.typeText(oneLine(text))
		rs.keys("Enter")
	case text != "":
		if digit {
			rs.keys(itoa(n))
		} else if rs.moveTo(n) {
			rs.keys("Enter")
		} else {
			return errMoveFailed
		}
		time.Sleep(250 * time.Millisecond)
		rs.typeText(oneLine(text))
		rs.keys("Enter")
	case scope == "session" && sessionScopeHint.MatchString(frame):
		if !rs.moveTo(n) {
			return errMoveFailed
		}
		rs.keys("s")
	case opt.Multi:
		rs.keys(itoa(n))
	case digit:
		rs.keys(itoa(n))
	default:
		if !rs.moveTo(n) {
			return errMoveFailed
		}
		rs.keys("Enter")
	}
	return nil
}

var errMoveFailed = &apiError{409, "CONFLICT", "Could not reach that option on screen"}

func oneLine(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " "))
}

// QuestionAnswer is the answer to one question of a multi-part request:
// chosen options (1-based) and/or the user's own words.
type QuestionAnswer struct {
	Options []int  `json:"options,omitempty"`
	Text    string `json:"text,omitempty"`
}

// answerQuestions walks a multi-part question (Claude AskUserQuestion,
// Codex request_user_input) and submits every answer.
func (rs *runtimeSession) answerQuestions(p *Profile, it *Approval, answers []QuestionAnswer) error {
	if len(answers) == 0 || len(answers) > len(it.Questions) {
		return &apiError{400, "INVALID_INPUT", "one answer per question is expected"}
	}
	for qi, a := range answers {
		q := it.Questions[qi]
		if _, ok := rs.waitFrame(2*time.Second, func(f string) bool { return len(parseList(bottom(f, 40)).Options) > 0 }); !ok {
			return &apiError{409, "CONFLICT", "The question is no longer on screen"}
		}
		// Options as the CLI numbers them: the question's own, then the
		// free-text entry the CLI adds.
		other := len(q.Options) + 1
		if a.Text != "" {
			if err := rs.pick(p, other, "", a.Text); err != nil {
				return err
			}
		} else if q.Multi {
			for _, n := range a.Options {
				if n >= 1 && n <= len(q.Options) {
					rs.keys(itoa(n))
				}
			}
			rs.keys("Right")
		} else {
			if len(a.Options) != 1 || a.Options[0] < 1 || a.Options[0] > len(q.Options) {
				return &apiError{400, "INVALID_INPUT", "pick one option"}
			}
			if err := rs.pick(p, a.Options[0], "", ""); err != nil {
				return err
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	// Claude ends a multi-part question on a review screen.
	if f, ok := rs.waitFrame(900*time.Millisecond, func(f string) bool { return strings.Contains(f, "Submit answers") }); ok {
		l := parseList(bottom(f, 30))
		for _, o := range l.Options {
			if strings.HasPrefix(o.Label, "Submit") {
				rs.keys(itoa(o.N))
				break
			}
		}
	}
	return nil
}

// Slider is a setting a menu changes with ←/→ (Claude and Antigravity
// reasoning effort).
type Slider struct {
	Label   string   `json:"label"`
	Values  []string `json:"values"`
	Current string   `json:"current"`
}

var (
	effortWords   = []string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra"}
	claudeInline  = regexp.MustCompile(`(?i)[◐○●◑◒◓◔◕]\s+(minimal|low|medium|high|extra high|xhigh|max)\s+effort.*←/→`)
	sliderMarkers = "▲◉"
)

// parseSlider reads a ←/→ setting: Claude's "◐ Medium effort ←/→ to
// adjust", or a row of levels under a marker (▲ Claude /effort, ◉
// Antigravity /model).
func parseSlider(frame string, efforts []string) *Slider {
	if !strings.Contains(frame, "←/→") && !strings.Contains(frame, "◂") {
		return nil
	}
	if m := claudeInline.FindStringSubmatch(frame); m != nil {
		cur := strings.ToLower(m[1])
		if cur == "extra high" {
			cur = "xhigh"
		}
		return &Slider{Label: "effort", Values: efforts, Current: cur}
	}
	lines := strings.Split(frame, "\n")
	for i := 1; i < len(lines); i++ {
		var vals []string
		for _, w := range strings.Fields(lines[i]) {
			for _, e := range effortWords {
				if w == e {
					vals = append(vals, w)
				}
			}
		}
		if len(vals) < 3 || len(vals) != len(strings.Fields(lines[i])) {
			continue
		}
		for j := i - 1; j >= 0 && j >= i-2; j-- {
			if strings.ContainsAny(lines[j], sliderMarkers) {
				cur := markerValue(lines[j], lines[i], vals)
				return &Slider{Label: "effort", Values: vals, Current: cur}
			}
		}
	}
	return nil
}

// markerValue returns the level whose label sits under the marker.
func markerValue(markLine, labelLine string, vals []string) string {
	mr := []rune(markLine)
	col := -1
	for i, r := range mr {
		if strings.ContainsRune(sliderMarkers, r) {
			col = i
			break
		}
	}
	if col < 0 {
		return ""
	}
	lr := string([]rune(labelLine))
	best, dist := "", 1<<30
	from := 0
	for _, v := range vals {
		j := strings.Index(lr[from:], v)
		if j < 0 {
			continue
		}
		start := len([]rune(lr[:from+j]))
		center := start + len([]rune(v))/2
		if d := abs(center - col); d < dist {
			best, dist = v, d
		}
		from += j + len(v)
	}
	return best
}

// searchField returns the text typed in a menu's search box, when it has one.
var searchRe = regexp.MustCompile(`(?m)^[ \t]*Search:[ \t]*(.*)$`)

func searchField(frame string) *string {
	m := searchRe.FindStringSubmatch(frame)
	if m == nil {
		return nil
	}
	v := strings.TrimSpace(m[1])
	return &v
}

var (
	moreAbove = regexp.MustCompile(`^\s*[↑▲]\s*(\d+) more`)
	moreBelow = regexp.MustCompile(`^\s*[↓▼]\s*(\d+) more`)
	// A menu that tells how to move its cursor.
	navLegend = regexp.MustCompile(`(?i)↑/↓|↓ to navigate|↑ to navigate|\bNavigate\b`)
	// Antigravity: "[1-1 of 6 items]".
	itemRange = regexp.MustCompile(`\[(\d+)-(\d+) of (\d+) items?\]`)
)

// moreOptions counts the options a scrolled list hides above and below.
func moreOptions(frame string) []int {
	up, down := 0, 0
	for _, l := range strings.Split(frame, "\n") {
		if m := moreAbove.FindStringSubmatch(l); m != nil {
			up, _ = strconv.Atoi(m[1])
		}
		if m := moreBelow.FindStringSubmatch(l); m != nil {
			down, _ = strconv.Atoi(m[1])
		}
		if m := itemRange.FindStringSubmatch(l); m != nil {
			from, _ := strconv.Atoi(m[1])
			to, _ := strconv.Atoi(m[2])
			all, _ := strconv.Atoi(m[3])
			if from >= 1 && to >= from && all >= to {
				up, down = from-1, all-to
			}
		}
	}
	if up == 0 && down == 0 {
		return nil
	}
	return []int{up, down}
}

// menuHeading names a menu without numbers: the nearest short line above its
// options ("Switch Model") or, with none, above its slider ("Set Effort"),
// past the search box and rules.
func menuHeading(frame string, opts []ApprovalOption) string {
	lines := strings.Split(frame, "\n")
	at := -1
	for i, l := range lines {
		if (len(opts) > 0 && strings.Contains(l, opts[0].Label)) || (len(opts) == 0 && strings.Contains(l, "◂")) {
			at = i
			break
		}
	}
	for j := at - 1; at > 0 && j >= 0 && j >= at-6; j-- {
		l := strings.TrimSpace(strings.Trim(lines[j], "│┃ "))
		if l == "" || strings.HasPrefix(l, "Search:") || strings.Trim(l, "─━ ") == "" {
			continue
		}
		if len([]rune(l)) <= 60 {
			return clip(l, 160)
		}
		return ""
	}
	return ""
}

// ---------- tabs ----------

// Tabs are the pages of a menu switched with ←/→ (Claude's /permissions:
// Recently blocked, Allow, Ask…). Current is the highlighted one.
type Tabs struct {
	Labels  []string `json:"labels"`
	Current int      `json:"current"`
}

var (
	tabLegend = regexp.MustCompile(`(?i)←/→ to switch|tab to (?:switch|cycle)`)
	sgrRe     = regexp.MustCompile(`\x1b\[([0-9;]*)m`)
	anyEscRe  = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
)

// styledRune is one character of a styled line: highlighted when drawn on a
// background colour or in reverse video, bold when bold.
type styledRune struct {
	r          rune
	high, bold bool
	background string
}

func styledLine(line string) []styledRune {
	var out []styledRune
	high, bold := false, false
	background := ""
	for len(line) > 0 {
		if loc := anyEscRe.FindStringIndex(line); loc != nil && loc[0] == 0 {
			if m := sgrRe.FindStringSubmatch(line[:loc[1]]); m != nil {
				codes := strings.Split(m[1], ";")
				for i := 0; i < len(codes); i++ {
					switch c := codes[i]; {
					case c == "" || c == "0":
						high, bold = false, false
						background = ""
					case c == "1":
						bold = true
					case c == "22":
						bold = false
					case c == "7":
						high = true
					case c == "27":
						high = false
					case c == "49":
						high, background = false, ""
					case c == "48":
						high = true
						start := i
						if i+1 < len(codes) && codes[i+1] == "5" {
							i += 2
						} else if i+1 < len(codes) && codes[i+1] == "2" {
							i += 4
						}
						if i < len(codes) {
							background = strings.Join(codes[start:i+1], ";")
						}
					case c == "38":
						if i+1 < len(codes) && codes[i+1] == "5" {
							i += 2
						} else if i+1 < len(codes) && codes[i+1] == "2" {
							i += 4
						}
					case len(c) == 2 && (c[0] == '4' || (c[0] == '1' && c[1] == '0')) && c != "49":
						high = true
						background = c
					}
				}
			}
			line = line[loc[1]:]
			continue
		}
		r, size := utf8.DecodeRuneInString(line)
		out = append(out, styledRune{r: r, high: high, bold: bold, background: background})
		line = line[size:]
	}
	return out
}

// parseTabs finds the tab row of a menu in its styled frame: one line of
// three or more labels apart, exactly one of them highlighted. A bold label
// first and not highlighted is the menu's title.
func parseTabs(styled string) (string, *Tabs) {
	if !tabLegend.MatchString(anyEscRe.ReplaceAllString(styled, "")) {
		return "", nil
	}
	lines := strings.Split(styled, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		rs := styledLine(lines[i])
		type seg struct {
			text       []rune
			high, bold bool
		}
		var segs []seg
		var cur *seg
		gap := 0
		for _, c := range rs {
			if c.r == ' ' && !c.high {
				gap++
				if cur != nil && gap >= 2 {
					segs = append(segs, *cur)
					cur = nil
				}
				if cur != nil {
					cur.text = append(cur.text, ' ')
				}
				continue
			}
			gap = 0
			if c.r == ' ' && cur == nil {
				continue
			}
			if cur == nil {
				cur = &seg{bold: c.bold}
			}
			cur.text = append(cur.text, c.r)
			cur.high = cur.high || (c.high && c.r != ' ')
		}
		if cur != nil {
			segs = append(segs, *cur)
		}
		highs := 0
		for _, sg := range segs {
			if sg.high {
				highs++
			}
		}
		if len(segs) < 3 || highs != 1 {
			continue
		}
		title := ""
		if segs[0].bold && !segs[0].high {
			title = strings.TrimSpace(string(segs[0].text))
			segs = segs[1:]
		}
		t := &Tabs{}
		for j, sg := range segs {
			label := strings.TrimSpace(string(sg.text))
			if label == "" || len([]rune(label)) > 30 {
				return "", nil
			}
			if sg.high {
				t.Current = j
			}
			t.Labels = append(t.Labels, label)
		}
		return title, t
	}
	return "", nil
}
