package loom

import "testing"

func TestSubagentEffortReachesEveryCLI(t *testing.T) {
	var ag codemanCreateSessionReq
	applyCLIModelConfig(&ag, "antigravity", "neon", "high")
	if ag.AntigravCfg["model"] != "neon" || ag.AntigravCfg["effort"] != "high" {
		t.Fatalf("antigravity config = %+v", ag.AntigravCfg)
	}
	var cx codemanCreateSessionReq
	applyCLIModelConfig(&cx, "codex", "", "xhigh")
	if cx.CodexConfig["reasoningEffort"] != "xhigh" {
		t.Fatalf("codex config = %+v", cx.CodexConfig)
	}
	if autoApproveSetting["antigravity"] == "" || autoApproveSetting["codex"] == "" {
		t.Fatal("full-access subagents must start without permission prompts")
	}
}
