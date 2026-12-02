package loom

import (
	"os"
	"testing"
)

func TestAgentsBackendDefaults(t *testing.T) {
	testHome(t)
	if got := agentsBackend(); got != agentsBackendLoom {
		t.Fatalf("a new installation uses Loom's engine, got %q", got)
	}
	if err := saveCodemanConfig(codemanConfig{URL: "http://127.0.0.1:3000", Username: "admin"}); err != nil {
		t.Fatal(err)
	}
	if got := agentsBackend(); got != agentsBackendCodeman {
		t.Fatalf("an installation connected to Codeman keeps it until switched, got %q", got)
	}
	if err := setAgentsBackend(agentsBackendLoom); err != nil {
		t.Fatal(err)
	}
	if got := agentsBackend(); got != agentsBackendLoom {
		t.Fatalf("switch not kept, got %q", got)
	}
	c := loadCodemanConfig()
	if c.URL != nativeAgentsURL || codemanHTTP(c.URL) != nativeAgentsClient || codemanAuthHeader(c) == "" {
		t.Fatalf("the gateway does not route to the engine: %+v", c)
	}
	if cfg, _ := (codemanMCPSource{}).LoadMCPConfig(); cfg != nil {
		t.Fatal("the Codeman MCP server must not start with Loom's engine")
	}
	if setAgentsBackend("other") == nil {
		t.Fatal("unknown backend accepted")
	}
	if _, err := os.Stat(agentsBackendPath()); err != nil {
		t.Fatal(err)
	}
}

func TestAgentTmuxSocketIsPerHome(t *testing.T) {
	testHome(t)
	a := agentTmuxSocket()
	testHome(t)
	if b := agentTmuxSocket(); a == b {
		t.Fatal("two Loom homes share a tmux server")
	}
	if p := agentEngineSocket(); len(p) >= 104 {
		t.Fatalf("socket path too long: %d", len(p))
	}
}
