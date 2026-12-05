package loom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/lucas-lepajollec/loom/internal/loom/policy"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// gatewayToolFallback returns the default policy decision when no explicit rule
// matches an MCP gateway tool call. High-impact shell, session-creation and
// write tools default to Confirm; read-only discovery tools remain Allow.
func gatewayToolFallback(subject string) policy.Decision {
	switch subject {
	case "mcp.tool:loom/" + mcpListTool, "mcp.tool:loom/" + mcpSearchTool, "mcp.tool:loom/" + mcpDescribeTool,
		"mcp.tool:loom/" + connHistoryTool,
		"mcp.tool:loom/loom_overview",
		"mcp.tool:loom/loom_preview_open",
		"mcp.tool:loom/loom_machines",
		"mcp.tool:loom/loom_gateway_status",
		"mcp.tool:loom/loom_subagent_catalog",
		"mcp.tool:loom/loom_subagent_spawn",
		"mcp.tool:loom/loom_subagent_list",
		"mcp.tool:loom/loom_subagent_send",
		"mcp.tool:loom/loom_subagent_wait",
		"mcp.tool:loom/loom_subagent_read",
		"mcp.tool:loom/loom_subagent_stop",
		"mcp.tool:loom/loom_board_post",
		"mcp.tool:loom/loom_board_read",
		"mcp.tool:loom/brain_search",
		"mcp.tool:loom/brain_pack",
		"mcp.tool:loom/brain_read",
		"mcp.tool:loom/brain_write",
		"mcp.tool:loom/brain_edit",
		"mcp.tool:loom/memory_index",
		"mcp.tool:loom/memory_read",
		"mcp.tool:loom/memory_write",
		"mcp.tool:loom/memory_delete",
		"mcp.tool:loom/list_skills",
		"mcp.tool:loom/read_skill",
		"mcp.tool:loom/search_discussions",
		"mcp.tool:loom/remember",
		"mcp.tool:loom/update_memory",
		"mcp.tool:loom/forget_memory",
		"mcp.tool:loom/list_memory":
		return policy.Allow
	case "mcp.tool:loom/loom_machine_run":
		return policy.Allow
	case "mcp.tool:agents/start_session":
		return policy.Confirm
	}
	if strings.HasPrefix(subject, "mcp.tool:loom/") {
		return policy.Confirm
	}
	if tool, ok := strings.CutPrefix(subject, "mcp.tool:agents/"); ok {
		low := strings.ToLower(tool)
		for _, kw := range []string{"start", "send", "stop", "delete", "kill", "write", "exec", "run", "create", "remove"} {
			if strings.Contains(low, kw) {
				return policy.Confirm
			}
		}
	}
	return policy.Allow
}

func gatewayPolicyMiddleware(subjects map[string]string) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != "tools/call" {
				return next(ctx, method, req)
			}
			var params struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			raw, _ := json.Marshal(req.GetParams())
			_ = json.Unmarshal(raw, &params)
			if b, ok := botFromContext(ctx); ok {
				if err := authorizeBotTool(ctx, b, params.Name, params.Arguments); err != nil {
					return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
				}
			}
			// These handlers authorize the real upstream subject or mcp.manage
			// after validating the proposal. The wrapper name is not a capability.
			if params.Name == mcpExecuteTool || params.Name == mcpCallTool || params.Name == mcpRegisterTool || isConnectionWriteTool(params.Name) {
				return next(ctx, method, req)
			}
			subject := subjects[params.Name]
			if subject == "" {
				subject = "mcp.tool:loom/" + params.Name
			}
			if err := authorizeGatewayTool(ctx, params.Name, subject, params.Arguments); err != nil {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
			}
			return next(ctx, method, req)
		}
	}
}

func authorizeGatewayTool(ctx context.Context, name, subject string, raw json.RawMessage) error {
	var args struct {
		Path, File, Dir, Command, Machine, Target string
	}
	_ = json.Unmarshal(raw, &args)
	mgr, session := policyTurn(ctx)
	in := sessionPolicyInput(session, subject, gatewayToolFallback(subject))
	if name == "loom_machine_run" {
		// Refuse before asking the person to approve a call that cannot run.
		if n := len(strings.TrimSpace(args.Command)); n > maxTerminalCommand {
			return commandTooLong(n)
		}
		resolved, err := resolveAgentMachine(args.Machine)
		if err != nil {
			return err
		}
		in.MachineID = resolved
		in.Fallback = gatewayMachineRunFallback(args.Command)
	} else if name == "loom_preview_open" {
		in.MachineID = firstNonEmpty(args.Target, "local")
	} else if strings.TrimSpace(args.Machine) != "" {
		if resolved, err := resolveAgentMachine(args.Machine); err == nil {
			in.MachineID = resolved
		} else {
			in.MachineID = strings.TrimSpace(args.Machine)
		}
	}
	in.Path, in.Command = firstNonEmpty(args.Path, args.File), args.Command
	if dir := strings.TrimSpace(args.Dir); dir != "" {
		in.Workdir = dir
	}
	in.Detail = gatewayCallDetail(in.MachineID, args.Command, raw)
	return authorizeMCPPolicy(ctx, mgr, in, false)
}

func authorizeMCPPolicy(ctx context.Context, mgr *runtimeSessions, in policy.Input, requireApproval bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r := evaluatePolicy(in, false)
	switch {
	case r.Decision == policy.Deny:
		if r.Reason == "policy_unavailable" {
			return errors.New("policy unavailable (vault locked or storage unreadable)")
		}
		return errors.New("policy denied capability: " + in.Subject)
	case r.Decision == policy.Allow && !requireApproval:
		return nil
	case mgr == nil:
		return errors.New("policy confirmation required for " + in.Subject)
	default:
		if gate, ok := ctx.Value(pipelineApprovalKey{}).(chan struct{}); ok {
			select {
			case gate <- struct{}{}:
				defer func() { <-gate }()
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return mgr.confirmPolicy(ctx, in)
	}
}

// gatewayCallDetail is what the person reads before approving an agent's call:
// the machine and command for a command, otherwise the arguments.
func gatewayCallDetail(machine, command string, args json.RawMessage) string {
	if strings.TrimSpace(command) != "" {
		if strings.TrimSpace(machine) == "" {
			machine = "local"
		}
		return truncateRunes(strings.TrimSpace(machine)+" $ "+strings.TrimSpace(command), 600)
	}
	var compact bytes.Buffer
	if json.Compact(&compact, args) != nil || compact.String() == "{}" || compact.String() == "null" {
		return ""
	}
	return truncateRunes(compact.String(), 600)
}

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// gatewayMachineRunFallback allows routine inspection and operational commands
// on Loom nodes when "Ask me before acting" is off, while still requiring
// confirmation for destructive or high-impact actions (deletions, power/disk
// ops, service stops, force pushes, etc.). Explicit policy rules always win.
func gatewayMachineRunFallback(command string) policy.Decision {
	if isSensitiveNodeCommand(command) {
		return policy.Confirm
	}
	return policy.Allow
}

func isSensitiveNodeCommand(command string) bool {
	return isSensitiveNodeCommandDepth(command, 0)
}

func isSensitiveNodeCommandDepth(command string, depth int) bool {
	if depth > 4 {
		return true
	}
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return false
	}
	low := strings.ToLower(trimmed)

	// Catch destructive SQL keywords regardless of wrapper CLI (sqlite3, psql, mysql...).
	if hasDestructiveSQL(low) {
		return true
	}
	// Catch shell redirections writing to sensitive system/device paths.
	if hasSensitiveRedirect(low) {
		return true
	}

	segments := splitShellSegments(trimmed)
	hasRemoteFetch := false
	for _, seg := range segments {
		tokens := tokenizeShellSegment(seg)
		if len(tokens) == 0 {
			continue
		}
		cmd, args := unwrapCommandTokens(tokens)
		if cmd == "" {
			continue
		}
		if cmd == "curl" || cmd == "wget" || cmd == "fetch" {
			hasRemoteFetch = true
		}
		// Remote script piped straight into a shell/interpreter.
		if hasRemoteFetch && isShellInterpreter(cmd) && len(args) == 0 {
			return true
		}
		// Inspect inline subcommands passed to `sh -c "..."` / `bash -c "..."`.
		if isShellInterpreter(cmd) {
			if inner, ok := extractDashCCommand(args); ok {
				if isSensitiveNodeCommandDepth(inner, depth+1) {
					return true
				}
				continue
			}
		}
		if isSensitiveCommandInvocation(cmd, args) {
			return true
		}
	}
	return false
}

func hasDestructiveSQL(low string) bool {
	for _, phrase := range []string{"drop table", "drop database", "drop schema", "truncate table", "delete from"} {
		if strings.Contains(low, phrase) {
			return true
		}
	}
	return false
}

func hasSensitiveRedirect(low string) bool {
	for i := 0; i < len(low); i++ {
		if low[i] != '>' {
			continue
		}
		j := i + 1
		if j < len(low) && low[j] == '>' {
			j++
		}
		for j < len(low) && (low[j] == ' ' || low[j] == '\t') {
			j++
		}
		rest := low[j:]
		for _, prefix := range []string{"/etc/", "/boot/", "/sys/", "/proc/", "/dev/"} {
			if strings.HasPrefix(rest, prefix) && !strings.HasPrefix(rest, "/dev/null") {
				return true
			}
		}
	}
	return false
}

// splitShellSegments splits a shell line into command segments on control
// operators (`;`, `&&`, `||`, `|`, `&`, newline) outside quotes, and also
// extracts `$(...)` and backtick substitutions as extra segments to inspect.
func splitShellSegments(s string) []string {
	var out []string
	var cur strings.Builder
	var inSingle, inDouble, escaped bool
	flush := func() {
		if t := strings.TrimSpace(cur.String()); t != "" {
			out = append(out, t)
		}
		cur.Reset()
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			continue
		}
		if c == '\\' && !inSingle {
			cur.WriteByte(c)
			escaped = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			cur.WriteByte(c)
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			cur.WriteByte(c)
			continue
		}
		if !inSingle {
			if c == '$' && i+1 < len(s) && s[i+1] == '(' {
				// Extract $(...) body so commands inside command substitution are checked too.
				end := findMatchingParen(s, i+2)
				if end > i+2 {
					out = append(out, splitShellSegments(s[i+2:end])...)
					i = end
					continue
				}
			}
			if c == '`' {
				if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
					out = append(out, splitShellSegments(s[i+1:i+1+end])...)
					i = i + 1 + end
					continue
				}
			}
		}
		if !inSingle && !inDouble {
			if c == ';' || c == '\n' || c == '|' || c == '&' {
				flush()
				if (c == '|' || c == '&') && i+1 < len(s) && s[i+1] == c {
					i++
				}
				continue
			}
		}
		cur.WriteByte(c)
	}
	flush()
	return out
}

func findMatchingParen(s string, start int) int {
	depth := 1
	var inSingle, inDouble, escaped bool
	for i := start; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' && !inSingle {
			escaped = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if !inSingle && !inDouble {
			if c == '(' {
				depth++
			} else if c == ')' {
				depth--
				if depth == 0 {
					return i
				}
			}
		}
	}
	return -1
}

func tokenizeShellSegment(seg string) []string {
	var tokens []string
	var cur strings.Builder
	var inSingle, inDouble, escaped, hasToken bool
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			hasToken = true
			continue
		}
		if c == '\\' && !inSingle {
			escaped = true
			hasToken = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			hasToken = true
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			hasToken = true
			continue
		}
		if !inSingle && !inDouble && (c == ' ' || c == '\t' || c == '\r') {
			if hasToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasToken = false
			}
			continue
		}
		cur.WriteByte(c)
		hasToken = true
	}
	if hasToken {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

func normalizeCmdName(tok string) string {
	tok = strings.TrimSpace(tok)
	if idx := strings.LastIndexAny(tok, "/\\"); idx >= 0 {
		tok = tok[idx+1:]
	}
	tok = strings.ToLower(tok)
	tok = strings.TrimSuffix(tok, ".exe")
	return tok
}

func unwrapCommandTokens(tokens []string) (string, []string) {
	i := 0
	for i < len(tokens) {
		tok := tokens[i]
		// Skip leading VAR=val environment assignments.
		if eq := strings.IndexByte(tok, '='); eq > 0 && !strings.HasPrefix(tok, "-") && !strings.ContainsAny(tok[:eq], "/\\") {
			i++
			continue
		}
		base := normalizeCmdName(tok)
		switch base {
		case "sudo", "doas":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				flag := tokens[i]
				i++
				if (flag == "-u" || flag == "-g" || flag == "-C" || flag == "-p" || flag == "-h") && i < len(tokens) {
					i++
				}
			}
			continue
		case "env", "command", "nohup", "time", "exec":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				i++
			}
			continue
		case "nice", "ionice", "stdbuf":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				flag := tokens[i]
				i++
				if (flag == "-n" || flag == "-c" || flag == "-i" || flag == "-o" || flag == "-e") && i < len(tokens) {
					i++
				}
			}
			continue
		case "timeout":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				flag := tokens[i]
				i++
				if (flag == "-s" || flag == "-k" || flag == "--signal" || flag == "--kill-after") && i < len(tokens) {
					i++
				}
			}
			// Skip the duration positional argument.
			if i < len(tokens) {
				i++
			}
			continue
		}
		return base, tokens[i+1:]
	}
	return "", nil
}

func isShellInterpreter(cmd string) bool {
	switch cmd {
	case "sh", "bash", "zsh", "dash", "ksh", "ash", "fish":
		return true
	}
	return false
}

func extractDashCCommand(args []string) (string, bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-c" || a == "-lc" || a == "-ec" || a == "-xc" {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", false
		}
	}
	return "", false
}

func firstNonFlagArg(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return strings.ToLower(a)
		}
	}
	return ""
}

func nonFlagArgs(args []string) []string {
	var out []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			out = append(out, strings.ToLower(a))
		}
	}
	return out
}

func hasAnyFlag(args []string, flags ...string) bool {
	for _, a := range args {
		for _, f := range flags {
			if a == f {
				return true
			}
		}
	}
	return false
}

func hasShortFlagRune(args []string, r rune) bool {
	for _, a := range args {
		if len(a) >= 2 && a[0] == '-' && a[1] != '-' {
			if strings.ContainsRune(a[1:], r) {
				return true
			}
		}
	}
	return false
}

func isSensitiveCommandInvocation(cmd string, args []string) bool {
	if strings.HasPrefix(cmd, "mkfs.") {
		return true
	}
	switch cmd {
	case "rm", "rmdir", "unlink", "shred", "srm", "wipe", "truncate",
		"dd", "mkfs", "mke2fs", "fdisk", "sfdisk", "parted", "gdisk", "wipefs", "blkdiscard",
		"lvremove", "vgremove", "pvremove", "cryptsetup", "mkswap", "swapoff", "format", "diskutil",
		"shutdown", "reboot", "poweroff", "halt", "telinit",
		"kill", "killall", "pkill",
		"userdel", "groupdel", "usermod", "passwd", "chpasswd", "visudo",
		"chattr", "umount",
		"iptables", "ip6tables", "nft", "ufw", "firewall-cmd",
		"eval":
		return true
	case "init":
		sub := firstNonFlagArg(args)
		return sub == "0" || sub == "6"
	case "chmod", "chown", "chgrp":
		if hasAnyFlag(args, "-R", "--recursive") || hasShortFlagRune(args, 'R') {
			return true
		}
		for _, a := range args {
			if a == "777" || a == "0777" || a == "/" || strings.HasPrefix(a, "/etc") || strings.HasPrefix(a, "/boot") {
				return true
			}
		}
		return false
	case "find":
		for i, a := range args {
			if a == "-delete" {
				return true
			}
			if (a == "-exec" || a == "-execdir" || a == "-ok") && i+1 < len(args) {
				target := normalizeCmdName(args[i+1])
				if isSensitiveCommandInvocation(target, args[i+2:]) {
					return true
				}
			}
		}
		return false
	case "xargs":
		for i, a := range args {
			if strings.HasPrefix(a, "-") {
				continue
			}
			target, rest := unwrapCommandTokens(args[i:])
			if target != "" {
				return isSensitiveCommandInvocation(target, rest)
			}
			break
		}
		return false
	case "rsync":
		for _, a := range args {
			if strings.HasPrefix(a, "--delete") || a == "--remove-source-files" {
				return true
			}
		}
		return false
	case "systemctl":
		switch firstNonFlagArg(args) {
		case "stop", "disable", "mask", "poweroff", "reboot", "halt", "kill", "revert", "daemon-reexec", "emergency", "rescue":
			return true
		}
		return false
	case "service":
		pos := nonFlagArgs(args)
		return len(pos) >= 2 && pos[1] == "stop"
	case "docker", "podman", "nerdctl":
		pos := nonFlagArgs(args)
		if len(pos) == 0 {
			return false
		}
		switch pos[0] {
		case "rm", "rmi", "kill", "stop", "prune":
			return true
		case "system", "volume", "image", "container", "network", "builder":
			if len(pos) >= 2 && (pos[1] == "rm" || pos[1] == "remove" || pos[1] == "prune") {
				return true
			}
		case "compose":
			if len(pos) >= 2 && (pos[1] == "down" || pos[1] == "rm" || pos[1] == "kill" || pos[1] == "stop") {
				return true
			}
		}
		return false
	case "docker-compose":
		switch firstNonFlagArg(args) {
		case "down", "rm", "kill", "stop":
			return true
		}
		return false
	case "kubectl", "oc":
		switch firstNonFlagArg(args) {
		case "delete", "drain", "cordon":
			return true
		}
		return false
	case "helm":
		switch firstNonFlagArg(args) {
		case "uninstall", "delete":
			return true
		}
		return false
	case "git":
		pos := nonFlagArgs(args)
		if len(pos) == 0 {
			return false
		}
		switch pos[0] {
		case "reset":
			return hasAnyFlag(args, "--hard")
		case "clean":
			return hasAnyFlag(args, "-f", "--force") || hasShortFlagRune(args, 'f')
		case "push":
			return hasAnyFlag(args, "-f", "--force", "--force-with-lease", "--delete", "-d") || hasShortFlagRune(args, 'f')
		case "branch":
			return hasAnyFlag(args, "-D")
		case "filter-branch", "filter-repo":
			return true
		}
		return false
	case "apt", "apt-get", "dnf", "yum", "zypper", "apk", "brew", "snap":
		switch firstNonFlagArg(args) {
		case "remove", "purge", "autoremove", "erase", "del", "uninstall":
			return true
		}
		return false
	case "pacman":
		return hasShortFlagRune(args, 'R') || hasAnyFlag(args, "--remove")
	case "dpkg":
		return hasAnyFlag(args, "-r", "-P", "--remove", "--purge")
	case "zfs", "zpool":
		switch firstNonFlagArg(args) {
		case "destroy", "rollback":
			return true
		}
		return false
	case "btrfs":
		for _, p := range nonFlagArgs(args) {
			if p == "delete" {
				return true
			}
		}
		return false
	case "mv":
		for _, a := range args {
			if a == "/dev/null" {
				return true
			}
		}
		return false
	case "tee":
		for _, a := range args {
			if strings.HasPrefix(a, "/etc/") || strings.HasPrefix(a, "/boot/") || strings.HasPrefix(a, "/sys/") || (strings.HasPrefix(a, "/dev/") && a != "/dev/null") {
				return true
			}
		}
		return false
	}
	return false
}
