package loom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

const nodeExecPath = "/api/node/exec"

var errNodeExecUnsupported = errors.New("node exec endpoint unsupported")

type nodeExecRequest struct {
	Dir            string `json:"dir,omitempty"`
	Command        string `json:"command"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

type nodeExecResponse struct {
	OK       bool   `json:"ok"`
	ExitCode *int   `json:"exit_code,omitempty"`
	TimedOut bool   `json:"timed_out,omitempty"`
	Output   string `json:"output"`
	Trimmed  bool   `json:"trimmed,omitempty"`
	Error    string `json:"error,omitempty"`
}

// tailBuffer captures the last limit bytes written to it without unbounded RAM use.
type tailBuffer struct {
	mu      sync.Mutex
	buf     []byte
	limit   int
	trimmed bool
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit <= 0 {
		return len(p), nil
	}
	if len(p) >= b.limit {
		b.buf = append(b.buf[:0], p[len(p)-b.limit:]...)
		b.trimmed = true
		return len(p), nil
	}
	if len(b.buf)+len(p) > b.limit {
		drop := len(b.buf) + len(p) - b.limit
		b.buf = append(b.buf[drop:], p...)
		b.trimmed = true
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func (b *tailBuffer) snapshot() ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]byte, len(b.buf))
	copy(out, b.buf)
	return out, b.trimmed
}

// execLocalCommand runs a non-interactive shell command directly without
// allocating a PTY or acquiring terminalOpenMu, avoiding PTY setup/teardown
// overhead and allowing concurrent agent commands. The command is delivered on
// stdin to the fixed system shell rather than interpolated into process argv.
func execLocalCommand(ctx context.Context, dir, command string, timeout time.Duration) (machineRunResult, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return machineRunResult{}, errors.New("command is required")
	}
	if strings.ContainsAny(command, "\x00") || len(command) > maxTerminalCommand {
		return machineRunResult{}, commandTooLong(len(command))
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	timeout = min(timeout, 600*time.Second)

	cwd := strings.TrimSpace(dir)
	if cwd == "" {
		cwd, _ = os.UserHomeDir()
	}
	info, err := os.Stat(cwd)
	if err != nil || !info.IsDir() {
		return machineRunResult{}, errors.New("directory not found on this machine")
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		comspec := os.Getenv("ComSpec")
		if comspec == "" {
			comspec = "cmd.exe"
		}
		bin, err := exec.LookPath(comspec)
		if err != nil {
			return machineRunResult{}, errors.New(comspec + " not found")
		}
		cmd = exec.CommandContext(runCtx, bin, "/Q")
		cmd.Stdin = strings.NewReader(command + "\r\nexit %ERRORLEVEL%\r\n")
	} else {
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/sh"
		}
		bin, err := exec.LookPath(shell)
		if err != nil {
			bin = "/bin/sh"
			if _, shErr := exec.LookPath(bin); shErr != nil {
				return machineRunResult{}, errors.New(shell + " not found")
			}
		}
		cmd = exec.CommandContext(runCtx, bin)
		cmd.Stdin = strings.NewReader(command + "\n")
	}
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), terminalEnvironment("local")...)
	cmd.WaitDelay = 2 * time.Second

	// Keep 4x output limit raw before ANSI/whitespace cleaning so trimming stays exact.
	out := &tailBuffer{limit: machineRunOutputLimit * 4}
	cmd.Stdout = out
	cmd.Stderr = out

	err = cmd.Run()
	raw, bufTrimmed := out.snapshot()
	cleaned, cleanTrimmed := cleanTerminalOutput(raw)

	res := machineRunResult{
		Machine: "local",
		Output:  cleaned,
		Trimmed: bufTrimmed || cleanTrimmed,
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		res.TimedOut = true
		return res, nil
	}
	if ctx.Err() != nil {
		return machineRunResult{}, ctx.Err()
	}
	if err == nil {
		code := 0
		res.ExitCode = &code
		return res, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code := exitErr.ExitCode()
		res.ExitCode = &code
		return res, nil
	}
	return machineRunResult{}, err
}

// handleNodeExec runs one non-interactive command on a Loom node over HTTP POST
// without opening a WebSocket PTY, sharing the terminal/files trust boundary.
func handleNodeExec(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	if !nodeTerminalEnabled() {
		sendJSON(w, http.StatusConflict, nodeExecResponse{OK: false, Error: nodeTerminalDisabled})
		return
	}
	var req nodeExecRequest
	if !workspaceDecode(w, r, &req) {
		return
	}
	command := strings.TrimSpace(req.Command)
	if command == "" {
		sendJSON(w, http.StatusBadRequest, nodeExecResponse{OK: false, Error: "command is required"})
		return
	}
	if strings.ContainsAny(command, "\x00") || len(command) > maxTerminalCommand {
		sendJSON(w, http.StatusBadRequest, nodeExecResponse{OK: false, Error: commandTooLong(len(command)).Error()})
		return
	}
	dir := strings.TrimSpace(req.Dir)
	if dir != "" {
		resolved, err := nodeDirectory(dir)
		if err != nil {
			sendJSON(w, http.StatusBadRequest, nodeExecResponse{OK: false, Error: err.Error()})
			return
		}
		dir = resolved
	}
	timeout := time.Duration(req.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	timeout = min(timeout, 600*time.Second)

	res, err := execLocalCommand(r.Context(), dir, command, timeout)
	if err != nil {
		sendJSON(w, http.StatusBadRequest, nodeExecResponse{OK: false, Error: err.Error()})
		return
	}
	sendJSON(w, http.StatusOK, nodeExecResponse{
		OK:       true,
		ExitCode: res.ExitCode,
		TimedOut: res.TimedOut,
		Output:   res.Output,
		Trimmed:  res.Trimmed,
	})
}

func execRemoteNodeCommand(ctx context.Context, m RemoteMachine, dir, command string, timeout time.Duration) (machineRunResult, error) {
	access, err := nodeMachineModuleAccess(m, "terminal")
	if err != nil {
		return machineRunResult{}, err
	}
	timeoutSec := int(timeout.Seconds())
	if timeoutSec <= 0 {
		timeoutSec = 60
	}
	payload, err := json.Marshal(nodeExecRequest{
		Dir:            dir,
		Command:        command,
		TimeoutSeconds: timeoutSec,
	})
	if err != nil {
		return machineRunResult{}, err
	}
	req, err := nodeControlRequest(ctx, http.MethodPost, access.URL, nodeExecPath, bytes.NewReader(payload))
	if err != nil {
		return machineRunResult{}, err
	}
	req.Header.Set("Authorization", "Bearer "+access.Token)
	req.Header.Set("Content-Type", "application/json")

	baseClient := nodeControlClient(access.node)
	client := *baseClient
	client.Timeout = timeout + 10*time.Second

	resp, err := client.Do(req)
	if ctx.Err() == nil {
		workspaceSessions.observeHealth("node:"+m.ID, m.Name, m.ID, err == nil && (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNotFound), false)
	}
	if err != nil {
		if ctx.Err() != nil {
			return machineRunResult{}, ctx.Err()
		}
		return machineRunResult{}, errors.New("node machine unreachable")
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return machineRunResult{}, errNodeExecUnsupported
	}
	var out nodeExecResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return machineRunResult{}, errors.New("invalid response from node")
	}
	if resp.StatusCode != http.StatusOK || !out.OK {
		if out.Error != "" {
			return machineRunResult{}, errors.New(out.Error)
		}
		if resp.StatusCode == http.StatusConflict {
			return machineRunResult{}, errors.New(nodeTerminalDisabled)
		}
		return machineRunResult{}, errors.New("node machine rejected command")
	}
	return machineRunResult{
		Machine:  m.ID,
		ExitCode: out.ExitCode,
		TimedOut: out.TimedOut,
		Output:   out.Output,
		Trimmed:  out.Trimmed,
	}, nil
}
