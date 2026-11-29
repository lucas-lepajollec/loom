package loom

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func prismRecipe(h catalogHost, tools []string) (guidedRecipe, string) {
	var asset string
	backend, binary := "cpu", "llama-server"
	arch := "x64"
	if h.Arch == "arm64" {
		arch = "arm64"
	} else if h.Arch != "amd64" {
		return guidedRecipe{}, "platform"
	}
	cuda := ""
	if h.VRAMMiB >= 4096 && versionAtLeast(h.NVIDIACap, 8, 0) {
		cuda = prismCUDAArchive(h)
	}
	switch h.OS {
	case "linux":
		if versionAtLeast(h.Glibc, 2, 39) {
			asset = "ubuntu-" + arch
			if arch == "x64" && cuda != "" {
				asset, backend = "linux-cuda-"+cuda+"-x64", "cuda"
			}
		}
	case "darwin":
		asset = "macos-" + arch
		if arch == "arm64" {
			backend = "metal"
		}
	case "windows":
		binary += ".exe"
		asset = "win-cpu-" + arch
		if arch == "x64" && (cuda == "13.3" || cuda == "12.4") {
			asset, backend = "win-cuda-"+cuda+"-x64", "cuda"
		}
		if arch == "arm64" && cuda == "13.3" && versionAtLeast(h.CUDA, 13, 4) {
			asset, backend = "win-cuda-13.4-arm64", "cuda"
		}
	default:
		return guidedRecipe{}, "platform"
	}
	if cuda != "" && backend == "cpu" && h.OS == "linux" && slices.Contains(tools, "nvcc") && slices.Contains(tools, "git") && slices.Contains(tools, "cmake") && slices.Contains(tools, "cxx") {
		return guidedRecipe{variant: prismRevision + "-cuda", backend: "cuda"}, ""
	}
	if a := prismReleaseAssets[asset]; a.file != "" {
		assets := []guidedArtifact{a}
		if h.OS == "windows" && backend == "cuda" {
			assets = append(assets, prismReleaseAssets["cudart-llama-bin-"+asset])
		}
		return releaseRecipe(prismTag+"-"+asset, binary, backend, assets...), ""
	}
	if !slices.Contains(tools, "git") || !slices.Contains(tools, "cmake") || !slices.Contains(tools, "cxx") {
		return guidedRecipe{}, "ik_tools"
	}
	return guidedRecipe{variant: prismRevision + "-" + backend, backend: backend}, ""
}

// prismCUDAArchive picks the CUDA build to download. nvidia-smi reports the
// newest CUDA the driver supports, not the runtime installed, so an archive
// matching an installed runtime comes first; otherwise the newest one the
// driver accepts (its runtime is then fetched next to the engine on Linux).
// CUDA minor version compatibility lets a 13.x build run on any 13.x driver.
func prismCUDAArchive(h catalogHost) string {
	driver := func(major, minor, version int) bool {
		return versionAtLeast(h.CUDA, major, minor) || h.CUDA == "" && versionAtLeast(h.NVIDIADriver, version, 0)
	}
	cuda13, cuda128 := driver(13, 0, 580), driver(12, 8, 570)
	cuda124 := !versionAtLeast(h.NVIDIACap, 12, 0) && driver(12, 4, 550)
	has := func(major string) bool { return slices.Contains(h.CUDARuntimes, major) }
	switch {
	case has("13") && cuda13:
		return "13.3"
	case has("12") && cuda128:
		return "12.8"
	case has("12") && cuda124:
		return "12.4"
	case cuda13:
		return "13.3"
	case cuda128:
		return "12.8"
	case cuda124:
		return "12.4"
	}
	return ""
}

func prismRecommendation(host catalogHost, backend string) (string, []string) {
	memory := host.RAMMiB
	size, quant := "4", "PTQ1_0"
	switch backend {
	case "cuda":
		memory = host.VRAMMiB
		if memory >= 10240 {
			size = "27"
		} else if memory >= 6144 {
			size = "9"
		}
	case "metal":
		quant = "PQ2_0"
		if memory >= 16384 {
			size = "27"
		} else if memory >= 8192 {
			size = "9"
		}
	default:
		if memory >= 12288 {
			size = "27"
		} else if memory >= 8192 {
			size = "9"
		}
	}
	if memory < 4096 {
		return "", nil
	}
	key := size + "-" + quant
	model := prismModels[key].file
	if a := prismModels[key+"-mtp"]; a.file != "" {
		return model, []string{model, a.file}
	}
	return model, []string{model}
}

func prismModelArtifact(name string) (guidedArtifact, bool) {
	for _, a := range prismModels {
		if a.file == name {
			return a, true
		}
	}
	return guidedArtifact{}, false
}

func installPrism(ctx context.Context, host catalogHost, tools []string, progress engineDeployProgress) (string, error) {
	recipe, reason := prismRecipe(host, tools)
	if reason != "" {
		return "", errors.New(reason)
	}
	if len(recipe.assets) > 0 {
		dir, err := installGuidedRelease(ctx, prismEngineKind, recipe, progress)
		if err != nil {
			return "", fmt.Errorf("install: %w", err)
		}
		bin := resolveGuidedBinary(dir, recipe.binary)
		if host.OS == "linux" && recipe.backend == "cuda" {
			if err := ensureCUDARuntime(ctx, bin, progress); err != nil {
				return "", err
			}
		}
		if err := verifyGPUBuild(bin, recipe.backend); err != nil {
			return "", fmt.Errorf("install: %w", err)
		}
		return bin, nil
	}
	dir := filepath.Join(guidedEngineDir(prismEngineKind), recipe.variant)
	progress.phase("installing")
	if bin := llamaServerBin(dir); bin != "" && regularFile(filepath.Join(dir, "loom-build-backend")) {
		return bin, nil
	}
	if err := checkoutGuidedSource(ctx, dir, prismRepo+".git", prismRevision); err != nil {
		return "", errors.New("install")
	}
	plan := buildPlanFor(recipe.backend)
	if err := buildGuidedLlama(ctx, dir, plan); err != nil {
		return "", errors.New("install")
	}
	if err := os.WriteFile(filepath.Join(dir, "loom-build-backend"), []byte(plan.backend), 0o600); err != nil {
		return "", errors.New("install")
	}
	return llamaServerBin(dir), nil
}

func prismPresetValues(model, backend string, reasoning bool) map[string]string {
	values := map[string]string{
		// One slot: every parallel slot reserves its own KV cache, and four
		// 32K slots of a 27B do not fit next to its weights on a 16 GB GPU.
		"MODEL": model, "CTX": "32768", "NP": "1", "NGL": "99", "REASONING": "on", "TEMP": "1.0", "TOP_P": "0.95", "TOP_K": "20", "MIN_P": "0",
		"EXTRA_ARGS": "--flash-attn on --jinja",
	}
	if backend == "cpu" {
		values["NGL"] = "0"
	}
	if !reasoning {
		values["REASONING"], values["TEMP"], values["TOP_P"], values["PRESENCE_PENALTY"] = "off", "0.7", "0.8", "1.5"
	}
	if strings.HasSuffix(model, "-mtp.gguf") {
		values["EXTRA_ARGS"] += " --spec-type draft-mtp --spec-draft-n-min 0 --spec-draft-n-max 3 --spec-draft-p-min 0.1"
	}
	return values
}

func rememberGuidedModelDir(dir string) {
	_ = saveExtraModelDirs(append(declaredModelDirs(), filepath.Join(dir, "models")))
}

func rememberPrismPresets(bin, model, backend string, values map[string]string) {
	for _, reasoning := range []bool{true, false} {
		suffix := "-direct"
		label := " · Direct"
		options := prismPresetValues(model, backend, false)
		if reasoning {
			suffix, label, options = "-thinking", " · Thinking", values
		}
		id := "bonsai-" + connectionID(model)[:12] + suffix
		if _, err := ReadPreset(id); errors.Is(err, os.ErrNotExist) {
			options["BIN"] = bin
			if _, err := SavePreset(id, strings.TrimSuffix(filepath.Base(model), ".gguf")+label, formatEnv(options)); err != nil {
				continue
			}
		}
		if reasoning {
			_ = putStr(bkState, "active_preset", id)
		}
	}
}
