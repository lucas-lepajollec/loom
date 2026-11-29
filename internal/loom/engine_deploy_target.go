package loom

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type engineDeployOption struct {
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	Model       string   `json:"model,omitempty"`
	Installed   bool     `json:"installed"`
	Reason      string   `json:"reason,omitempty"`
	Directory   string   `json:"directory,omitempty"`
	Models      []string `json:"models,omitempty"`
	CPUFallback bool     `json:"cpu_fallback,omitempty"`
	Guide       string   `json:"guide,omitempty"`
	Command     string   `json:"command,omitempty"`
	Hint        string   `json:"hint,omitempty"`
	Port        int      `json:"port,omitempty"`
	Detected    bool     `json:"detected,omitempty"`
}

type engineDeployTarget struct {
	OK          bool                 `json:"ok"`
	Mode        string               `json:"mode"`
	Host        catalogHost          `json:"host"`
	Options     []engineDeployOption `json:"options"`
	InstallRoot string               `json:"install_root,omitempty"`
	tools       []string
}

func quickEngine(kind string) bool {
	return kind == prismEngineKind || guidedChildKind(kind) || slices.Contains([]string{"llama.cpp", "vllm", "sglang", "mlx"}, kind)
}

func quickEngineModel(kind, size string) string {
	stem := "Qwen2.5-" + size + "-Instruct"
	switch kind {
	case "llama.cpp", "ik_llama.cpp", "mistral.rs", "lemonade", "koboldcpp":
		return guidedGGUF[size].file
	case "ollama":
		return "qwen2.5:" + strings.ToLower(size)
	case "tabbyapi":
		if size == "small" {
			return "Qwen3-0.6B-exl3-8bpw-h8"
		}
		if size == "large" {
			return "Qwen3-4B-exl3-4bpw"
		}
		return ""
	case "mlx":
		return "mlx-community/" + stem + "-4bit"
	default:
		return "Qwen/" + stem
	}
}

func quickModelSizes(kind string) []string {
	switch kind {
	case "llama.cpp", "ik_llama.cpp", "koboldcpp", "ollama", "mistral.rs", "lemonade":
		return []string{"0.5B", "1.5B", "3B"}
	case "tabbyapi":
		return []string{"small", "large"}
	case "vllm", "sglang":
		return []string{"0.5B", "1.5B", "7B"}
	case "mlx":
		return []string{"1.5B", "7B"}
	}
	return nil
}

func quickModelSize(kind, model string) string {
	if kind == prismEngineKind {
		if _, ok := prismModelArtifact(model); ok {
			return model
		}
		return ""
	}
	for _, size := range quickModelSizes(kind) {
		if model == quickEngineModel(kind, size) {
			return size
		}
	}
	return ""
}

func quickRecommendation(kind string, h catalogHost) string {
	memory := h.VRAMMiB
	size := "1.5B"
	switch kind {
	case "tabbyapi":
		size = "small"
		if memory >= 8*1024 {
			size = "large"
		}
	case "llama.cpp", "ik_llama.cpp", "koboldcpp", "ollama", "mistral.rs", "lemonade":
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
	if bin := resolvedEngineBin(); isLlamaServerPath(bin) && engineInstallKindForBin(bin) != prismEngineKind && !samePath(bin, ikCatalogBinary()) {
		return bin
	}
	if dir := installedEngineDir("llama.cpp"); dir != "" {
		if bins := prebuiltServerBinsAt(filepath.Join(dir, "guided")); len(bins) != 0 {
			return bins[len(bins)-1]
		}
	}
	if bin := prebuiltServerBin(); bin != "" {
		return bin
	}
	if bin := llamaServerBin(llamacppRepoDir()); engineInstallKindForBin(bin) != prismEngineKind && !samePath(bin, ikCatalogBinary()) {
		return bin
	}
	return llamaServerBin(defaultRepoDir())
}

func quickTarget(host catalogHost, mode string, hasPython, hasUV, hasPython310 bool, tools ...string) engineDeployTarget {
	target := engineDeployTarget{OK: true, Mode: mode, Host: host, Options: []engineDeployOption{}, tools: tools}
	if mode != "ssh" {
		target.InstallRoot = defaultEngineInstallBase()
	}
	for _, item := range engineCatalogEntries() {
		item = guideCatalogEntry(item, host)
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
		recommendationHost := host
		switch {
		case guidedChildKind(item.ID):
			recipe, _ := selectGuidedRecipe(item.ID, host, tools, true)
			item.Installed = mode != "ssh" && guidedInstalled(item.ID, recipe)
			_, item.RequirementNote = selectGuidedRecipe(item.ID, host, tools, item.Installed)
			if recipe.backend == "cpu" {
				recommendationHost.VRAMMiB = 0
			}
			if item.RequirementNote == "" && (host.RAMMiB > 0 && host.RAMMiB < 2048 || item.ID == "tabbyapi" && host.VRAMMiB < 4096) {
				item.RequirementNote = "memory"
			}
		case !quickEngine(item.ID) && item.RequirementNote == "":
			item.RequirementNote = item.ID
		}
		if item.RequirementNote == "" && (item.ID == "vllm" || item.ID == "sglang") && host.VRAMMiB > 0 && host.VRAMMiB < 4096 {
			item.RequirementNote = "memory"
		}
		if mode == "ssh" && host.OS != "linux" {
			item.RequirementNote = "ssh_linux"
		}
		option := engineDeployOption{Kind: item.ID, Name: item.Name, Reason: item.RequirementNote, Installed: item.Installed,
			Guide: item.InstallGuide, Command: item.InstallCommand, Hint: item.InstallHint, Port: item.DefaultPort}
		if item.ID == prismEngineKind && option.Reason == "" {
			recipe, reason := prismRecipe(host, tools)
			option.Reason, option.CPUFallback = reason, recipe.backend == "cpu"
			if reason == "" {
				option.Model, option.Models = prismRecommendation(host, recipe.backend)
				if option.Model == "" {
					option.Reason = "memory"
				}
				option.Installed = mode != "ssh" && installedEngineDir(prismEngineKind) != ""
			}
		}
		if option.Reason == "" {
			if option.Kind != prismEngineKind {
				option.Model = quickRecommendation(item.ID, recommendationHost)
			}
			if mode != "ssh" {
				option.Directory = engineInstallBase(item.ID)
			}
		}
		if !item.Detect {
			option.Port = 0
		}
		target.Options = append(target.Options, option)
	}
	return target
}

func localQuickTarget(mode string) engineDeployTarget {
	host := detectCatalogHost()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	read := func(name string, args ...string) string {
		b, _ := hideCmd(exec.CommandContext(ctx, name, args...)).Output()
		return strings.TrimSpace(string(b))
	}
	if host.OS == "linux" {
		host.Glibc = strings.TrimPrefix(read("getconf", "GNU_LIBC_VERSION"), "glibc ")
	}
	if host.OS == "darwin" {
		host.MacOS = read("sw_vers", "-productVersion")
	}
	if slices.Contains(host.Accelerators, "CUDA") {
		host.NVIDIADriver, _, _ = strings.Cut(read("nvidia-smi", "--query-gpu=driver_version", "--format=csv,noheader"), "\n")
		if _, tail, ok := strings.Cut(read("nvidia-smi"), "CUDA Version:"); ok {
			if fields := strings.Fields(tail); len(fields) > 0 {
				host.CUDA = fields[0]
			}
		}
		host.CUDARuntimes = localCUDARuntimeMajors(ctx)
	}
	var tools []string
	for _, name := range []string{"git", "cmake", "tar", "zstd", "uv", "nvcc", "python3.12"} {
		if vllmHasTool(name) {
			tools = append(tools, name)
		}
	}
	if vllmHasTool("c++") || vllmHasTool("clang++") || vllmHasTool("g++") || host.OS == "windows" && vllmHasTool("cl") {
		tools = append(tools, "cxx")
	}
	if host.OS == "linux" && hasVulkanLib() {
		tools = append(tools, "vulkan")
	}
	return quickTarget(host, mode, vllmHasTool("python3"), vllmHasTool("uv"), vllmHasTool("python3.10"), tools...)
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
for tool in python3 uv python3.10 python3.12 git cmake tar zstd nvcc; do
 if command -v "$tool" >/dev/null 2>&1; then printf '%s\n' "$tool"; fi
done
if command -v c++ >/dev/null 2>&1 || command -v clang++ >/dev/null 2>&1 || command -v g++ >/dev/null 2>&1; then printf 'cxx\n'; fi
if ldconfig -p 2>/dev/null | grep -q 'libvulkan\.so\.1'; then printf 'vulkan\n'; fi
printf 'install_root=%s\n' "$HOME/.local/share/loom-node/engine-installs"
getconf GNU_LIBC_VERSION 2>/dev/null | awk '$1 == "glibc" { print "glibc=" $2 }'
nvidia-smi --query-gpu=driver_version --format=csv,noheader 2>/dev/null | awk 'NR == 1 { print "driver=" $1 }'
nvidia-smi 2>/dev/null | awk '/CUDA Version:/ { sub(/.*CUDA Version:[ ]*/, ""); print "cuda=" $1; exit }'
` + cudaRuntimeProbe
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
	for _, tool := range available {
		if value, ok := strings.CutPrefix(tool, "glibc="); ok {
			host.Glibc = value
		}
		if value, ok := strings.CutPrefix(tool, "cuda="); ok {
			host.CUDA = value
		}
		if value, ok := strings.CutPrefix(tool, "driver="); ok {
			host.NVIDIADriver = value
		}
		if value, ok := strings.CutPrefix(tool, "cudart="); ok && value != "" {
			host.CUDARuntimes = append(host.CUDARuntimes, value)
		}
	}
	target := quickTarget(host, "ssh", slices.Contains(available, "python3"), slices.Contains(available, "uv"), slices.Contains(available, "python3.10"), available...)
	for _, line := range strings.Split(tools, "\n") {
		if path, ok := strings.CutPrefix(line, "install_root="); ok && validInstallPath(path, false) {
			target.InstallRoot = path
		}
	}
	return target, nil
}

// The main control plane owns the UI links and commands. A paired node
// supplies hardware and readiness, and may still be on the original API.
func normalizeNodeDeployOptions(target *engineDeployTarget) {
	options := make([]engineDeployOption, 0, len(target.Options))
	for _, item := range engineCatalogEntries() {
		item = guideCatalogEntry(item, target.Host)
		i := slices.IndexFunc(target.Options, func(o engineDeployOption) bool { return o.Kind == item.ID })
		option := engineDeployOption{Kind: item.ID, Name: item.Name, Reason: "node_version"}
		if i >= 0 {
			option = target.Options[i]
			option.Name = item.Name
			option.Models = slices.DeleteFunc(option.Models, func(model string) bool { return quickModelSize(item.ID, model) == "" })
			if option.Model != "" && quickModelSize(item.ID, option.Model) == "" {
				option.Model, option.Reason = "", "platform"
			}
		}
		option.Guide, option.Command, option.Hint = item.InstallGuide, item.InstallCommand, item.InstallHint
		if !item.Detect || option.Port != item.DefaultPort {
			option.Port, option.Detected = 0, false
		}
		options = append(options, option)
	}
	target.Options, target.Mode = options, "node"
}

func handleEngineDeployTarget(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) || !usageVaultAccess(w) {
		return
	}
	machine := r.URL.Query().Get("machine")
	if machine == "" || machine == "local" {
		sendJSON(w, 200, quickTargetWithDetection(r.Context(), "local"))
		return
	}
	m, err := workspaceMachine(machine)
	var target engineDeployTarget
	if err == nil {
		if m.User != "" {
			target, err = sshQuickTarget(r.Context(), m)
		} else {
			err = nodeMachineJSON(r.Context(), m, http.MethodGet, nodeDeployPath, nil, &target)
			if err == nil {
				normalizeNodeDeployOptions(&target)
			}
		}
	}
	if err != nil || !target.OK {
		sendJSON(w, 502, map[string]any{"ok": false, "error": "engine target unavailable; check machine access and update its Loom Node"})
		return
	}
	sendJSON(w, 200, target)
}
