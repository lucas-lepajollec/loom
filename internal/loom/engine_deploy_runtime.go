package loom

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Serializes the recipe on the worker, including requests arriving directly
// with the node credential. Individual installers keep their own reservations.
var quickEngineMu sync.Mutex

func deployEngineHere(ctx context.Context, kind, model string, progress engineDeployProgress, worker bool) (string, error) {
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
	if n := currentEngineNode(); n != nil && n.Managed == kind && n.Model == model {
		if directEngineHealthy(n) {
			return model, nil
		}
	}
	switch kind {
	case "llama.cpp":
		previous := currentEngineNode()
		err = deployLlama(ctx, model, progress)
		if err == nil && worker {
			err = useNativeEngineOnNode(ctx, previous)
		}
	case "vllm":
		err = deployVLLM(ctx, model, progress)
	case "sglang":
		err = deployPython(ctx, sglang, model, progress)
	case "mlx":
		err = deployPython(ctx, mlx, model, progress)
	}
	if err == nil && kind != "llama.cpp" {
		if n := currentEngineNode(); n == nil || n.Managed != kind || n.Model != model {
			err = errors.New("selection_changed")
		}
	}
	return model, err
}

func deployLlama(ctx context.Context, model string, progress engineDeployProgress) error {
	bin := quickLlamaBin()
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
	modelPath, err := deployGGUF(ctx, model, progress)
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
	n := currentEngineNode()
	if n != nil && n.Managed != "" {
		stopManagedDirect(n)
	}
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
			return errors.New("install")
		}
	}
	clearOAIRuntime()
	values := nakedLoadEnv(modelPath)
	if values["CTX"] == "" {
		values["CTX"] = "4096"
	}
	if err = applyLiveConfig(formatEnv(values), ""); err != nil {
		_ = SetConfigKey("BIN", oldBin)
		return errors.New("start")
	}
	if err := localEngine().Load(ctx, ModelConfig{}); err == nil {
		ctxReady, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for ctxReady.Err() == nil {
			if deployLlamaReady(ctxReady, modelPath) {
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
	if n := currentEngineNode(); n != nil && n.Managed != "" && n.Managed != kind {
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
	source := "https://huggingface.co/Qwen/Qwen2.5-" + size + "-Instruct-GGUF/resolve/main/" + model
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

func deployVLLM(ctx context.Context, model string, progress engineDeployProgress) error {
	if !vllmInstalled() {
		if err := vllm.reserve("install", ""); err != nil {
			return errors.New("busy")
		}
		progress.phase("installing")
		if err := vllm.installOrUpdateContext(ctx, false, false); err != nil {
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
		err = vllm.start(startCtx, model, values, len(liveGPUs()))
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

func deployPython(ctx context.Context, engine *pythonEngine, model string, progress engineDeployProgress) error {
	if engine.version() == "" {
		installCtx, err := engine.reserve("install", "")
		if err != nil {
			return errors.New("busy")
		}
		combined, cancel := context.WithTimeout(installCtx, time.Hour)
		unregister := context.AfterFunc(ctx, cancel)
		progress.phase("installing")
		err = engine.install(combined, false)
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
		err = engine.start(combined, currentEngineNode(), model, values, gpus)
	}
	engine.complete(err)
	if err != nil {
		return errors.New("start")
	}
	return nil
}
