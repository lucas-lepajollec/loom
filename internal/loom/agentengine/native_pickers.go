package agentengine

import (
	"regexp"
	"strings"
)

// nativePicker describes a control the CLI exposes through a slash command.
type nativePicker struct {
	command string
	heading *regexp.Regexp
}

var (
	openCodeDialogHeading    = regexp.MustCompile(`(?m)^([ ]+)(\S[^\n]*?)[ ]{2,}esc[ ]*$`)
	piSelectKeys             = regexp.MustCompile(`(?i)(?:enter(?:/space)? (?:to )?(?:select|change)|↑↓ navigate).*(?:escape|ctrl\+c)`)
	piStructuredMenu         = regexp.MustCompile(`(?m)^\s*(Resume Session \((?:Current Folder|All)\)|Session Tree|Fork from Message)(?:[ \t]{2,}|[ \t]*$)`)
	piProjectTrust           = regexp.MustCompile(`(?m)^\s*Trust project folder\?\s*$`)
	openCodePermission       = regexp.MustCompile(`(?m)^\s*┃\s+△ Permission required\s*$`)
	openCodePermissionCursor = regexp.MustCompile(`\x1b\[48;[0-9;]+m (Allow once|Always allow|Reject) \x1b\[48;`)
	openCodePickers          = map[string]nativePicker{
		"model":  {"/models", regexp.MustCompile(`(?im)^\s*(?:Search models|Models|Free models|Select model)\s+esc\s*$`)},
		"effort": {"/variants", regexp.MustCompile(`(?m)^\s*Select variant\s+esc\s*$`)},
		"mode":   {"/agents", regexp.MustCompile(`(?m)^\s*Search agents\s+esc\s*$`)},
	}
	piPickers = map[string]nativePicker{
		"model":  {"/model", regexp.MustCompile(`(?m)^\s*(?:Only showing models from configured providers|Model Name:)`)},
		"effort": {"/thinking", regexp.MustCompile(`(?m)^Thinking Level\s*$`)},
	}
	piFooterRe     = regexp.MustCompile(`(?m)^[^\n]*?(?:\d+(?:\.\d+)?%|\?)/[0-9.]+[kKmM]?(?: \(auto\))?[^\n]*?[ ]{2,}(\S[^\n]*)$`)
	piThinking     = regexp.MustCompile(`\s+•\s+(?:thinking )?(off|minimal|low|medium|high|xhigh|max)(?:\s|$)`)
	openCodeFooter = regexp.MustCompile(`^\s*┃\s+([^·]+?)\s+·\s+(\S.*)$`)
)

func readPiControls(frame string) Controls {
	var c Controls
	if m := piFooterRe.FindStringSubmatch(bottom(frame, 2)); m != nil {
		model := strings.SplitN(strings.TrimSpace(m[1]), " → ", 2)[0]
		if strings.HasPrefix(model, "(") {
			_, model, _ = strings.Cut(model, ") ")
		}
		if effort := piThinking.FindStringSubmatch(model); effort != nil {
			c.Effort = effort[1]
			model = strings.TrimSuffix(model, effort[0])
		}
		if model != "unknown" && model != "no-model" {
			c.Model = strings.TrimSpace(model)
		}
	}
	return c
}

func readOpenCodeControls(frame string) Controls {
	// The home screen centres its input box, far above the bottom rows.
	lines := strings.Split(bottom(frame, 60), "\n")
	for i := len(lines) - 2; i >= 0; i-- {
		if !strings.HasPrefix(strings.TrimSpace(anyEscRe.ReplaceAllString(lines[i+1], "")), "╹") {
			continue
		}
		line := lines[i]
		m := openCodeFooter.FindStringSubmatch(anyEscRe.ReplaceAllString(line, ""))
		if m == nil {
			return Controls{}
		}
		model, effort := m[2], "default"
		if before, after, ok := strings.Cut(model, " · "); ok {
			model, effort = before, strings.TrimSpace(after)
		}
		// In the styled footer the model and provider use separate colors.
		if _, after, ok := strings.Cut(line, "·"); ok {
			for _, segment := range strings.Split(anyEscRe.ReplaceAllString(after, "\x00"), "\x00") {
				if segment = strings.TrimSpace(segment); segment != "" {
					model = segment
					break
				}
			}
		}
		return Controls{Mode: strings.ToLower(m[1]), Model: strings.TrimSpace(model), Effort: effort}
	}
	return Controls{}
}

func (p *Profile) parseScreenList(frame string) screenList {
	if p == nil {
		return parseList(frame)
	}
	switch p.ID {
	case "opencode":
		if title, _, l := openCodeScreenMenu(frame); title != "" {
			return l
		}
		return openCodePermissionList(frame)
	case "pi":
		if piSelectKeys.MatchString(frame) || piStructuredMenu.MatchString(frame) {
			return parseCursorList(frame)
		}
	}
	return parseList(frame)
}

func (rs *runtimeSession) pickerFrame(p *Profile) string {
	if p != nil && p.ID == "opencode" {
		if frame, err := rs.tmux().captureStyled(rs.snapshot().MuxName); err == nil {
			return frame
		}
	}
	return rs.frame()
}

func openCodePermissionList(frame string) screenList {
	l := screenList{Cursor: -1}
	plain := anyEscRe.ReplaceAllString(frame, "")
	if !openCodePermission.MatchString(plain) || !strings.Contains(plain, "Allow once   Always allow   Reject") {
		return l
	}
	cursor := openCodePermissionCursor.FindStringSubmatch(frame)
	for i, label := range []string{"Allow once", "Always allow", "Reject"} {
		l.Options = append(l.Options, makeOption(i+1, label))
		if cursor != nil && cursor[1] == label {
			l.Cursor = i
		}
	}
	return l
}

func piMenuSearch(frame string) *string {
	lines := strings.Split(frame, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l == ">" || strings.HasPrefix(l, "> ") {
			s := strings.TrimSpace(strings.TrimPrefix(l, ">"))
			return &s
		} else if strings.HasPrefix(l, "Type to search:") {
			s := strings.TrimSpace(strings.TrimPrefix(l, "Type to search:"))
			return &s
		}
	}
	return nil
}

func piMenuTitle(frame string) string {
	if m := piStructuredMenu.FindStringSubmatch(frame); m != nil {
		return m[1]
	}
	switch {
	case piPickers["effort"].heading.MatchString(frame):
		return "Thinking Level"
	case piPickers["model"].heading.MatchString(frame):
		return "Model"
	}
	return ""
}

// OpenCode overlays a narrow dialog on top of the transcript. Restrict its
// options to that column so a prompt or transcript behind it cannot be picked.
func openCodeScreenMenu(frame string) (string, *string, screenList) {
	lines := strings.Split(frame, "\n")
	l := screenList{Cursor: -1}
	for i, line := range lines {
		plain := anyEscRe.ReplaceAllString(line, "")
		m := openCodeDialogHeading.FindStringSubmatch(plain)
		if m == nil {
			continue
		}
		title := strings.TrimSpace(m[2])
		left, right := len(m[1]), len([]rune(strings.TrimRight(plain, " ")))-3
		modalLeft := max(0, left-4)
		heading := styledLine(line)
		background := heading[modalLeft].background
		if background == "" {
			continue
		}
		var search *string
		if strings.HasPrefix(title, "Search ") {
			value := ""
			search = &value
		}
		for _, raw := range lines[i+1:] {
			row := styledLine(raw)
			if len(row) <= left || row[modalLeft].background != background {
				break
			}
			var content strings.Builder
			category, started := false, false
			for _, c := range row[left:min(right, len(row))] {
				if !started && c.r != ' ' {
					category, started = c.bold, true
				}
				content.WriteRune(c.r)
			}
			item := strings.TrimSpace(content.String())
			if strings.HasPrefix(item, "Search") {
				s := strings.TrimSpace(strings.TrimPrefix(item, "Search"))
				search = &s
				continue
			}
			if item == "" || strings.HasPrefix(item, "Connect a provider") || category {
				continue
			}
			if strings.Contains(item, "ctrl+") || strings.Contains(item, " · ") {
				break
			}
			selected := row[modalLeft].r == '┃'
			if title == "Search agents" {
				id, description, _ := strings.Cut(item, " ")
				l.Options = append(l.Options, ApprovalOption{N: len(l.Options) + 1, Label: id, Hint: description})
			} else {
				l.Options = append(l.Options, makeOption(len(l.Options)+1, item))
			}
			if selected {
				l.Cursor = len(l.Options) - 1
			}
		}
		if search == nil && (title == "Models" || title == "Free models") {
			s := ""
			search = &s
		}
		// In search-first dialogs the query replaces the placeholder on
		// the same line. Read that field even when there are zero hits.
		if search == nil && title != "Select variant" {
			value := title
			search = &value
		}
		if l.Cursor < 0 {
			l.Options = nil
		}
		return title, search, l
	}
	return "", nil, l
}

func (rs *runtimeSession) nativePicker(p *Profile, field string) (string, error) {
	picker, ok := p.NativePickers[field]
	if !ok {
		return "", &apiError{400, "INVALID_INPUT", "This control is unavailable in this CLI"}
	}
	_, err := rs.openPicker(picker.command, func(f string) bool { return picker.heading.MatchString(f) })
	if err != nil {
		return "", err
	}
	return rs.pickerFrame(p), nil
}

func (rs *runtimeSession) applyNativeControl(p *Profile, field, value string) error {
	f, err := rs.nativePicker(p, field)
	if err != nil {
		return err
	}
	l := p.parseScreenList(f)
	i := -1
	for n, o := range l.Options {
		if strings.EqualFold(value, strings.TrimSpace(strings.TrimLeft(o.Label, "✓ "))) {
			i = n
			break
		}
	}
	if i < 0 {
		return &apiError{422, "OPERATION_FAILED", "That option is not visible in the CLI picker"}
	}
	return rs.pick(p, l.Options[i].N, "", "")
}
