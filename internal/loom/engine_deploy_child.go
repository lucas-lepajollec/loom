package loom

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A newly started engine remains private while its model is loading. The
// existing selection stays usable until the candidate and registry commit.
type guidedChild struct {
	cmd      *exec.Cmd
	done     chan struct{}
	stopOnce sync.Once
}

func (p *guidedChild) stop() {
	p.stopOnce.Do(func() {
		select {
		case <-p.done:
		default:
			killOwnedProcessGroup(p.cmd)
		}
	})
	<-p.done
}

func stopSelectedGuidedChild() {
	if n := currentEngineNode(); n != nil && n.Child != nil {
		n.Child.stop()
	}
}

func deployGuidedHere(ctx context.Context, kind, model, directory string, progress engineDeployProgress, commit func(string, *engineNode) error) (string, error) {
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
	model = option.Model
	installDir, err := prepareEngineInstallDir(kind, directory)
	if err != nil {
		return "", err
	}
	previous := currentEngineNode()
	if previous != nil && previous.Managed == kind && previous.Starter == model && previous.InstallDir == installDir && directEngineHealthy(previous) {
		progress.phase("connecting")
		return model, commit(model, previous)
	}

	recipe, reason := selectGuidedRecipe(kind, target.Host, target.tools, option.Installed)
	if reason != "" {
		return "", errors.New(reason)
	}
	bin, dir, backend, err := installGuidedChild(ctx, kind, recipe, progress)
	if err != nil {
		return "", errors.New(prismInstallCode(err))
	}
	var modelPath string
	size := quickModelSize(kind, model)
	switch kind {
	case "ollama": // Ollama pulls through its own API after the daemon starts.
	case "tabbyapi":
		modelPath, err = prepareGuidedModelFiles(ctx, filepath.Join(guidedEngineDir(kind), "models", model), tabbyGuidedModels[size], progress)
	default:
		files := []guidedArtifact{guidedGGUF[size]}
		modelPath, err = prepareGuidedModelFiles(ctx, filepath.Join(installDir, "models", size), files, progress)
		modelPath = filepath.Join(modelPath, files[0].file)
	}
	if err != nil {
		return "", errors.New("download")
	}
	progress.phase("starting")
	candidate, err := startGuidedChild(ctx, kind, model, modelPath, bin, dir, backend, progress)
	if err != nil {
		return "", err
	}
	candidate.InstallDir = installDir
	keep := false
	defer func() {
		if !keep {
			candidate.Child.stop()
		}
	}()
	progress.phase("connecting")
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if currentEngineNode() != previous {
		return "", errors.New("selection_changed")
	}
	if err := commit(model, candidate); err != nil {
		return "", err
	}
	keep = true
	return model, nil
}

func prepareGuidedModelFiles(ctx context.Context, dir string, files []guidedArtifact, progress engineDeployProgress) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	progress.phase("downloading")
	for _, a := range files {
		dest := filepath.Join(dir, a.file)
		if verifyGuidedArtifact(ctx, a, dest) == nil {
			continue
		}
		if err := fetchGuidedArtifact(ctx, a, dest, "downloading", progress); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func installGuidedChild(ctx context.Context, kind string, recipe guidedRecipe, progress engineDeployProgress) (bin, dir, backend string, err error) {
	backend = recipe.backend
	switch kind {
	case "ik_llama.cpp":
		return installGuidedIK(ctx, progress)
	case "tabbyapi":
		bin, dir, err = installGuidedTabby(ctx, progress)
		return
	}
	dir, err = installGuidedRelease(ctx, kind, recipe, progress)
	if err != nil {
		return
	}
	bin = resolveGuidedBinary(dir, recipe.binary)
	if backend == "cuda" && runtime.GOOS == "linux" && bin != "" {
		if err = ensureCUDARuntime(ctx, bin, progress); err != nil {
			return
		}
	}
	if filepath.Dir(bin) != filepath.Dir(filepath.Join(dir, filepath.FromSlash(recipe.binary))) {
		// For a wrapped release, use the packaged root for its resources.
		dir = filepath.Dir(bin)
	}
	return
}

func startGuidedChild(ctx context.Context, kind, model, modelPath, bin, dir, backend string, progress engineDeployProgress) (*engineNode, error) {
	port, err := freePort()
	if err != nil {
		return nil, errors.New("start")
	}
	runDir, err := os.MkdirTemp(guidedEngineDir(kind), ".run-")
	if err != nil {
		return nil, errors.New("start")
	}
	started := false
	defer func() {
		if !started {
			_ = os.RemoveAll(runDir)
		}
	}()
	cmd, key, err := guidedChildCommand(kind, model, modelPath, bin, dir, runDir, backend, port)
	if err != nil {
		return nil, errors.New("start")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ownedProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, errors.New("start")
	}
	started = true
	child := &guidedChild{cmd: cmd, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(child.done)
		engineNodeMu.Lock()
		if n := currentEngineNodeLocked(); n != nil && n.Child == child {
			cacheEngineNodeLocked(nil)
		}
		engineNodeMu.Unlock()
		_ = os.RemoveAll(runDir)
	}()
	base := ownedEngineBase(port)
	keep := false
	defer func() {
		if !keep {
			child.stop()
		}
	}()

	switch kind {
	case "ollama":
		if err := waitGuidedAPI(ctx, child, func(p context.Context) bool {
			return probeDirectNative(p, base, "", kind).Version != ""
		}); err != nil {
			return nil, errors.New("start")
		}
		if err := pullGuidedOllama(ctx, base, model, progress); err != nil {
			return nil, errors.New("download")
		}
		progress.phase("starting")
		// An empty prompt makes Ollama load the weights without generating tokens.
		if err := guidedPOST(ctx, base, "/api/generate", "", map[string]any{"model": model, "stream": false, "keep_alive": -1}, nil); err != nil {
			return nil, errors.New("start")
		}
	case "lemonade":
		if err := waitGuidedAPI(ctx, child, func(p context.Context) bool {
			code, err := directGET(p, base, "/v1/health", key, nil)
			return err == nil && code == http.StatusOK
		}); err != nil {
			return nil, errors.New("start")
		}
		var registered struct {
			Model string `json:"model_name"`
		}
		if err := guidedPOST(ctx, base, "/v1/models/register", key, map[string]any{
			"model_name": "user." + strings.TrimSuffix(model, ".gguf"), "recipe": "llamacpp", "source": "local_path", "checkpoint": modelPath,
		}, &registered); err != nil || registered.Model == "" {
			return nil, errors.New("start")
		}
		if err := guidedPOST(ctx, base, "/v1/load", key, map[string]any{
			"model_name": registered.Model, "ctx_size": 4096, "llamacpp_backend": backend,
		}, nil); err != nil {
			return nil, errors.New("start")
		}
		return finishGuidedChild(ctx, child, base, key, kind, model, registered.Model, &keep)
	}
	served := model
	if kind == "koboldcpp" {
		served = "koboldcpp/" + strings.TrimSuffix(model, ".gguf")
	}
	// mistral.rs derives the served ID from its CLI model selection. Ask the
	// newly launched server for it, and retain the separate starter ID on disk.
	if kind == "mistral.rs" {
		served = ""
	}
	return finishGuidedChild(ctx, child, base, key, kind, model, served, &keep)
}

func finishGuidedChild(ctx context.Context, child *guidedChild, base, key, kind, model, served string, keep *bool) (*engineNode, error) {
	var node *engineNode
	err := waitGuidedAPI(ctx, child, func(p context.Context) bool {
		var err error
		node, err = prepareDirectEngine(p, base, key, served)
		if err != nil || node.Model == "" {
			return false
		}
		return kind != "mistral.rs" || node.Kind == kind
	})
	if err != nil {
		return nil, errors.New("start")
	}
	node.Kind, node.Managed, node.Starter, node.Child, node.Ctx = kind, kind, model, child, 4096
	*keep = true
	return node, nil
}

func waitGuidedAPI(ctx context.Context, child *guidedChild, probe func(context.Context) bool) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		select {
		case <-child.done:
			return errors.New("engine exited")
		default:
		}
		check, cancel := context.WithTimeout(ctx, 2*time.Second)
		ready := probe(check)
		cancel()
		if ready {
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
		case <-child.done:
			return errors.New("engine exited")
		case <-ticker.C:
		}
	}
	return ctx.Err()
}

func guidedChildCommand(kind, model, modelPath, bin, dir, runDir, backend string, port int) (*exec.Cmd, string, error) {
	address := "127.0.0.1"
	portArg := strconv.Itoa(port)
	key := rand.Text()
	env := os.Environ()
	var args []string
	switch kind {
	case "ollama":
		key = ""
		args = []string{"serve"}
		for _, kv := range []string{"OLLAMA_ORIGINS=", "OLLAMA_HOST=" + address + ":" + portArg, "OLLAMA_MODELS=" + filepath.Join(guidedEngineDir(kind), "models"),
			"OLLAMA_CONTEXT_LENGTH=4096", "OLLAMA_NO_CLOUD=1", "OLLAMA_DEBUG=0"} {
			env = upsertEnv(env, kv)
		}
	case "koboldcpp":
		args = []string{"--model", modelPath, "--host", address, "--port", portArg, "--contextsize", "4096", "--skiplauncher", "--quiet"}
		env = upsertEnv(env, "KCPP_PASSWORD="+key)
		switch backend {
		case "cuda":
			args = append(args, "--usecuda")
		case "vulkan":
			args = append(args, "--usevulkan")
		case "cpu":
			args = append(args, "--failsafe", "--gpulayers", "0")
		}
	case "ik_llama.cpp":
		keyFile := filepath.Join(runDir, "key")
		if err := os.WriteFile(keyFile, []byte(key+"\n"), 0o600); err != nil {
			return nil, "", err
		}
		args = []string{"-m", modelPath, "--alias", model, "--host", address, "--port", portArg, "-c", "4096", "--api-key-file", keyFile}
		if backend != "cpu" {
			args = append(args, "-ngl", "99")
		}
	case "tabbyapi":
		// JSON is valid YAML. Both files live in a private directory removed on exit.
		config, _ := json.Marshal(map[string]any{
			"network": map[string]any{"host": address, "port": port, "disable_auth": false, "allowed_origins": []string{}},
			"logging": map[string]any{"log_auth_keys": false, "log_prompt": false},
			"model":   map[string]any{"model_dir": filepath.Dir(modelPath), "model_name": model, "max_seq_len": 4096, "cache_size": 4096, "use_dummy_models": false},
		})
		keys, _ := json.Marshal(map[string]string{"api_key": key, "admin_key": rand.Text()})
		if err := os.WriteFile(filepath.Join(runDir, "api_tokens.yml"), keys, 0o600); err != nil {
			return nil, "", err
		}
		if err := os.WriteFile(filepath.Join(runDir, "config.yml"), config, 0o600); err != nil {
			return nil, "", err
		}
		args = []string{filepath.Join(dir, "main.py")}
		env = upsertEnv(env, "VIRTUAL_ENV="+filepath.Dir(filepath.Dir(bin)))
		env = upsertEnv(env, "PATH="+filepath.Dir(bin)+string(os.PathListSeparator)+lifecycleLocalPath())
	case "mistral.rs":
		key = ""
		args = []string{"serve", "-f", model, "--host", address, "--port", portArg, "--max-model-len", "4096", "--max-seqs", "1", "--no-ui", "--disable-access-log"}
		if backend == "cpu" {
			args = append(args, "--cpu")
		}
		env = upsertEnv(env, "LD_LIBRARY_PATH="+dir+string(os.PathListSeparator)+os.Getenv("LD_LIBRARY_PATH"))
	case "lemonade":
		env = upsertEnv(env, "LEMONADE_API_KEY="+key)
		args = []string{dir, runDir, "--host", address, "--port", portArg, "--no-broadcast"}
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir, cmd.Env = runDir, env
	if kind == "mistral.rs" {
		cmd.Dir = filepath.Dir(modelPath)
	}
	return cmd, key, nil
}

func guidedPOST(ctx context.Context, base, path, key string, payload any, result any) error {
	resp, err := guidedPOSTResponse(ctx, base, path, key, payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if result == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(result)
}

func guidedPOSTResponse(ctx context.Context, base, path, key string, payload any) (*http.Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := *nodeClient
	client.Timeout = 0
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, errors.New("engine refused the request")
	}
	return resp, nil
}

var ollamaStarterDigests = map[string]string{
	"qwen2.5:0.5b": "a8b0c51577010a279d933d14c2a8ab4b268079d44c5c8830c0a93900f1827c67",
	"qwen2.5:1.5b": "65ec06548149b04c096a120e4a6da9d4017ea809c91734ea5631e89f96ddc57b",
	"qwen2.5:3b":   "357c53fb659c5076de1d65ccb0b397446227b71a42be9d1603d46168015c9e4b",
}

func pullGuidedOllama(ctx context.Context, base, model string, progress engineDeployProgress) error {
	want := ollamaStarterDigests[model]
	if want == "" {
		return errors.New("model")
	}
	verified := func() bool {
		var tags struct {
			Models []struct{ Name, Digest string }
		}
		code, err := directGET(ctx, base, "/api/tags", "", &tags)
		return err == nil && code == http.StatusOK && slices.ContainsFunc(tags.Models, func(tag struct{ Name, Digest string }) bool {
			return tag.Name == model && strings.TrimPrefix(tag.Digest, "sha256:") == want
		})
	}
	if verified() {
		return nil
	}
	progress.phase("downloading")
	resp, err := guidedPOSTResponse(ctx, base, "/api/pull", "", map[string]any{"model": model, "stream": true})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(io.LimitReader(resp.Body, 32<<20))
	last := time.Time{}
	for {
		var item struct {
			Status, Error    string
			Total, Completed int64
		}
		if dec.Decode(&item) != nil || item.Error != "" {
			return errors.New("pull failed")
		}
		if item.Status == "success" {
			if verified() {
				return nil
			}
			return errors.New("Ollama manifest checksum mismatch")
		}
		if item.Total > 0 && item.Completed >= 0 && time.Since(last) >= time.Second {
			progress(engineDeployUpdate{Phase: "downloading", Percent: new(int(100 * float64(min(item.Completed, item.Total)) / float64(item.Total)))})
			last = time.Now()
		}
	}
}
