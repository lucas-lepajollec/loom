package loom

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	ikGuidedRevision    = "c9643aeba313e38bf49d03596c0c14484b2021f9"
	tabbyGuidedRevision = "220bcaaa04cd3ac13a4fc06eff0e99016e5ecb38"
)

func guidedChildKind(kind string) bool {
	switch kind {
	case "ollama", "koboldcpp", "ik_llama.cpp", "tabbyapi", "mistral.rs", "lemonade":
		return true
	}
	return false
}

type guidedRecipe struct {
	variant, binary, backend string
	assets                   []guidedArtifact
}

func releaseRecipe(variant, binary, backend string, assets ...guidedArtifact) guidedRecipe {
	if slices.ContainsFunc(assets, func(a guidedArtifact) bool { return a.file == "" }) {
		return guidedRecipe{}
	}
	return guidedRecipe{variant, binary, backend, assets}
}

func selectGuidedRecipe(kind string, host catalogHost, tools []string, installed bool) (guidedRecipe, string) {
	recipe := guidedRecipe{}
	has := func(name string) bool { return slices.Contains(tools, name) }
	if host.Arch != "amd64" && host.Arch != "arm64" {
		return recipe, "platform"
	}
	osArch := host.OS + "-" + host.Arch
	switch kind {
	case "ik_llama.cpp":
		if !slices.Contains([]string{"linux", "darwin", "windows"}, host.OS) {
			break
		}
		if !installed && (!has("git") || !has("cmake") || !has("cxx")) {
			return recipe, "ik_tools"
		}
		recipe.variant = ikGuidedRevision
	case "tabbyapi":
		if host.OS != "linux" || host.Arch != "amd64" || !versionAtLeast(host.Glibc, 2, 28) ||
			!versionAtLeast(host.NVIDIADriver, 570, 0) || !versionAtLeast(host.NVIDIACap, 8, 0) {
			return recipe, "tabby_cuda"
		}
		if !installed && (!has("git") || !has("uv") && !has("python3.12")) {
			return recipe, "tabby_tools"
		}
		recipe = guidedRecipe{variant: tabbyGuidedRevision, binary: "bin/python"}
	case "ollama":
		var assets []guidedArtifact
		bin := "ollama"
		switch host.OS {
		case "linux":
			if !installed && (!has("tar") || !has("zstd")) {
				return recipe, "ollama_tools"
			}
			bin = "bin/ollama"
			assets = append(assets, ollamaGuidedAssets["ollama-linux-"+host.Arch+".tar.zst"])
			if host.Arch == "amd64" && slices.Contains(host.Accelerators, "ROCm") {
				assets = append(assets, ollamaGuidedAssets["ollama-linux-amd64-rocm.tar.zst"])
				osArch += "-rocm"
			}
		case "darwin":
			if !versionAtLeast(host.MacOS, 14, 0) {
				return recipe, "macos_14"
			}
			assets = append(assets, ollamaGuidedAssets["ollama-darwin.tgz"])
		case "windows":
			bin += ".exe"
			assets = append(assets, ollamaGuidedAssets["ollama-windows-"+host.Arch+".zip"])
			if host.Arch == "amd64" && slices.Contains(host.Accelerators, "ROCm") {
				assets = append(assets, ollamaGuidedAssets["ollama-windows-amd64-rocm.zip"])
				osArch += "-rocm"
			}
		}
		if len(assets) > 0 {
			recipe = releaseRecipe(ollamaGuidedVersion+"-"+osArch, bin, "", assets...)
		}
	case "koboldcpp":
		file, backend := "", "cpu"
		if host.OS == "darwin" && host.Arch == "arm64" {
			file, backend = "koboldcpp-mac-arm64", "metal"
		} else if host.Arch == "amd64" && (host.OS == "linux" || host.OS == "windows") {
			if host.OS == "linux" && !versionAtLeast(host.Glibc, 2, 28) {
				return recipe, "glibc_228"
			}
			prefix, ext := "koboldcpp-linux-x64", ""
			if host.OS == "windows" {
				prefix, ext = "koboldcpp", ".exe"
			}
			file = prefix + "-oldpc" + ext
			if versionAtLeast(host.NVIDIADriver, 580, 0) && versionAtLeast(host.NVIDIACap, 7, 5) {
				file, backend = prefix+ext, "cuda"
			} else if slices.Contains(host.Accelerators, "CUDA") && versionAtLeast(host.NVIDIADriver, 470, 0) {
				backend = "cuda"
			} else if slices.Contains(host.Accelerators, "ROCm") && has("vulkan") {
				file, backend = prefix+"-nocuda"+ext, "vulkan"
			}
		}
		recipe = releaseRecipe(koboldGuidedVersion+"-"+file, file, backend, koboldGuidedAssets[file])
	case "mistral.rs":
		file, bin, backend := "", "mistralrs", "cpu"
		switch host.OS {
		case "darwin":
			if host.Arch == "arm64" {
				if !versionAtLeast(host.MacOS, 15, 0) {
					return recipe, "macos_15"
				}
				file, backend = "mistralrs-metal-aarch64-apple-darwin.tar.gz", "metal"
			}
		case "windows":
			if host.Arch == "amd64" {
				file, bin = "mistralrs-cpu-x86_64-pc-windows-msvc.zip", "mistralrs.exe"
			}
		case "linux":
			if !versionAtLeast(host.Glibc, 2, 35) {
				return recipe, "glibc_235"
			}
			arch := "x86_64"
			file = "mistralrs-cpu-x86_64-unknown-linux-gnu.tar.gz"
			if host.Arch == "arm64" {
				arch, file = "aarch64", "mistralrs-cpu-aarch64-unknown-linux-gnu-v8_0.tar.gz"
			}
			sm := strings.ReplaceAll(host.NVIDIACap, ".", "")
			cuda := "128"
			if sm == "121" {
				cuda = "129"
			}
			gpuFile := "mistralrs-cuda" + cuda + "-sm" + sm + "-" + arch + "-unknown-linux-gnu.tar.gz"
			if mistralGuidedAssets[gpuFile].file != "" && versionAtLeast(host.NVIDIADriver, 575, 0) {
				file, backend = gpuFile, "cuda"
			}
		}
		recipe = releaseRecipe(mistralGuidedVersion+"-"+file, bin, backend, mistralGuidedAssets[file])
	case "lemonade":
		suffix, bin, backend := "", "lemond", "cpu"
		switch osArch {
		case "linux-amd64", "linux-arm64":
			if !versionAtLeast(host.Glibc, 2, 39) {
				return recipe, "glibc_239"
			}
			suffix = "ubuntu-x64.tar.gz"
			if host.Arch == "arm64" {
				suffix = "ubuntu-arm64.tar.gz"
			}
		case "windows-amd64":
			suffix, bin = "windows-x64.zip", "lemond.exe"
		case "darwin-arm64":
			if !versionAtLeast(host.MacOS, 15, 0) {
				return recipe, "macos_15"
			}
			suffix, backend = "macos-arm64.tar.gz", "metal"
		}
		recipe = releaseRecipe(lemonadeGuidedVersion+"-"+osArch, bin, backend, lemonadeGuidedAssets["lemonade-embeddable-"+strings.TrimPrefix(lemonadeGuidedVersion, "v")+"-"+suffix])
	}
	if recipe.variant == "" {
		return recipe, "platform"
	}
	return recipe, ""
}

func versionAtLeast(version string, major, minor int) bool {
	parts := strings.Split(version, ".")
	first, err := strconv.Atoi(parts[0])
	if err != nil || first < major {
		return false
	}
	if first > major || minor == 0 {
		return true
	}
	if len(parts) < 2 {
		return false
	}
	second, err := strconv.Atoi(parts[1])
	return err == nil && second >= minor
}

func guidedInstalled(kind string, recipe guidedRecipe) bool {
	switch kind {
	case "ik_llama.cpp":
		dir := filepath.Join(guidedEngineDir(kind), ikGuidedRevision)
		return regularFile(filepath.Join(dir, "loom-build-backend")) && llamaServerBin(dir) != ""
	case "tabbyapi":
		dir := filepath.Join(guidedEngineDir(kind), tabbyGuidedRevision)
		return regularFile(filepath.Join(dir, "ready")) && regularFile(filepath.Join(dir, "venv", "bin", "python"))
	default:
		return recipe.variant != "" && resolveGuidedBinary(filepath.Join(guidedEngineDir(kind), recipe.variant), recipe.binary) != ""
	}
}
