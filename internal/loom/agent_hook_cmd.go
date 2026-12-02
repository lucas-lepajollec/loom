package loom

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/agentengine"
)

// cmdAgentHook is run by a CLI inside a Loom agent pane for each hook event
// (Claude Code hooks and status line). It forwards the hook's JSON input to
// the engine and never fails the CLI: errors are silent and it exits 0.
func cmdAgentHook(args []string) {
	if len(args) == 0 {
		return
	}
	event := args[0]
	sid := os.Getenv("LOOM_SESSION_ID")
	target := os.Getenv("LOOM_AGENT_HOOK_URL")
	key := agentengine.ReadHookKey(os.Getenv("LOOM_AGENT_HOOK_KEY"))
	payload, _ := io.ReadAll(io.LimitReader(os.Stdin, 4<<20))
	if sid == "" || key == "" || !strings.HasPrefix(target, "unix://") {
		return
	}
	if !json.Valid(payload) {
		payload = []byte("{}")
	}
	body, _ := json.Marshal(agentengine.HookEvent{Event: event, SessionID: sid, Payload: payload})
	sock := strings.TrimPrefix(target, "unix://")
	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
	}}
	req, err := http.NewRequest(http.MethodPost, "http://loom-agents.internal/hook", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Loom-Hook-Key", key)
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if event == "statusline" && resp.StatusCode == http.StatusOK {
		out, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		os.Stdout.Write(out)
	}
}
