package loom

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func installGuidedIK(ctx context.Context, progress engineDeployProgress) (string, string, string, error) {
	dir := filepath.Join(guidedEngineDir("ik_llama.cpp"), ikGuidedRevision)
	marker := filepath.Join(dir, "loom-build-backend")
	if bin := llamaServerBin(dir); bin != "" {
		if backend, err := os.ReadFile(marker); err == nil {
			return bin, dir, string(backend), nil
		}
	}
	if err := reserveLcJob("install-custom"); err != nil {
		return "", "", "", err
	}
	defer finishLcJob()
	progress.phase("installing")
	err := checkoutGuidedSource(ctx, dir, ikBackendURL+".git", ikGuidedRevision)
	plan := buildPlanFor("cpu")
	if err == nil && runtime.GOOS != "windows" {
		plan = detectBuildPlan()
	}
	if err == nil {
		err = buildGuidedLlama(ctx, dir, plan)
	}
	bin := llamaServerBin(dir)
	if err == nil && bin == "" {
		err = errors.New("build executable missing")
	}
	if err == nil {
		err = os.WriteFile(marker, []byte(plan.backend), 0o600)
	}
	if err != nil {
		lcFail(errors.New("guided ik_llama.cpp build failed or was interrupted"))
		return "", "", "", err
	}
	lcDone("ik_llama.cpp built")
	return bin, dir, plan.backend, nil
}

func buildGuidedLlama(ctx context.Context, dir string, plan buildPlan) error {
	plan.jobs = min(plan.jobs, 2)
	return buildLlamacppWith(dir, plan, true, func(_, dir, env, bin, _ string, args ...string) error {
		return guidedCommand(ctx, dir, strings.Split(env, "\x00"), bin, args...).Run()
	})
}

var tabbyCUDAWheels = []guidedArtifact{
	{
		file:   "torch-2.9.0+cu128-cp312-cp312-manylinux_2_28_x86_64.whl",
		url:    "https://download.pytorch.org/whl/cu128/torch-2.9.0%2Bcu128-cp312-cp312-manylinux_2_28_x86_64.whl",
		sha256: "87c62d3b95f1a2270bd116dbd47dc515c0b2035076fbb4a03b4365ea289e89c4",
	},
	guidedRelease("turboderp-org/exllamav3", "v1.6.7", "exllamav3-1.6.7+cu128.torch2.9.0-cp312-cp312-linux_x86_64.whl", "206f1e2973db73472909d3db4e08441998cb01017bb45cdb7062424d89c2f943", 0),
}

func installGuidedTabby(ctx context.Context, progress engineDeployProgress) (string, string, error) {
	root := filepath.Join(guidedEngineDir("tabbyapi"), tabbyGuidedRevision)
	source, venv := filepath.Join(root, "source"), filepath.Join(root, "venv")
	python := filepath.Join(venv, "bin", "python")
	marker := filepath.Join(root, "ready")
	if regularFile(marker) && regularFile(python) && regularFile(filepath.Join(source, "main.py")) {
		return python, source, nil
	}
	progress.phase("installing")
	if err := checkoutGuidedSource(ctx, source, "https://github.com/theroyallab/tabbyAPI.git", tabbyGuidedRevision); err != nil {
		return "", "", err
	}
	var pip []string
	pipBin := python
	if uv, err := lifecycleLookPath("uv"); err == nil {
		if !regularFile(python) {
			if err := runGuidedCommand(ctx, root, uv, "venv", "--python", "3.12", venv); err != nil {
				return "", "", err
			}
		}
		pipBin, pip = uv, []string{"pip", "install", "--python", python}
	} else {
		if err := runGuidedCommand(ctx, root, "python3.12", "-m", "venv", venv); err != nil {
			return "", "", err
		}
		pip = []string{"-m", "pip", "install"}
	}
	// The fork's cu12 extra pins these two direct wheels for Python 3.12.
	// Download and verify them ourselves, then install alongside the project
	// and the PyPI dependencies needed by this CUDA build.
	wheels := filepath.Join(root, "wheels")
	if err := os.MkdirAll(wheels, 0o700); err != nil {
		return "", "", err
	}
	pip = append(pip, ".", "triton", "flash-linear-attention>=0.5.0")
	for _, artifact := range tabbyCUDAWheels {
		file := filepath.Join(wheels, artifact.file)
		if verifyGuidedArtifact(ctx, artifact, file) != nil {
			if err := fetchGuidedArtifact(ctx, artifact, file, "installing", progress); err != nil {
				return "", "", err
			}
		}
		pip = append(pip, file)
	}
	if err := runGuidedCommand(ctx, source, pipBin, pip...); err != nil {
		return "", "", err
	}
	if err := runGuidedCommand(ctx, source, python, "-c", "import torch, exllamav3; assert torch.version.cuda and torch.cuda.is_available()"); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(marker, []byte(tabbyGuidedRevision), 0o600); err != nil {
		return "", "", err
	}
	// The environment is complete. The integrity-checked package files can be
	// discarded now while an interrupted install can reuse them on retry.
	_ = os.RemoveAll(wheels)
	return python, source, nil
}

func installScopedLlama(ctx context.Context, progress engineDeployProgress) (string, error) {
	root := guidedEngineDir("llama.cpp")
	if bins := prebuiltServerBinsAt(root); len(bins) > 0 {
		return bins[len(bins)-1], nil
	}
	if reserveLcJob("prebuilt") != nil {
		return "", errors.New("busy")
	}
	defer finishLcJob()
	progress.phase("installing")
	tag, assets, err := fetchLlamaLatestContext(ctx)
	if err != nil {
		return "", errors.New("install")
	}
	main, runtimeAsset, label, _, err := pickPrebuilt(assets)
	if err != nil {
		return "", errors.New("install")
	}
	binary := "llama-server"
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	var files []guidedArtifact
	for _, asset := range []*ghAsset{main, runtimeAsset} {
		if asset == nil {
			continue
		}
		digest, ok := strings.CutPrefix(asset.Digest, "sha256:")
		if !ok || len(digest) != 64 || filepath.Base(asset.Name) != asset.Name {
			return "", errors.New("install")
		}
		files = append(files, guidedRelease("ggml-org/llama.cpp", tag, asset.Name, digest, asset.Size))
	}
	dir, err := installGuidedRelease(ctx, "llama.cpp", guidedRecipe{variant: tag, binary: binary, assets: files}, progress)
	if err != nil {
		lcFail(errors.New("guided llama.cpp installation failed or was interrupted"))
		return "", errors.New("install")
	}
	bin := resolveGuidedBinary(dir, binary)
	if runtime.GOOS == "linux" {
		linkCudaRuntime(dir, filepath.Dir(bin))
	}
	if err := verifyGPUBuild(bin, prebuiltBackend(label)); err != nil {
		return "", errors.New("install")
	}
	lcDone("prebuilt binaries installed")
	return bin, nil
}
