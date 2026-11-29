package loom

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Serializes the recipe on the worker, including requests arriving directly
// with the node credential. Individual installers keep their own reservations.
var quickEngineMu sync.Mutex

func deployEngineHere(ctx context.Context, kind, model, directory string, progress engineDeployProgress, worker bool) (string, error) {
	if !quickEngineMu.TryLock() {
		return "", errors.New("busy")
	}
	defer quickEngineMu.Unlock()
	progress.phase("checking")
	target := localQuickTarget("local")
	option, err := deployOption(target, kind, model)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	model = option.Model
	var installDir string
	if kind == prismEngineKind || directory != "" || engineInstallBase(kind) != "" || !option.Installed {
		installDir, err = prepareEngineInstallDir(kind, directory)
		if err != nil {
			return "", err
		}
	}
	if n := currentEngineNode(); n != nil && n.Managed == kind && n.Model == model && (installDir == "" || samePath(installDir, installedEngineDir(kind))) {
		if directEngineHealthy(n) {
			return model, nil
		}
	}
	switch kind {
	case "llama.cpp", prismEngineKind:
		previous := currentEngineNode()
		err = deployLlama(ctx, kind, model, installDir, target, progress)
		if err == nil && worker {
			err = useNativeEngineOnNode(ctx, previous)
		}
	case "vllm":
		err = deployVLLM(ctx, model, installDir, progress)
	case "sglang":
		err = deployPython(ctx, sglang, model, installDir, progress)
	case "mlx":
		err = deployPython(ctx, mlx, model, installDir, progress)
	}
	if err == nil && kind != "llama.cpp" && kind != prismEngineKind {
		if n := currentEngineNode(); n == nil || n.Managed != kind || n.Model != model {
			err = errors.New("selection_changed")
		}
	}
	if err == nil && installDir != "" {
		if putStr(bkState, "engine_install_active:"+kind, installDir) != nil {
			return "", errors.New("save")
		}
	}
	return model, err
}

func deployLlama(ctx context.Context, kind, model, installDir string, target engineDeployTarget, progress engineDeployProgress) error {
	var bin, modelPath string
	var err error
	backend := ""
	if kind == prismEngineKind {
		if reserveLcJob("prebuilt") != nil {
			return errors.New("busy")
		}
		bin, err = installPrism(ctx, target.Host, target.tools, progress)
		if err != nil {
			// The build log keeps the real cause for Machines and support.
			lcFail(fmt.Errorf("guided PrismML installation failed: %w", err))
		} else {
			lcDone("PrismML binaries installed")
		}
		finishLcJob()
		if err != nil || bin == "" {
			return errors.New(prismInstallCode(err))
		}
		recipe, _ := prismRecipe(target.Host, target.tools)
		backend = recipe.backend
	} else if installDir != "" {
		bin, err = installScopedLlama(ctx, progress)
		if err != nil {
			return err
		}
	} else {
		bin = quickLlamaBin()
	}
	if bin == "" {
		progress.phase("installing")
		if err := reserveLcJob("prebuilt"); err != nil {
			return errors.New("busy")
		}
		var err error
		bin, err = prebuiltInstallContext(ctx, func(string) {}, func(string) {})
		if err != nil {
			lcFail(errors.New("guided llama.cpp installation failed or was interrupted"))
		} else {
			lcDone("prebuilt binaries installed")
		}
		finishLcJob()
		if err != nil {
			return errors.New("install")
		}
	}
	progress.phase("downloading")
	if installDir == "" {
		modelPath, err = deployGGUF(ctx, model, progress)
	} else {
		artifact := guidedGGUF[quickModelSize("llama.cpp", model)]
		if kind == prismEngineKind {
			artifact, _ = prismModelArtifact(model)
		}
		var dir string
		dir, err = prepareGuidedModelFiles(ctx, filepath.Join(installDir, "models"), []guidedArtifact{artifact}, progress)
		modelPath = filepath.Join(dir, artifact.file)
		if err != nil {
			err = errors.New("download")
		}
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	progress.phase("starting")
	cfg := ReadConfig()
	oldModel, oldBin := cfg["MODEL"], cfg["BIN"]
	oldPreset := getStr(bkState, "active_preset")
	wasActive := serviceIsActive()
	// An existing managed server stays selected until this native model is ready.
	sameBin := samePath(resolvedEngineBin(), bin)
	if sameBin && wasActive && sameModelPath(oldModel, modelPath) && deployLlamaReady(ctx, modelPath) {
		return nil
	}
	if !sameBin {
		// A changed binary requires a new process. Model-only changes retain
		// the existing router and use its normal model API.
		if wasActive && localEngine().Stop() != nil {
			return errors.New("start")
		}
		if err := SetConfigKey("BIN", bin); err != nil {
			if wasActive {
				_ = localEngine().Load(context.Background(), ModelConfig{})
			}
			return errors.New("install")
		}
	}
	clearOAIRuntime()
	values := nakedLoadEnv(modelPath)
	if kind == prismEngineKind {
		for key, value := range prismPresetValues(modelPath, backend, true) {
			values[key] = value
		}
		for key, value := range rememberedNaked(modelPath) {
			if !isNakedRememberSkip(key) && value != "" {
				values[key] = value
			}
		}
	}
	if values["CTX"] == "" {
		values["CTX"] = "4096"
	}
	if err = applyLiveConfig(formatEnv(values), ""); err != nil {
		_ = SetConfigKey("BIN", oldBin)
		if wasActive && !sameBin {
			_ = localEngine().Load(context.Background(), ModelConfig{})
		}
		return errors.New("start")
	}
	if err := localEngine().Load(ctx, ModelConfig{}); err == nil {
		ctxReady, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for ctxReady.Err() == nil {
			if deployLlamaReady(ctxReady, modelPath) {
				if installDir != "" {
					rememberGuidedModelDir(installDir)
				}
				if kind == prismEngineKind {
					rememberPrismPresets(bin, modelPath, backend, values)
				}
				return nil
			}
			select {
			case <-ctxReady.Done():
			case <-ticker.C:
			}
		}
	}

	// Preserve the selected model and binary after a failed guided load.
	if sameModelPath(ReadConfig()["MODEL"], modelPath) && WriteConfig(cfg) == nil {
		_ = putStr(bkState, "active_preset", oldPreset)
		if wasActive && oldModel != "" {
			_ = localEngine().Load(context.Background(), ModelConfig{})
		} else if !wasActive {
			_ = localEngine().Stop()
		} else {
			_ = localEngine().Unload(context.Background(), "")
		}
	}
	return errors.New("start")
}

func prepareGuidedPythonStart(ctx context.Context, kind string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if serviceIsActive() {
		if err := localEngine().Stop(); err != nil {
			return err
		}
	}
	if n := currentEngineNode(); n != nil && n.Managed != "" && n.Managed != kind && n.Child == nil {
		stopManagedDirect(n)
	}
	return ctx.Err()
}

func deployLlamaReady(ctx context.Context, modelPath string) bool {
	if ctx.Err() != nil || !sameModelPath(ReadConfig()["MODEL"], modelPath) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var health struct {
		Model string `json:"model"`
	}
	code, err := directGET(ctx, localEngineBase(), "/health", readAPIKey(), &health)
	// The router includes another model's ID when the selected one has yet
	// to load. Its public health is green, but the guided model is not ready.
	return err == nil && code == http.StatusOK && health.Model == ""
}

func deployGGUF(ctx context.Context, requested string, progress engineDeployProgress) (string, error) {
	// Only a catalog model is downloaded, and under the catalog's own name:
	// nothing from the request reaches the destination path or the URL.
	size := quickModelSize("llama.cpp", requested)
	if size == "" {
		return "", errors.New("model")
	}
	model := quickEngineModel("llama.cpp", size)
	dest, err := downloadDestPath(model, "")
	if err != nil || os.MkdirAll(filepath.Dir(dest), 0o755) != nil {
		return "", errors.New("download")
	}
	if regularFile(dest) {
		return dest, nil
	}
	source := guidedGGUF[size].url
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	st := &dlState{Filename: model, URL: source, Dir: filepath.Dir(dest), Parts: 1, StartedAt: time.Now().Unix(), cancel: cancel}
	dlMu.Lock()
	if current := dlDownloads[model]; current != nil && !current.Finished {
		dlMu.Unlock()
		return "", errors.New("busy")
	}
	dlDownloads[model] = st
	dlMu.Unlock()

	done := make(chan struct{})
	go func() {
		runDownloadSet(ctx, st, []string{source}, []string{dest})
		close(done)
	}()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			dlMu.Lock()
			failed := st.Err != "" || st.Canceled
			dlMu.Unlock()
			if failed {
				return "", errors.New("download")
			}
			return dest, nil
		case <-ticker.C:
			dlMu.Lock()
			total, downloaded := st.Total, st.Done
			dlMu.Unlock()
			if total > 0 {
				percent := int(min(100, 100*downloaded/total))
				progress(engineDeployUpdate{Phase: "downloading", Percent: &percent})
			}
		}
	}
}

func deployVLLM(ctx context.Context, model, installDir string, progress engineDeployProgress) error {
	dir, cache := scopedEngineEnv(installDir)
	if dir == "" {
		dir, cache = vllmDir(), vllmHFCache()
	}
	if !regularFile(vllmBinAt(dir)) {
		if err := vllm.reserve("install", ""); err != nil {
			return errors.New("busy")
		}
		progress.phase("installing")
		if err := vllm.installOrUpdateAt(ctx, false, false, dir); err != nil {
			return errors.New("install")
		}
	}
	values, err := loadVLLMParams(model)
	if err != nil {
		return errors.New("start")
	}
	if values["max-model-len"] == "" {
		values["max-model-len"] = "4096"
	}
	if err := vllm.reserve("start", model); err != nil {
		return errors.New("busy")
	}
	progress.phase("starting")
	vllm.mu.Lock()
	startCtx, cancel := vllm.startCtx, vllm.startCancel
	vllm.mu.Unlock()
	unregister := context.AfterFunc(ctx, cancel)
	defer unregister()
	defer cancel()
	err = prepareGuidedPythonStart(startCtx, "vllm")
	if err == nil {
		vllm.stop()
		err = vllm.startAt(startCtx, model, values, len(liveGPUs()), dir, cache)
	}
	vllm.mu.Lock()
	vllm.job, vllm.pendingModel = "", ""
	if err != nil && !errors.Is(err, context.Canceled) {
		vllm.err = "guided start failed"
	}
	vllm.mu.Unlock()
	if err != nil {
		return errors.New("start")
	}
	return nil
}

func deployPython(ctx context.Context, engine *pythonEngine, model, installDir string, progress engineDeployProgress) error {
	dir, cache := scopedEngineEnv(installDir)
	if dir == "" {
		dir, cache = engine.dir(), vllmHFCache()
	}
	if engine.versionAt(dir) == "" {
		installCtx, err := engine.reserve("install", "")
		if err != nil {
			return errors.New("busy")
		}
		combined, cancel := context.WithTimeout(installCtx, time.Hour)
		unregister := context.AfterFunc(ctx, cancel)
		progress.phase("installing")
		err = engine.installAt(combined, false, dir)
		unregister()
		cancel()
		engine.complete(err)
		if err != nil {
			return errors.New("install")
		}
	}
	values := map[string]string{}
	gpus := 0
	if engine.id == "sglang" {
		var err error
		values, err = loadPythonEngineParams(engine.id, model)
		if err != nil {
			return errors.New("start")
		}
		gpus = len(liveGPUs())
		if values["context-length"] == "" {
			values["context-length"] = "4096"
		}
	}
	startCtx, err := engine.reserve("start", model)
	if err != nil {
		return errors.New("busy")
	}
	combined, cancel := context.WithCancel(startCtx)
	defer cancel()
	unregister := context.AfterFunc(ctx, cancel)
	defer unregister()
	progress.phase("starting")
	err = prepareGuidedPythonStart(combined, engine.id)
	if err == nil {
		engine.stopProcess()
		err = engine.startAt(combined, currentEngineNode(), model, values, gpus, dir, cache)
	}
	engine.complete(err)
	if err != nil {
		return errors.New("start")
	}
	return nil
}

// prismInstallCode (used by every guided install) keeps a specific cause (missing CUDA runtime, download)
// for the interface; anything else is a generic install failure.
func prismInstallCode(err error) string {
	if err != nil {
		switch msg := err.Error(); {
		case msg == "cuda_runtime", msg == "download", msg == "busy", msg == "platform", msg == "ik_tools":
			return msg
		case strings.Contains(msg, "checksum"), strings.Contains(msg, "download"):
			return "download"
		}
	}
	return "install"
}
