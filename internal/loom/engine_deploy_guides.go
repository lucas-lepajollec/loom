package loom

import (
	"context"
	"errors"
	"time"
)

// All guide commands are displayed for the operator to run on the target.
// The deployment handlers run only the pinned recipes.
func guideCatalogEntry(item catalogEntry, host catalogHost) catalogEntry {
	switch item.ID {
	case "ollama":
		item.InstallGuide, item.InstallHint, item.InstallCommand = "https://docs.ollama.com/", "ollama", "ollama pull qwen2.5:0.5b"
	case "koboldcpp":
		item.InstallGuide, item.InstallHint, item.InstallCommand = "https://github.com/LostRuins/koboldcpp/releases", "koboldcpp", "./koboldcpp --model ./model.gguf --host 127.0.0.1 --port 5001 --skiplauncher"
		if host.OS == "windows" {
			item.InstallCommand = `.\koboldcpp.exe --model .\model.gguf --host 127.0.0.1 --port 5001 --skiplauncher`
		}
	case "ik_llama.cpp":
		item.InstallGuide, item.InstallHint, item.InstallCommand = ikBackendURL, "ik_llama.cpp", "./llama-server -m ./model.gguf --host 127.0.0.1 --port 8080"
		if host.OS == "windows" {
			item.InstallCommand = `.\llama-server.exe -m .\model.gguf --host 127.0.0.1 --port 8080`
		}
	case "tabbyapi":
		item.InstallGuide, item.InstallHint, item.InstallCommand = "https://github.com/theroyallab/tabbyAPI/wiki/01.-Getting-started", "tabbyapi", "./start.sh"
		if host.OS == "windows" {
			item.InstallCommand = `.\start.bat`
		}
	case "mistral.rs":
		item.InstallGuide, item.InstallCommand = "https://github.com/EricLBuehler/mistral.rs#installation", "mistralrs serve --host 127.0.0.1 --port 1234 -m Qwen/Qwen2.5-0.5B-Instruct"
	case "lemonade":
		item.InstallGuide, item.InstallHint, item.InstallCommand = "https://github.com/lemonade-sdk/lemonade/releases", "lemonade", "lemonade pull Qwen3-0.6B-GGUF"
	case "lmstudio":
		item.InstallGuide, item.InstallHint, item.InstallCommand = "https://lmstudio.ai/docs/developer/core/headless", "lmstudio", "lms daemon up\nlms get qwen2.5-0.5b-instruct\nlms load\nlms server start --port 1234"
	case "exo":
		item.InstallCommand = "uv run exo"
		if host.OS == "darwin" {
			item.InstallCommand = "open -a EXO"
		}
	case "strata":
		item.InstallCommand = "strata launch"
	case "basalt":
		item.InstallCommand = "basalt serve --config basalt_config.json"
		if host.OS == "windows" {
			item.InstallCommand = `.\basalt.exe serve --config basalt_config.json`
		}
		if host.OS == "darwin" && host.Arch == "arm64" {
			item.InstallGuide, item.InstallHint = basaltMLXInstall, "basalt_mlx"
			item.InstallCommand = "basalt serve --model mlx-community/Qwen3.5-4B-4bit --rest"
		}
	case "ktransformers":
		item.InstallCommand = "ktransformers --model_path deepseek-ai/DeepSeek-V2-Lite-Chat --gguf_path ./DeepSeek-V2-Lite-Chat-GGUF --port 10002"
	case "llama.cpp":
		item.InstallGuide = "https://github.com/ggml-org/llama.cpp/releases"
	case "vllm":
		item.InstallGuide = "https://docs.vllm.ai/en/stable/getting_started/installation/gpu/"
	case "sglang":
		item.InstallGuide = "https://docs.sglang.io/docs/get-started/install"
	case "mlx":
		item.InstallGuide = "https://github.com/ml-explore/mlx-lm/blob/main/mlx_lm/SERVER.md"
	}
	return item
}

func guidedManualPort(kind string) int {
	for _, item := range engineCatalogEntries() {
		if item.ID == kind && item.Detect {
			return item.DefaultPort
		}
	}
	return 0
}

func quickTargetWithDetection(ctx context.Context, mode string) engineDeployTarget {
	target := localQuickTarget(mode)
	items := engineCatalogEntries()
	probes := probeCatalogServices(ctx, items, ownedEngineBase)
	for i := range target.Options {
		option := &target.Options[i]
		if option.Reason == "" {
			continue
		}
		for j, probe := range probes {
			if items[j].ID == option.Kind && probe.Kind == option.Kind {
				option.Detected = true
				break
			}
		}
	}
	return target
}

func manualGuidedEngine(ctx context.Context, kind, model string) (*engineNode, error) {
	port := guidedManualPort(kind)
	if port == 0 || model != "" && !validDetectedModel(model) {
		return nil, errors.New("detect")
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	n, err := prepareDirectEngine(ctx, ownedEngineBase(port), "", model)
	if err != nil || n.Kind != kind || !validDetectedModel(n.Model) {
		return nil, errors.New("detect")
	}
	return n, nil
}
