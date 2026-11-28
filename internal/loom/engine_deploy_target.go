package loom

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

type engineDeployOption struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Model     string `json:"model,omitempty"`
	Installed bool   `json:"installed"`
	Reason    string `json:"reason,omitempty"`
}

type engineDeployTarget struct {
	OK      bool                 `json:"ok"`
	Mode    string               `json:"mode"`
	Host    catalogHost          `json:"host"`
	Options []engineDeployOption `json:"options"`
}

func quickEngine(kind string) bool {
	return slices.Contains([]string{"llama.cpp", "vllm", "sglang", "mlx"}, kind)
}

func quickEngineModel(kind, size string) string {
	stem := "Qwen2.5-" + size + "-Instruct"
	switch kind {
	case "llama.cpp":
		return strings.ToLower(stem) + "-q4_k_m.gguf"
	case "mlx":
		return "mlx-community/" + stem + "-4bit"
	default:
		return "Qwen/" + stem
	}
}

func quickModelSize(kind, model string) string {
	if quickEngine(kind) {
		for _, size := range []string{"0.5B", "1.5B", "3B", "7B"} {
			if kind == "llama.cpp" && size == "7B" || kind != "llama.cpp" && size == "3B" || kind == "mlx" && size == "0.5B" {
				continue
			}
			if quickEngineModel(kind, size) == model {
				return size
			}
		}
	}
	return ""
}

func quickRecommendation(kind string, h catalogHost) string {
	memory := h.VRAMMiB
	size := "1.5B"
	switch kind {
	case "llama.cpp":
		if memory == 0 {
			memory = h.RAMMiB
		}
		switch {
		case memory >= 8*1024:
			size = "3B"
		case memory < 4*1024:
			size = "0.5B"
		}
	case "mlx":
		if h.RAMMiB >= 16*1024 {
			size = "7B"
		}
	default:
		switch {
		case memory >= 24*1024:
			size = "7B"
		case memory < 8*1024:
			size = "0.5B"
		}
	}
	return quickEngineModel(kind, size)
}

func quickLlamaBin() string {
	if bin := resolvedEngineBin(); isLlamaServerPath(bin) && !samePath(bin, ikCatalogBinary()) {
		return bin
	}
	if bin := prebuiltServerBin(); bin != "" {
		return bin
	}
	return llamaServerBin(llamacppRepoDir())
}

func quickTarget(host catalogHost, mode string, hasPython, hasUV, hasPython310 bool) engineDeployTarget {
	target := engineDeployTarget{OK: true, Mode: mode, Host: host, Options: []engineDeployOption{}}
	for _, item := range engineCatalogEntries() {
		if !quickEngine(item.ID) {
			continue
		}
		if mode != "ssh" {
			switch item.ID {
			case "llama.cpp":
				item.Installed = quickLlamaBin() != ""
			case "vllm":
				item.Installed = vllmInstalled()
			case "sglang":
				item.Installed = sglang.version() != ""
			case "mlx":
				item.Installed = mlx.version() != ""
			}
		}
		catalogCompatibility(&item, host, hasPython, hasUV, hasPython310)
		if item.RequirementNote == "" && (item.ID == "vllm" || item.ID == "sglang") && host.VRAMMiB > 0 && host.VRAMMiB < 4096 {
			item.RequirementNote = "memory"
		}
		if mode == "ssh" && host.OS != "linux" {
			item.RequirementNote = "ssh_linux"
		}
		option := engineDeployOption{Kind: item.ID, Name: item.Name, Reason: item.RequirementNote, Installed: item.Installed}
		if option.Reason == "" {
			option.Model = quickRecommendation(item.ID, host)
		}
		target.Options = append(target.Options, option)
	}
	return target
}

func localQuickTarget(mode string) engineDeployTarget {
	return quickTarget(detectCatalogHost(), mode, vllmHasTool("python3"), vllmHasTool("uv"), vllmHasTool("python3.10"))
}

// Fixed, read-only diagnostics using the same vendor queries and parsers as
// Machines. No package manager or login shell changes are involved.
func sshQuickTarget(ctx context.Context, m RemoteMachine) (engineDeployTarget, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	script := remotePathPreamble + remoteOutputStart + `uname -s
uname -m
awk '/^MemTotal:/ { print int($2/1024); exit }' /proc/meminfo 2>/dev/null || :
printf '\nLOOM-ENGINE-TOOLS\n'
for tool in python3 uv python3.10; do
 if command -v "$tool" >/dev/null 2>&1; then printf '%s\n' "$tool"; fi
done
`
	for _, q := range gpuQueries {
		script += "printf '\\n%s\\n' " + shellQuote(machineMetricsMarker+q.id) + "\n"
		script += shellQuote(q.name)
		for _, arg := range q.args {
			script += " " + shellQuote(arg)
		}
		script += " 2>/dev/null || :\n"
	}
	out, err := runMachineMetricsSSH(ctx, m, script)
	if err != nil {
		return engineDeployTarget{}, err
	}
	return parseSSHQuickTarget(string(out))
}

func parseSSHQuickTarget(output string) (engineDeployTarget, error) {
	info, rest, ok := strings.Cut(afterRemoteMarker(output), "LOOM-ENGINE-TOOLS")
	fields := strings.Fields(info)
	if !ok || len(fields) < 2 {
		return engineDeployTarget{}, errors.New("SSH hardware information unavailable")
	}
	os, arch := strings.ToLower(fields[0]), fields[1]
	switch arch {
	case "x86_64":
		arch = "amd64"
	case "aarch64":
		arch = "arm64"
	}
	tools, reports, _ := strings.Cut(rest, machineMetricsMarker)
	queries := strings.Split(reports, machineMetricsMarker)
	run := func(name string, args ...string) ([]byte, error) {
		for i, q := range gpuQueries {
			if name == q.name && slices.Equal(args, q.args) && i < len(queries) {
				id, data, _ := strings.Cut(queries[i], "\n")
				if id == q.id && strings.TrimSpace(data) != "" {
					return []byte(data), nil
				}
			}
		}
		return nil, errors.New("GPU query unavailable")
	}
	host := detectCatalogHostWithRunner(os, arch, run)
	if len(fields) > 2 {
		host.RAMMiB, _ = strconv.Atoi(fields[2])
	}
	available := strings.Fields(tools)
	return quickTarget(host, "ssh", slices.Contains(available, "python3"), slices.Contains(available, "uv"), slices.Contains(available, "python3.10")), nil
}

func handleEngineDeployTarget(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) || !usageVaultAccess(w) {
		return
	}
	machine := r.URL.Query().Get("machine")
	if machine == "" || machine == "local" {
		sendJSON(w, 200, localQuickTarget("local"))
		return
	}
	m, err := workspaceMachine(machine)
	var target engineDeployTarget
	if err == nil {
		if m.User != "" {
			target, err = sshQuickTarget(r.Context(), m)
		} else {
			err = nodeMachineJSON(r.Context(), m, http.MethodGet, nodeDeployPath, nil, &target)
		}
	}
	if err != nil || !target.OK {
		sendJSON(w, 502, map[string]any{"ok": false, "error": "engine target unavailable; check machine access and update its Loom Node"})
		return
	}
	sendJSON(w, 200, target)
}
