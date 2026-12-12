package loom

import (
	"context"
	"net/http"
	"os"
	"os/exec"

	"github.com/lucas-lepajollec/loom/internal/loom/tools"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Native subprocess setup remains application/platform owned.
func mcpConnect(ctx context.Context, name string, cfg MCPServerConfig) (*mcpsdk.ClientSession, error) {
	var cmd *exec.Cmd
	if cfg.Transport() == "stdio" {
		cmd = hideCmd(exec.Command(cfg.Command, cfg.Args...))
		cmd.Env = os.Environ()
		for k, v := range cfg.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	return tools.ConnectMCP(ctx, name, cfg, Version, cmd, &http.Client{})
}

type mcpSession = tools.MCPSession
type mcpManager struct{ *tools.MCPManager }
type MCPServerStatus = tools.MCPServerStatus

func (m *mcpManager) ensure(name string, cfg MCPServerConfig) *mcpSession { return m.Ensure(name, cfg) }
func mcpInvalidate(name string)                                           { mcpMgr.Invalidate(name) }
func mcpCloseAll()                                                        { mcpMgr.CloseAll() }
func mcpEnsureAll(servers map[string]MCPServerConfig)                     { mcpMgr.EnsureAll(servers) }
func MCPStatus() ([]MCPServerStatus, error)                               { return mcpMgr.Status() }
