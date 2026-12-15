package loom

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Agents CLI observer probe: detects installed coding/AI agent CLIs across
// this host and paired Loom Nodes, checks versions & update availability, and
// indicates whether a quick backup terminal launch is available.

type agentCLIInfo struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Binary        string `json:"binary"`
	Installed     bool   `json:"installed"`
	Path          string `json:"path,omitempty"`
	Version       string `json:"version,omitempty"`
	Latest        string `json:"latest,omitempty"`
	UpToDate      *bool  `json:"up_to_date,omitempty"`
	LaunchCommand string `json:"launch_command,omitempty"`
	UpdateCommand string `json:"update_command,omitempty"`
}

type agentsMachineSnapshot struct {
	MachineID   string         `json:"machine_id"`
	MachineName string         `json:"machine_name"`
	Hostname    string         `json:"hostname"`
	Online      bool           `json:"online"`
	CanLaunch   bool           `json:"can_launch"`
	Error       string         `json:"error,omitempty"`
	Agents      []agentCLIInfo `json:"agents"`
	CheckedAt   int64          `json:"checked_at"`
}

var (
	npmLatestMu    sync.Mutex
	npmLatestCache = map[string]struct {
		ver string
		at  time.Time
	}{}
)

func fetchLatestNPMVersion(ctx context.Context, pkg string) string {
	npmLatestMu.Lock()
	if e, ok := npmLatestCache[pkg]; ok && time.Since(e.at) < 6*time.Hour {
		npmLatestMu.Unlock()
		return e.ver
	}
	npmLatestMu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, "https://registry.npmjs.org/"+pkg+"/latest", nil)
	if err != nil {
		return ""
	}
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	var data struct {
		Version string `json:"version"`
	}
	if json.NewDecoder(resp.Body).Decode(&data) != nil {
		return ""
	}
	v := strings.TrimSpace(data.Version)
	if v != "" {
		npmLatestMu.Lock()
		npmLatestCache[pkg] = struct {
			ver string
			at  time.Time
		}{ver: v, at: time.Now()}
		npmLatestMu.Unlock()
	}
	return v
}

func probeLocalAgents(ctx context.Context) agentsMachineSnapshot {
	host, _ := os.Hostname()
	specs := []struct {
		id, name, bin, npmPkg, launch, update string
		verArgs                               []string
	}{
		{"claude", "Claude Code", "claude", "@anthropic-ai/claude-code", "claude", "claude update", []string{"--version"}},
		{"codex", "Codex CLI", "codex", "@openai/codex", "codex", "npm i -g @openai/codex@latest", []string{"--version"}},
		{"antigravity", "Antigravity", "agy", "", "agy", "", []string{"--version"}},
		{"t3", "T3 Code", "t3", "", "", "", []string{"--version"}},
		{"hermes", "Hermes Agent", "hermes", "", "hermes", "", []string{"--version"}},
		{"opencode", "OpenCode", "opencode", "opencode-ai", "opencode", "", []string{"--version"}},
		{"gemini", "Gemini CLI", "gemini", "@google/gemini-cli", "gemini", "npm i -g @google/gemini-cli@latest", []string{"--version"}},
	}

	out := make([]agentCLIInfo, len(specs))
	var wg sync.WaitGroup
	for i, sp := range specs {
		wg.Add(1)
		go func(idx int, s struct {
			id, name, bin, npmPkg, launch, update string
			verArgs                               []string
		}) {
			defer wg.Done()
			item := agentCLIInfo{
				ID:            s.id,
				Name:          s.name,
				Binary:        s.bin,
				LaunchCommand: s.launch,
				UpdateCommand: s.update,
			}
			bin, err := lifecycleLookPath(s.bin)
			if err != nil {
				out[idx] = item
				return
			}
			item.Installed = true
			item.Path = bin
			cctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
			cmd := exec.CommandContext(cctx, bin, s.verArgs...)
			cmd.Env = quotaCLIEnv()
			raw, _ := cmd.CombinedOutput()
			cancel()
			if m := versionNumberLineRe.FindStringSubmatch(string(raw)); len(m) > 1 {
				item.Version = m[1]
			} else if line := strings.TrimSpace(strings.Split(string(raw), "\n")[0]); len(line) > 0 && len(line) < 60 {
				item.Version = line
			}
			if s.npmPkg != "" {
				if latest := fetchLatestNPMVersion(ctx, s.npmPkg); latest != "" {
					item.Latest = latest
					if item.Version != "" {
						ok := strings.TrimSpace(item.Version) == strings.TrimSpace(latest)
						item.UpToDate = &ok
					}
				}
			}
			out[idx] = item
		}(i, sp)
	}
	wg.Wait()

	return agentsMachineSnapshot{
		MachineID:   "local",
		MachineName: host,
		Hostname:    host,
		Online:      true,
		CanLaunch:   true,
		Agents:      out,
		CheckedAt:   time.Now().UnixMilli(),
	}
}

// Node endpoint: GET /api/node/agents
func handleNodeAgents(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	snap := probeLocalAgents(r.Context())
	snap.CanLaunch = nodeTerminalEnabled()
	sendJSON(w, 200, map[string]any{"ok": true, "snapshot": snap})
}

func collectAgentsInventory(ctx context.Context) []agentsMachineSnapshot {
	machines := loadRemoteMachines()
	results := make([]agentsMachineSnapshot, 1+len(machines))
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		results[0] = probeLocalAgents(ctx)
	}()

	for i, m := range machines {
		wg.Add(1)
		go func(idx int, rm RemoteMachine) {
			defer wg.Done()
			s := agentsMachineSnapshot{
				MachineID:   rm.ID,
				MachineName: rm.Name,
				Hostname:    rm.Hostname,
				CanLaunch:   machineTerminalsSupported(rm),
				Agents:      []agentCLIInfo{},
				CheckedAt:   time.Now().UnixMilli(),
			}
			var resp struct {
				OK       bool                  `json:"ok"`
				Snapshot agentsMachineSnapshot `json:"snapshot"`
			}
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := nodeMachineJSON(cctx, rm, http.MethodGet, "/api/node/agents", nil, &resp)
			cancel()
			if err != nil {
				s.Error = err.Error()
			} else if resp.OK {
				s = resp.Snapshot
				s.MachineID = rm.ID
				if rm.Name != "" {
					s.MachineName = rm.Name
				}
				s.Online = true
				s.CanLaunch = machineTerminalsSupported(rm)
			}
			results[idx+1] = s
		}(i, m)
	}
	wg.Wait()
	return results
}

// Hub endpoint: GET /api/agents/inventory
func handleAgentsInventory(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "machines": collectAgentsInventory(r.Context())})
}
