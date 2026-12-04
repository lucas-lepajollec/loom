package loom

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/lucas-lepajollec/loom/internal/loom/policy"
)

const (
	nodeDeployPath     = "/api/node/engine/deploy"
	nodeLinkEnginePath = "/api/node/engine/deploy/link"
	nodeDeployDirPath  = "/api/node/engine/deploy/install"
)

type engineDeployRequest struct {
	Action       string `json:"action"`
	Machine      string `json:"machine"`
	Kind         string `json:"kind"`
	Model        string `json:"model"`
	Directory    string `json:"directory,omitempty"`
	Name         string `json:"name,omitempty"`
	ConnectionID string `json:"connection_id"`
	JobID        string `json:"job_id"`
}

type engineDeployJob struct {
	ID      string `json:"id"`
	Machine string `json:"machine"`
	Kind    string `json:"kind"`
	Model   string `json:"model"`
	Phase   string `json:"phase"`
	Detail  string `json:"detail,omitempty"`
	Percent *int   `json:"percent,omitempty"`
	Running bool   `json:"running"`
	cancel  context.CancelFunc
	request engineDeployRequest
}

var engineDeployment struct {
	sync.Mutex
	job engineDeployJob
	db  string
}

type engineDeployUpdate struct {
	Phase   string `json:"phase"`
	Detail  string `json:"detail,omitempty"`
	Percent *int   `json:"percent,omitempty"`
}

type engineDeployProgress func(engineDeployUpdate)

func (p engineDeployProgress) phase(phase string) { p(engineDeployUpdate{Phase: phase}) }

func handleEngineDeploy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !usageVaultAccess(w) {
		return
	}
	fail := func(code int, message string) { sendJSON(w, code, map[string]any{"ok": false, "error": message}) }
	if r.Method == http.MethodGet {
		engineDeployment.Lock()
		var job *engineDeployJob
		if engineDeployment.db == dbPath() {
			copy := engineDeployment.job
			job = &copy
		}
		engineDeployment.Unlock()
		sendJSON(w, 200, map[string]any{"ok": true, "job": job})
		return
	}
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req engineDeployRequest
	if !workspaceDecode(w, r, &req) {
		return
	}
	switch req.Action {
	case "cancel":
		engineDeployment.Lock()
		job := &engineDeployment.job
		if engineDeployment.db != dbPath() || !job.Running || job.ID != req.JobID || job.Phase == "connecting" {
			engineDeployment.Unlock()
			fail(409, "engine job has already finished or is committing")
			return
		}
		job.cancel()
		job.Phase, job.Detail, job.Percent = "cancelling", "", nil
		engineDeployment.Unlock()
		sendJSON(w, 200, map[string]any{"ok": true})
	case "start", "link":
		if req.ConnectionID != "" {
			p, err := findEngineConnection(req.ConnectionID)
			if err != nil || p.Machine == "" {
				fail(404, "managed engine connection not found")
				return
			}
			req.Machine, req.Kind, req.Model = p.Machine, p.Kind, p.Model
			req.Action = "start"
			if p.Manual {
				req.Action = "link"
			}
		}
		if req.Machine == "" {
			req.Machine = "local"
		}
		if req.Name = strings.Join(strings.Fields(req.Name), " "); req.Name != "" && req.ConnectionID == "" {
			if err := checkDeployedEngineName(req.Name, req.Machine, req.Kind, req.Directory); err != nil {
				fail(409, err.Error())
				return
			}
		}
		if req.Action == "link" && (guidedManualPort(req.Kind) == 0 || req.Model != "" && req.ConnectionID == "") ||
			req.Action == "start" && (!quickEngine(req.Kind) || req.Model != "" && quickModelSize(req.Kind, req.Model) == "") {
			fail(400, "unsupported managed engine or starter model")
			return
		}
		m := RemoteMachine{ID: req.Machine}
		if req.Machine != "local" {
			var err error
			m, err = workspaceMachine(req.Machine)
			if err != nil {
				fail(404, "machine not found")
				return
			}
		}
		if req.Directory != "" {
			windows := m.OS == "windows" || m.ID == "local" && runtime.GOOS == "windows"
			if !validInstallPath(req.Directory, windows) || req.Action == "link" {
				fail(400, "directory")
				return
			}
		}
		engineDeployment.Lock()
		if engineDeployment.job.Running {
			job := engineDeployment.job
			engineDeployment.Unlock()
			if job.request == req && job.Phase != "cancelling" {
				sendJSON(w, 202, map[string]any{"ok": true, "job": job})
			} else {
				fail(409, "another engine job is running")
			}
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Minute)
		job := engineDeployJob{ID: newSessionID(), Machine: req.Machine, Kind: req.Kind, Model: req.Model, Phase: "approval", Running: true, cancel: cancel, request: req}
		engineDeployment.job, engineDeployment.db = job, dbPath()
		engineDeployment.Unlock()
		go runEngineDeployment(ctx, cancel, job.ID, req, m)
		sendJSON(w, 202, map[string]any{"ok": true, "job": job})
	default:
		fail(400, "unknown action")
	}
}

func runEngineDeployment(ctx context.Context, cancel context.CancelFunc, id string, req engineDeployRequest, machine RemoteMachine) {
	defer cancel()
	report := func(update engineDeployUpdate) {
		engineDeployment.Lock()
		defer engineDeployment.Unlock()
		job := &engineDeployment.job
		if job.ID == id && ctx.Err() == nil {
			job.Phase, job.Detail, job.Percent = update.Phase, update.Detail, update.Percent
		}
	}
	model, err := deployAndConnect(ctx, req, machine, report)
	engineDeployment.Lock()
	defer engineDeployment.Unlock()
	job := &engineDeployment.job
	job.Running, job.Detail, job.Percent = false, "", nil
	switch {
	case err == nil:
		job.Phase, job.Model = "ready", model
	case errors.Is(ctx.Err(), context.Canceled):
		job.Phase = "cancelled"
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		job.Phase, job.Detail = "failed", "timeout"
	default:
		job.Phase, job.Detail = "failed", err.Error()
	}
}

func deployAndConnect(ctx context.Context, req engineDeployRequest, m RemoteMachine, progress engineDeployProgress) (string, error) {
	manual := req.Action == "link"
	machineWasPaired := m.User == ""
	if !manual || !machineWasPaired {
		if err := workspaceSessions.authorizePolicy(ctx, policy.Input{Subject: "node.install", MachineID: m.ID, Fallback: policy.Allow}, false); err != nil {
			return "", errors.New("policy")
		}
	}
	previous := currentEngineNode()
	var n *engineNode
	var model, served string
	var err error
	switch m.ID {
	case "local":
		if manual {
			progress.phase("checking")
			n, err = manualGuidedEngine(ctx, req.Kind, req.Model)
			if err != nil {
				return "", err
			}
			model = n.Model
			break
		}
		if guidedChildKind(req.Kind) {
			return deployGuidedHere(ctx, req.Kind, req.Model, req.Directory, progress, func(model string, candidate *engineNode) error {
				return saveDeployedEngine(ctx, req.Name, req.Kind, model, candidate.Model, m, previous, candidate, false)
			})
		}
		model, err = deployEngineHere(ctx, req.Kind, req.Model, req.Directory, progress, false)
		n = currentEngineNode()
		if err == nil && req.Kind != "llama.cpp" && req.Kind != prismEngineKind && (n == nil || n.Managed != req.Kind || n.Model != model) {
			err = errors.New("selection_changed")
		}
	default:
		// A preceding attempt can have migrated this machine while the request
		// was waiting for approval. Reuse the stored pairing on retry.
		m, err = workspaceMachine(m.ID)
		if err != nil {
			return "", errors.New("node_access")
		}
		if m.User != "" {
			if manual && machineWasPaired {
				if err := workspaceSessions.authorizePolicy(ctx, policy.Input{Subject: "node.install", MachineID: m.ID, Fallback: policy.Allow}, false); err != nil {
					return "", errors.New("policy")
				}
			}
			progress.phase("checking")
			target, probeErr := sshQuickTarget(ctx, m)
			if probeErr != nil {
				return "", errors.New("ssh_access")
			}
			if target.Host.OS != "linux" {
				return "", errors.New("ssh_linux")
			}
			if !manual {
				option, optionErr := deployOption(target, req.Kind, req.Model)
				if optionErr != nil {
					return "", optionErr
				}
				req.Model = option.Model
			}
			m.OS = target.Host.OS
			progress.phase("pairing")
			recorder := &deployMigrationResponse{header: make(http.Header)}
			request, _ := http.NewRequestWithContext(ctx, http.MethodPost, "/", nil)
			migrateMachineNode(recorder, request, m, true)
			var result struct {
				OK      bool
				Machine RemoteMachine
			}
			if json.Unmarshal(recorder.Bytes(), &result) != nil || !result.OK {
				return "", errors.New("ssh_pairing")
			}
			m = result.Machine
		}
		access, accessErr := nodeMachineModuleAccess(m, "engine")
		if accessErr != nil {
			return "", errors.New("node_access")
		}
		model, served, err = deployEngineOnNode(ctx, access, req, progress)
		n = access.node
	}
	if err != nil {
		return "", err
	}
	progress.phase("connecting")
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return model, saveDeployedEngine(ctx, req.Name, req.Kind, model, served, m, previous, n, manual)
}

type deployMigrationResponse struct {
	bytes.Buffer
	header http.Header
}

func (r *deployMigrationResponse) Header() http.Header { return r.header }
func (*deployMigrationResponse) WriteHeader(int)       {}

// A new installation must not reuse the name of another saved engine; the
// same engine on the same machine keeps its name when it is installed again.
func checkDeployedEngineName(name, machine, kind, directory string) error {
	engineNodeMu.Lock()
	defer engineNodeMu.Unlock()
	saved, err := engineConnectionsLocked()
	if err != nil {
		return err
	}
	for _, p := range saved {
		if sameEngineName(p.Name, name) && (p.Machine != machine || p.Kind != kind) {
			return errEngineNameTaken
		}
	}
	// A second installation of the same engine on this machine needs its own
	// folder: the existing one belongs to the engine already saved there.
	if machine != "local" {
		return nil
	}
	base := cmp.Or(engineInstallBase(kind), defaultEngineInstallBase())
	if directory != "" && !samePath(directory, base) {
		return nil
	}
	for _, p := range saved {
		if p.Machine == machine && p.Kind == kind && !p.Manual && !sameEngineName(p.Name, name) && installedEngineDir(kind) != "" {
			return errEngineDirectoryTaken
		}
	}
	return nil
}

func deployedEngineName(kind string, m RemoteMachine) string {
	machine := m.Name
	if machine == "" {
		machine, _ = os.Hostname()
	}
	if machine == "" {
		return kind
	}
	return kind + " · " + machine
}

func saveDeployedEngine(ctx context.Context, name, kind, model, served string, m RemoteMachine, previous, n *engineNode, manual bool) error {
	profileType := "managed:"
	if manual {
		profileType = "detected:"
	}
	profile := storedEngineConnection{engineConnection: engineConnection{
		ID: connectionID(profileType + m.ID + ":" + kind + ":" + model), Kind: kind,
		Name: cmp.Or(strings.Join(strings.Fields(name), " "), deployedEngineName(kind, m)), Model: model, Machine: m.ID, Manual: manual,
	}}
	if served != model {
		profile.ServedModel = served
	}
	engineNodeMu.Lock()
	defer engineNodeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if manual || guidedChildKind(kind) || m.ID != "local" || kind == "llama.cpp" || kind == prismEngineKind {
		current := currentEngineNodeLocked()
		replacedLocalChild := !manual && (kind == "llama.cpp" || kind == prismEngineKind) && m.ID == "local" && previous != nil && previous.Managed != "" && current == nil
		if current != previous && !replacedLocalChild {
			return errors.New("selection_changed")
		}
		if m.ID == "local" && !manual && (kind == "llama.cpp" || kind == prismEngineKind) {
			n = nil
		}
	} else if n == nil || currentEngineNodeLocked() != n {
		return errors.New("selection_changed")
	}
	if n != nil {
		if n.Child != nil {
			select {
			case <-n.Child.done:
				return errors.New("start")
			default:
			}
		}
		copy := *n
		copy.ProfileID, copy.Kind, copy.Model = profile.ID, kind, model
		if served != "" {
			copy.Model = served
		}
		n = &copy
		if m.ID != "local" {
			profile.URL, profile.Version, profile.KeySet = n.URL, n.Version, n.APIKey != ""
		}
	}
	if err := writeEngineSelectionLocked(n, true, &profile, ""); err != nil {
		return errors.New("save")
	}
	return nil
}

func deployEngineOnNode(ctx context.Context, access nodeBridgeAccess, req engineDeployRequest, progress engineDeployProgress) (string, string, error) {
	// Keep the native start request compatible with earlier Loom Nodes.
	path := nodeDeployPath
	if req.Action == "link" {
		path = nodeLinkEnginePath
	} else if req.Directory != "" {
		path = nodeDeployDirPath
	}
	payload, _ := json.Marshal(engineDeployRequest{Kind: req.Kind, Model: req.Model, Directory: req.Directory})
	request, err := nodeControlRequest(ctx, http.MethodPost, access.URL, path, bytes.NewReader(payload))
	if err != nil {
		return "", "", errors.New("node_access")
	}
	request.Header.Set("Authorization", "Bearer "+access.Token)
	request.Header.Set("Content-Type", "application/json")
	client := nodeControlClient(access.node)
	client.Timeout = 0 // The deployment context bounds the streaming operation.
	resp, err := client.Do(request)
	if err != nil {
		return "", "", errors.New("node_access")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", "", errors.New("node_version")
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", errors.New("node_access")
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 256<<10))
	for {
		var event struct {
			engineDeployUpdate
			Model  string `json:"model"`
			Served string `json:"served_model"`
		}
		if err := dec.Decode(&event); err != nil {
			return "", "", errors.New("node_interrupted")
		}
		switch event.Phase {
		case "ready":
			if req.Action == "link" && !validDetectedModel(event.Model) || req.Action != "link" && quickModelSize(req.Kind, event.Model) == "" ||
				req.Model != "" && req.Model != event.Model || event.Served != "" && !validDetectedModel(event.Served) {
				return "", "", errors.New("node_interrupted")
			}
			return event.Model, event.Served, nil
		case "failed":
			return "", "", errors.New(engineDeployErrorCode(event.Detail))
		case "checking", "installing", "downloading", "starting", "connecting":
			progress(engineDeployUpdate{Phase: event.Phase, Percent: event.Percent})
		}
	}
}

func engineDeployErrorCode(code string) string {
	switch code {
	case "policy", "busy", "platform", "install", "download", "start", "selection_changed", "cuda_runtime",
		"linux_gpu", "apple_silicon", "python", "rocm_uv", "rocm_python", "memory", "model", "save", "detect",
		"directory", "directory_busy", "ik_tools", "tabby_cuda", "tabby_tools", "ollama_tools", "macos_14", "macos_15", "glibc_228", "glibc_235", "glibc_239":
		return code
	}
	return "node_interrupted"
}

func handleNodeEngineDeploy(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == nodeDeployPath {
		sendJSON(w, 200, quickTargetWithDetection(r.Context(), "node"))
		return
	}
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req engineDeployRequest
	if !workspaceDecode(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Minute)
	defer cancel()
	w.Header().Set("Content-Type", "application/x-ndjson")
	enc := json.NewEncoder(w)
	controller := http.NewResponseController(w)
	write := func(event any) {
		if enc.Encode(event) != nil || controller.Flush() != nil {
			cancel()
		}
	}
	report := engineDeployProgress(func(update engineDeployUpdate) { write(update) })
	write(engineDeployUpdate{Phase: "checking"})
	if r.URL.Path == nodeLinkEnginePath {
		previous := currentEngineNode()
		n, err := manualGuidedEngine(ctx, req.Kind, req.Model)
		if err == nil {
			report.phase("connecting")
			err = activateGuidedOnNode(ctx, previous, n)
		}
		if err != nil {
			write(engineDeployUpdate{Phase: "failed", Detail: engineDeployErrorCode(err.Error())})
			return
		}
		write(map[string]string{"phase": "ready", "model": n.Model})
		return
	}
	if req.Action != "" && req.Action != "start" || !quickEngine(req.Kind) || req.Directory != "" && r.URL.Path != nodeDeployDirPath {
		write(engineDeployUpdate{Phase: "failed", Detail: "platform"})
		return
	}
	if err := workspaceSessions.authorizePolicy(ctx, policy.Input{Subject: "node.install", MachineID: "local", Fallback: policy.Allow}, false); err != nil {
		write(engineDeployUpdate{Phase: "failed", Detail: "policy"})
		return
	}
	var model, served string
	var err error
	if guidedChildKind(req.Kind) {
		previous := currentEngineNode()
		model, err = deployGuidedHere(ctx, req.Kind, req.Model, req.Directory, report, func(_ string, n *engineNode) error {
			served = n.Model
			return activateGuidedOnNode(ctx, previous, n)
		})
	} else {
		model, err = deployEngineHere(ctx, req.Kind, req.Model, req.Directory, report, true)
	}
	if err != nil {
		write(engineDeployUpdate{Phase: "failed", Detail: engineDeployErrorCode(err.Error())})
		return
	}
	write(map[string]string{"phase": "ready", "model": model, "served_model": served})
}

func activateGuidedOnNode(ctx context.Context, previous, n *engineNode) error {
	engineNodeMu.Lock()
	defer engineNodeMu.Unlock()
	if ctx.Err() != nil || currentEngineNodeLocked() != previous {
		return errors.New("selection_changed")
	}
	if n.Child != nil {
		select {
		case <-n.Child.done:
			return errors.New("start")
		default:
		}
	}
	if n == previous {
		return nil
	}
	if setEngineNodeLocked(n) != nil {
		return errors.New("save")
	}
	return nil
}

func validDetectedModel(model string) bool {
	return len(model) > 0 && len(model) <= 512 && strings.IndexFunc(model, unicode.IsControl) == -1
}

func useNativeEngineOnNode(ctx context.Context, previous *engineNode) error {
	engineNodeMu.Lock()
	defer engineNodeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	current := currentEngineNodeLocked()
	if current == nil && (previous == nil || previous.Managed != "") {
		return nil
	}
	if current != previous || setEngineNodeLocked(nil) != nil {
		return errors.New("selection_changed")
	}
	return nil
}

func deployOption(target engineDeployTarget, kind, model string) (engineDeployOption, error) {
	for _, option := range target.Options {
		if option.Kind != kind {
			continue
		}
		if option.Reason != "" {
			return engineDeployOption{}, errors.New(option.Reason)
		}
		if model != "" {
			if kind == prismEngineKind {
				if _, ok := prismModelArtifact(model); !ok {
					return engineDeployOption{}, errors.New("model")
				}
				if !slices.Contains(option.Models, model) {
					return engineDeployOption{}, errors.New("memory")
				}
				option.Model = model
				return option, nil
			}
			sizes := quickModelSizes(kind)
			i := slices.Index(sizes, quickModelSize(kind, model))
			if i < 0 {
				return engineDeployOption{}, errors.New("model")
			}
			if guidedChildKind(kind) && i > slices.Index(sizes, quickModelSize(kind, option.Model)) {
				return engineDeployOption{}, errors.New("memory")
			}
			option.Model = model
		}
		return option, nil
	}
	return engineDeployOption{}, errors.New("platform")
}
