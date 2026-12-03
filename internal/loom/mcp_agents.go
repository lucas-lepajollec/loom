package loom

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lucas-lepajollec/loom/internal/loom/policy"
	"github.com/lucas-lepajollec/loom/internal/loom/resources"
	"github.com/lucas-lepajollec/loom/internal/loom/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Agents driving Loom. The authenticated gateway (/mcp/loom) gives an agent
// the same reach as the person using Loom:
//
//   - Loom's own tools (server "loom"): what Loom knows and does itself, i.e.
//     its machines and running a command on one of them.
//   - Codeman's own MCP server (server "agents"), started by Loom with the
//     connection it already holds: start agent sessions in any installed CLI,
//     prompt them, wait for them, read them, stop them. Loom does not re-drive
//     agent CLIs itself; Codeman's tested behaviour and fixes apply unchanged.
//
// Every call goes through the gateway's policy middleware, so a confirm rule in
// Settings › Permissions turns a tool into a request waiting for the person.

const agentsUpstream = "agents"

var agentsMCP = tools.NewMCPManager(codemanMCPSource{}, mcpConnect)

// codemanMCPSource describes `codeman mcp` for the connected Codeman. The
// credential is passed in the child's environment only, never written.
type codemanMCPSource struct{}

func (codemanMCPSource) LoadMCPConfig() (map[string]resources.MCPServerConfig, error) {
	// Loom's own engine is driven by the loom_subagent_* tools instead.
	if nativeAgents() {
		return nil, nil
	}
	// Only a connection the person saved: the default address is for discovery.
	saved := savedCodemanConfig()
	if saved == nil || saved.URL == "" {
		return nil, nil
	}
	bin := codemanCLI()
	if bin == "" {
		return map[string]resources.MCPServerConfig{}, nil
	}
	cfg := *saved
	env := map[string]string{
		"CODEMAN_API_URL": cfg.URL, "CODEMAN_USERNAME": cfg.Username,
		// Loom may itself run inside a Codeman pane (development): the agents
		// server must not take that pane for the calling session.
		"CODEMAN_MUX": "", "CODEMAN_SESSION_ID": "",
	}
	if p := codemanPassword(); p != "" {
		env["CODEMAN_PASSWORD"] = p
	}
	return map[string]resources.MCPServerConfig{agentsUpstream: {Command: bin, Args: []string{"mcp", "--url", cfg.URL}, Env: env, Enabled: true}}, nil
}

// codemanCLI finds the Codeman command on this machine: PATH first, then the
// user installation folder (a service often starts without the login PATH).
func codemanCLI() string {
	if p, err := exec.LookPath("codeman"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".local", "bin", "codeman")
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

type agentMachine struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Kind      string   `json:"kind"` // this (the machine serving Loom), node or ssh
	Host      string   `json:"host,omitempty"`
	NodeURL   string   `json:"node_url,omitempty"`
	OS        string   `json:"os,omitempty"`
	Modules   []string `json:"modules,omitempty"`
	Terminal  bool     `json:"terminal"`
	CheckedAt int64    `json:"checked_at,omitempty"`
}

func agentMachines() []agentMachine {
	host, _ := os.Hostname()
	out := []agentMachine{{ID: "local", Name: host, Kind: "this", Terminal: ptySupported}}
	for _, m := range loadRemoteMachines() {
		kind := "ssh"
		if m.NodeID != "" {
			kind = "node"
		}
		name := m.Name
		if name == "" {
			name = m.Hostname
		}
		out = append(out, agentMachine{ID: m.ID, Name: name, Kind: kind, Host: m.Host, NodeURL: machineNodeURL(m), OS: m.OS, Modules: m.Modules, Terminal: machineTerminalsSupported(m), CheckedAt: m.CheckedAt})
	}
	return out
}

type agentOverview struct {
	Loom            string            `json:"loom"`
	Machines        []agentMachine    `json:"machines"`
	Roles           map[string]string `json:"roles"`
	Agents          string            `json:"agents"`
	SubagentCatalog SubagentCatalog   `json:"subagent_catalog"`
	Guide           string            `json:"guide"`
}

// agentsState: available, codeman_not_connected or codeman_cli_missing.
func agentsState() string {
	if nativeAgents() {
		if e := currentAgentEngine(); e != nil && e.Available() {
			return "available"
		}
		return "codeman_not_connected"
	}
	cfg := savedCodemanConfig()
	switch {
	case cfg == nil || cfg.URL == "":
		return "codeman_not_connected"
	case codemanCLI() == "":
		return "codeman_cli_missing"
	}
	return "available"
}

func agentsStatus() string {
	switch agentsState() {
	case "codeman_not_connected":
		return "unavailable: Codeman is not connected in Loom (Settings › Agents)"
	case "codeman_cli_missing":
		return "unavailable: the codeman command is not installed on the machine serving Loom"
	}
	if nativeAgents() {
		return "available through the loom_subagent_* tools (Loom's agent engine)"
	}
	return "available through the agents__* tools"
}

type machineRunArgs struct {
	Machine        string `json:"machine,omitempty" jsonschema:"machine id or name from loom_machines; empty or local is the machine serving Loom"`
	Command        string `json:"command" jsonschema:"shell command, run by the machine's login shell"`
	Dir            string `json:"dir,omitempty" jsonschema:"absolute working folder (optional)"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"stop the command after this many seconds (default 60, at most 600)"`
}
type machineRunResult struct {
	Machine  string `json:"machine"`
	ExitCode *int   `json:"exit_code,omitempty"`
	TimedOut bool   `json:"timed_out,omitempty"`
	Output   string `json:"output"`
	Trimmed  bool   `json:"trimmed,omitempty"`
}

const machineRunOutputLimit = 64 << 10

var ansiSequence = regexp.MustCompile(`\x1b(\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[()][A-Za-z0-9]|[=>78])`)

// cleanTerminalOutput turns a PTY transcript into plain text for a model.
func cleanTerminalOutput(b []byte) (string, bool) {
	s := ansiSequence.ReplaceAllString(string(b), "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ToValidUTF8(s, "")
	trimmed := false
	if len(s) > machineRunOutputLimit {
		s, trimmed = s[len(s)-machineRunOutputLimit:], true
		for !utf8.ValidString(s) && len(s) > 0 {
			s = s[1:]
		}
	}
	return strings.TrimSpace(s), trimmed
}

func commandTooLong(n int) error {
	return fmt.Errorf("command too long (%d bytes, at most %d): send a shorter one, for example a command that fetches or writes a script and runs it", n, maxTerminalCommand)
}

// resolveAgentMachine accepts what an agent naturally writes: the machine id,
// its name or hostname (any case), or nothing for the machine serving Loom.
func resolveAgentMachine(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "local", nil
	}
	machines := agentMachines()
	for _, m := range machines {
		if m.ID == v {
			return m.ID, nil
		}
	}
	var found []string
	for _, m := range machines {
		if strings.EqualFold(m.Name, v) || strings.EqualFold(m.Host, v) {
			found = append(found, m.ID)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", errors.New("unknown machine " + strconv.Quote(v) + ": see loom_machines")
	}
	return "", errors.New("several machines are named " + strconv.Quote(v) + ": use the id from loom_machines")
}

// runMachineCommand runs one non-interactive command on local, a paired Loom
// node (via fast direct /api/node/exec with automatic PTY fallback for older
// nodes) or a saved SSH machine, waits for it and returns its output.
func runMachineCommand(ctx context.Context, a machineRunArgs) (machineRunResult, error) {
	machine, err := resolveAgentMachine(a.Machine)
	if err != nil {
		return machineRunResult{}, err
	}
	command := strings.TrimSpace(a.Command)
	if command == "" {
		return machineRunResult{}, errors.New("command is required")
	}
	if len(command) > maxTerminalCommand {
		return machineRunResult{}, commandTooLong(len(command))
	}
	timeout := time.Duration(a.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	timeout = min(timeout, 600*time.Second)
	dir := strings.TrimSpace(a.Dir)

	// Fast non-PTY direct execution for local and paired Loom nodes.
	if machine == "local" {
		if err := authorizeDirectMachineExec(ctx, machine, dir, command); err != nil {
			return machineRunResult{}, err
		}
		return execLocalCommand(ctx, dir, command, timeout)
	}
	if m, mErr := workspaceMachine(machine); mErr == nil && usesNodeTerminal(m) {
		if err := authorizeDirectMachineExec(ctx, machine, dir, command); err != nil {
			return machineRunResult{}, err
		}
		res, execErr := execRemoteNodeCommand(ctx, m, dir, command, timeout)
		if !errors.Is(execErr, errNodeExecUnsupported) {
			return res, execErr
		}
		// Older node without /api/node/exec: fall through to PTY transport below.
	}

	return runMachineCommandPTY(ctx, machine, dir, command, timeout)
}

func authorizeDirectMachineExec(ctx context.Context, target, dir, command string) error {
	detail := target
	if detail == "" {
		detail = "local"
	} else if target != "local" {
		if machine, err := workspaceMachine(target); err == nil && machine.Name != "" {
			detail = machine.Name
		}
	}
	if dir != "" {
		detail += " · " + dir
	}
	if command != "" {
		detail += "\n" + command
	}
	if err := workspaceSessions.authorizePolicy(ctx, policy.Input{
		Subject:   "node.terminal",
		MachineID: target,
		Workdir:   dir,
		Command:   command,
		Detail:    truncateRunes(detail, 2000),
		Fallback:  policy.Allow,
	}, false); err != nil {
		return err
	}
	if capabilityDisabled("machine:"+target, "terminal") {
		return errors.New("terminal capability degraded; run Doctor")
	}
	return nil
}

func runMachineCommandPTY(ctx context.Context, machine, dir, command string, timeout time.Duration) (machineRunResult, error) {
	t, err := openTerminalContext(ctx, machine, dir, command, "agent: "+command)
	if err != nil {
		return machineRunResult{}, err
	}
	defer func() {
		_ = t.proc.Close()
		select {
		case <-t.done:
		case <-time.After(3 * time.Second):
		}
		terminals.Lock()
		delete(terminals.byID, t.ID)
		terminals.Unlock()
	}()
	res := machineRunResult{Machine: machine}
	wait := time.NewTimer(timeout)
	defer wait.Stop()
	select {
	case <-t.done:
		code := t.snapshot().ExitCode
		res.ExitCode = &code
	case <-wait.C:
		res.TimedOut = true
	case <-ctx.Done():
		return machineRunResult{}, ctx.Err()
	}
	t.mu.Lock()
	out := append([]byte(nil), t.scroll...)
	t.mu.Unlock()
	res.Output, res.Trimmed = cleanTerminalOutput(out)
	return res, nil
}

const agentGuide = "Loom connects you to the person's machines and agent sessions. " +
	"Start with loom_overview or loom_subagent_catalog to see exact installed CLIs, model IDs, effort levels, and active permission modes without guessing. " +
	"loom_machines lists machines; loom_machine_run runs a non-interactive command on one and returns its exit code and output. " +
	"Subagent routing rule: when delegating to a model inside your OWN harness/CLI (e.g. Claude->Claude, Codex->Codex, Antigravity->Antigravity), prefer your harness's native subagent tool for lower latency. " +
	"Use loom_subagent_spawn for CROSS-HARNESS delegation (asking a different CLI/model from the catalog) or when you explicitly need a persistent Loom session or isolated Git worktree (workspace='worktree'), paired with loom_subagent_list, loom_subagent_send, loom_subagent_wait (reports signal='blocked' with pending_approval if human consent is needed), loom_subagent_read (mode='last' for compact output, or mode='full' to inspect a full conversation the human had inside a sub-session), loom_subagent_stop, and the shared tree board (loom_board_post / loom_board_read). " +
	"Always close finished autonomous workers with loom_subagent_stop (mode='close') once you have collected their results; keep interactive human sub-sessions open unless asked. " +
	"brain_* and memory tools read and write the person's second brain. " +
	"A call may wait for the person's approval in Loom, or be refused, when Loom's permissions ask for it: say so instead of retrying."

func registerLoomAgentTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{Name: "loom_overview", Description: "Start here: what this Loom offers to agents, its machines, which machine provides each brick (engine, voice, agents, files), and the live catalog of available subagent CLIs and models.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, agentOverview, error) {
			return nil, agentOverview{Loom: Version, Machines: agentMachines(), Roles: machineRoles(), Agents: agentsStatus(), SubagentCatalog: buildSubagentCatalog(ctx), Guide: agentGuide}, nil
		})
	mcp.AddTool(server, &mcp.Tool{Name: "loom_machines", Description: "List this machine (id local), paired Loom nodes (with their node_url) and saved SSH machines, with modules and terminal availability.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, struct {
			Machines []agentMachine `json:"machines"`
		}, error) {
			return nil, struct {
				Machines []agentMachine `json:"machines"`
			}{agentMachines()}, nil
		})
	mcp.AddTool(server, &mcp.Tool{Name: "loom_machine_run", Description: "Run one shell command on a machine (id or name from loom_machines; default: the machine serving Loom) and return its exit code and output (plain text, last 64 KiB). Non-interactive: the command must not wait for input; at most 2000 bytes. Stopped after timeout_seconds (default 60, at most 600).", Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), OpenWorldHint: ptr(true)}},
		func(ctx context.Context, req *mcp.CallToolRequest, args machineRunArgs) (*mcp.CallToolResult, machineRunResult, error) {
			res, err := runMachineCommand(ctx, args)
			return nil, res, err
		})
}

func ptr[T any](v T) *T { return &v }
