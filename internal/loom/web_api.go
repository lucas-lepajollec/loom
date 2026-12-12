// web_api.go — core REST handlers (/api/ping, /api/status, GPU probes, MCP).
package loom

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/resources"
)

// procBoot marks the startup timestamp of this process so the UI can detect restarts.
var procBoot = time.Now().UnixMilli()

func handlePing(w http.ResponseWriter, r *http.Request) {
	host, _ := os.Hostname()
	sendJSON(w, 200, map[string]any{"ok": true, "service": "loom", "version": Version, "hostname": host})
}

func handleStatus(w http.ResponseWriter, r *http.Request) {
	host, _ := os.Hostname()
	sendJSON(w, 200, map[string]any{
		"ok":       true,
		"version":  Version,
		"hostname": host,
		"warn":     appWarning(),
		"boot":     procBoot,
	})
}

// liveGPUs reads real-time GPU/VRAM metrics (NVIDIA first, then AMD/ROCm).
func liveGPUs() []map[string]any {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return liveGPUsWithRunner(gpuRunner(ctx))
}

type gpuCommandRunner func(string, ...string) ([]byte, error)

var gpuQueries = []struct {
	id, name string
	args     []string
}{
	{"nvidia", "nvidia-smi", []string{"--query-gpu=name,memory.used,memory.total,utilization.gpu,temperature.gpu", "--format=csv,noheader,nounits"}},
	{"amd-static", "amd-smi", []string{"static", "--json"}},
	{"amd-metric", "amd-smi", []string{"metric", "--json"}},
	{"rocm", "rocm-smi", []string{"--showproductname", "--showmeminfo", "vram", "--showuse", "--showtemp", "--json"}},
}

func gpuRunner(ctx context.Context) gpuCommandRunner {
	return func(name string, args ...string) ([]byte, error) {
		cmd := hideCmd(exec.CommandContext(ctx, name, args...))
		cmd.WaitDelay = 100 * time.Millisecond
		return cmd.Output()
	}
}

func liveGPUsWithRunner(run gpuCommandRunner) []map[string]any {
	out, err := run(gpuQueries[0].name, gpuQueries[0].args...)
	gpus := parseNvidiaGPUs(out, err)
	if len(gpus) == 0 {
		gpus = amdVramGPUsWithRunner(run)
	}
	if len(gpus) == 0 {
		gpus = rocmVramGPUsWithRunner(run)
	}
	if gpus == nil {
		gpus = []map[string]any{}
	}
	return gpus
}

func parseNvidiaGPUs(out []byte, err error) []map[string]any {
	gpus := []map[string]any{}
	if err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			parts := strings.Split(line, ",")
			if len(parts) != 5 {
				continue
			}
			for i := range parts {
				parts[i] = strings.TrimSpace(parts[i])
			}
			used, _ := strconv.Atoi(parts[1])
			total, _ := strconv.Atoi(parts[2])
			util, _ := strconv.Atoi(parts[3])
			temp, _ := strconv.Atoi(parts[4])
			gpus = append(gpus, map[string]any{
				"name": parts[0], "used": used, "total": total, "util": util, "temp": temp,
			})
		}
	}
	return gpus
}

func handleRam(w http.ResponseWriter, r *http.Request) {
	used, total := ramUsageMB()
	sendJSON(w, 200, map[string]any{"used": used, "total": total})
}

func localIP() string {
	conn, err := net.Dial("udp", "1.1.1.1:80")
	if err != nil {
		return ""
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil {
		return addr.IP.String()
	}
	return ""
}

// ---- MCP server management handlers ----

func handleMCP(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	respondMCPStatus(w, nil)
}

func respondMCPStatus(w http.ResponseWriter, fields map[string]any) {
	w.Header().Set("Cache-Control", "no-store")
	list, err := mcpMgr.Status()
	if err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if fields == nil {
		fields = make(map[string]any)
	}
	fields["ok"] = true
	fields["servers"] = list
	sendJSON(w, 200, fields)
}

type mcpSaveReq struct {
	Name         string            `json:"name"`
	Type         string            `json:"type,omitempty"`
	Command      string            `json:"command,omitempty"`
	Args         []string          `json:"args,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	URL          string            `json:"url,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	Enabled      *bool             `json:"enabled,omitempty"`
	Exposure     string            `json:"exposure,omitempty"`
	Description  *string           `json:"description,omitempty"`
	CreateOnly   bool              `json:"create_only,omitempty"`
	ExposureOnly bool              `json:"exposure_only,omitempty"`
}

func handleMCPSave(w http.ResponseWriter, r *http.Request) {
	var req mcpSaveReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	cfg := MCPServerConfig{
		Type:     req.Type,
		Command:  strings.TrimSpace(req.Command),
		Args:     req.Args,
		Env:      req.Env,
		URL:      strings.TrimSpace(req.URL),
		Headers:  req.Headers,
		Enabled:  enabled,
		Exposure: req.Exposure,
	}
	if req.Description != nil {
		cfg.Description = strings.TrimSpace(*req.Description)
	}
	if cfg.URL != "" && !resources.ValidMCPURL(cfg.URL) {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "expected an HTTP(S) URL without embedded credentials"})
		return
	}
	opts := mcpSaveOptions{createOnly: req.CreateOnly, preserveExisting: true, exposureOnly: req.ExposureOnly, enabled: req.Enabled, description: req.Description}
	if err := setMCPServer(req.Name, cfg, opts); err != nil {
		code := http.StatusBadRequest
		if err == errMCPAdoptConflict {
			code = http.StatusConflict
		}
		sendJSON(w, code, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	respondMCPStatus(w, nil)
}

func handleMCPDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := DeleteMCPServer(req.Name); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

func handleMCPToggle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		On   bool   `json:"on"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := SetMCPServerEnabled(req.Name, req.On); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	respondMCPStatus(w, nil)
}

func handleMCPTool(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		Tool string `json:"tool"`
		On   bool   `json:"on"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := SetMCPToolEnabled(req.Name, req.Tool, req.On); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	respondMCPStatus(w, nil)
}

func handleMCPTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	servers, err := LoadMCPConfig()
	if err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	cfg, ok := servers[req.Name]
	if !ok || !cfg.Enabled {
		respondMCPStatus(w, nil)
		return
	}
	mcpInvalidate(req.Name)
	started := time.Now()
	mcpMgr.Ensure(req.Name, cfg)
	respondMCPStatus(w, map[string]any{"latency_ms": time.Since(started).Milliseconds()})
}
