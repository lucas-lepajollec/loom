package loom

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Local AI observer probe: read-only inspection of Unsloth Studio, local
// inference engines (Strata, llama.cpp, Ollama, vLLM), and model files on disk
// across this host and paired Loom Nodes.

const localAIConfigState = "local_ai_observer_v1"

type localAIObserverConfig struct {
	ModelDirs  []string          `json:"model_dirs,omitempty"`
	UnslothURL map[string]string `json:"unsloth_url,omitempty"` // machineID -> URL
}

type localAIModelFile struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Dir    string `json:"dir"`
	Size   int64  `json:"size"`
	Format string `json:"format"`
	Quant  string `json:"quant,omitempty"`
	Shards int    `json:"shards,omitempty"`
}

type localAIEngineInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Version   string `json:"version,omitempty"`
	Latest    string `json:"latest,omitempty"`
	UpToDate  *bool  `json:"up_to_date,omitempty"`
	Path      string `json:"path,omitempty"`
	URL       string `json:"url,omitempty"`
}

type localAIMachineSnapshot struct {
	MachineID   string              `json:"machine_id"`
	MachineName string              `json:"machine_name"`
	Hostname    string              `json:"hostname"`
	Online      bool                `json:"online"`
	Error       string              `json:"error,omitempty"`
	Unsloth     *localAIEngineInfo  `json:"unsloth,omitempty"`
	Engines     []localAIEngineInfo `json:"engines"`
	Models      []localAIModelFile  `json:"models"`
	ModelDirs   []string            `json:"model_dirs"`
	GPUs        []map[string]any    `json:"gpus"`
	CheckedAt   int64               `json:"checked_at"`
}

var (
	unslothLatestMu     sync.Mutex
	unslothLatestVer    string
	unslothLatestAt     time.Time
	quantTokenRe        = regexp.MustCompile(`(?i)\b(Q[2-8]_[0-9A-Z_]+|IQ[1-4]_[A-Z0-9_]+|BF16|F16|F32|FP8|MXFP4|NVFP4|TQ[12]_[0-9]+)\b`)
	ggufShardRe         = regexp.MustCompile(`(?i)-(\d{5})-of-(\d{5})\.gguf$`)
	versionNumberLineRe = regexp.MustCompile(`\b(\d{4}\.\d+\.\d+|\d+\.\d+\.\d+(?:[-+][A-Za-z0-9.]+)?)\b`)
)

func loadLocalAIObserverConfig() localAIObserverConfig {
	var cfg localAIObserverConfig
	_ = getStoreJSON(bkState, localAIConfigState, &cfg)
	if cfg.UnslothURL == nil {
		cfg.UnslothURL = map[string]string{}
	}
	return cfg
}

func fetchLatestPyPIVersion(ctx context.Context, pkg string) string {
	unslothLatestMu.Lock()
	if pkg == "unsloth" && unslothLatestVer != "" && time.Since(unslothLatestAt) < 6*time.Hour {
		v := unslothLatestVer
		unslothLatestMu.Unlock()
		return v
	}
	unslothLatestMu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, "https://pypi.org/pypi/"+pkg+"/json", nil)
	if err != nil {
		return ""
	}
	resp, err := (&http.Client{Timeout: 4 * time.Second}).Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	var payload struct {
		Info struct {
			Version string `json:"version"`
		} `json:"info"`
	}
	if json.NewDecoder(resp.Body).Decode(&payload) != nil {
		return ""
	}
	v := strings.TrimSpace(payload.Info.Version)
	if pkg == "unsloth" && v != "" {
		unslothLatestMu.Lock()
		unslothLatestVer = v
		unslothLatestAt = time.Now()
		unslothLatestMu.Unlock()
	}
	return v
}

func probeLocalUnsloth(ctx context.Context) *localAIEngineInfo {
	home, _ := os.UserHomeDir()
	studioDir := filepath.Join(home, ".unsloth", "studio")
	info := &localAIEngineInfo{ID: "unsloth", Name: "Unsloth Studio"}

	// Check installation directories or CLI
	if isDir(studioDir) {
		info.Installed = true
		info.Path = studioDir
	}
	if bin, err := lifecycleLookPath("unsloth"); err == nil {
		info.Installed = true
		if info.Path == "" {
			info.Path = bin
		}
	}

	// Check if port 8888 is listening on localhost (Unsloth Studio default)
	if conn, err := net.DialTimeout("tcp", "127.0.0.1:8888", 400*time.Millisecond); err == nil {
		_ = conn.Close()
		info.Running = true
		info.Installed = true
		info.URL = "http://127.0.0.1:8888"
	}

	// Also check systemd user service status if present
	if !info.Running {
		cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		out, err := exec.CommandContext(cctx, "systemctl", "--user", "is-active", "unsloth-studio").Output()
		cancel()
		if err == nil && strings.TrimSpace(string(out)) == "active" {
			info.Running = true
			info.Installed = true
		}
	}

	if !info.Installed {
		return info
	}

	// Detect installed version from known Unsloth Python environments or dist-info
	pythonCandidates := []string{
		filepath.Join(home, ".unsloth", "studio", "unsloth_studio", "bin", "python"),
		filepath.Join(home, ".unsloth", "studio", ".venv", "bin", "python"),
		filepath.Join(home, ".unsloth", "venv", "bin", "python"),
		"python3",
	}
	for _, py := range pythonCandidates {
		if py != "python3" {
			if _, err := os.Stat(py); err != nil {
				continue
			}
		}
		cctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		out, err := exec.CommandContext(cctx, py, "-c", "import importlib.metadata as m; print(m.version('unsloth'))").Output()
		cancel()
		if err == nil {
			if v := strings.TrimSpace(string(out)); v != "" {
				info.Version = v
				break
			}
		}
	}

	if latest := fetchLatestPyPIVersion(ctx, "unsloth"); latest != "" {
		info.Latest = latest
		if info.Version != "" {
			ok := strings.TrimSpace(info.Version) == strings.TrimSpace(latest)
			info.UpToDate = &ok
		}
	}
	return info
}

func probeLocalEngines(ctx context.Context) []localAIEngineInfo {
	home, _ := os.UserHomeDir()
	engines := []localAIEngineInfo{}

	// 1. Strata (custom engine in ~/IA/moteurs/strata or PATH)
	strataCandidates := []string{
		filepath.Join(home, "IA", "moteurs", "strata", "strata"),
		filepath.Join(home, "IA", "moteurs", "strata", "build", "bin", "strata-server"),
		filepath.Join(home, "IA", "moteurs", "strata", "build", "strata"),
	}
	if p, err := lifecycleLookPath("strata"); err == nil {
		strataCandidates = append([]string{p}, strataCandidates...)
	}
	for _, p := range strataCandidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			engines = append(engines, localAIEngineInfo{ID: "strata", Name: "Strata", Installed: true, Path: p})
			break
		}
	}
	if len(engines) == 0 && isDir(filepath.Join(home, "IA", "moteurs", "strata")) {
		engines = append(engines, localAIEngineInfo{ID: "strata", Name: "Strata", Installed: true, Path: filepath.Join(home, "IA", "moteurs", "strata")})
	}

	// 2. llama-server / ollama / vllm / prismml
	checks := []struct {
		id, name, bin string
		verArgs       []string
	}{
		{"llama-server", "llama.cpp", "llama-server", []string{"--version"}},
		{"ollama", "Ollama", "ollama", []string{"--version"}},
		{"vllm", "vLLM", "vllm", []string{"--version"}},
	}
	for _, c := range checks {
		bin, err := lifecycleLookPath(c.bin)
		if err != nil {
			continue
		}
		e := localAIEngineInfo{ID: c.id, Name: c.name, Installed: true, Path: bin}
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		out, _ := exec.CommandContext(cctx, bin, c.verArgs...).CombinedOutput()
		cancel()
		if m := versionNumberLineRe.FindStringSubmatch(string(out)); len(m) > 1 {
			e.Version = m[1]
		}
		engines = append(engines, e)
	}

	// Check PrismML directory if present
	prismDir := filepath.Join(home, "IA", "moteurs", "prismml")
	if isDir(prismDir) {
		engines = append(engines, localAIEngineInfo{ID: "prismml", Name: "PrismML", Installed: true, Path: prismDir})
	}

	return engines
}

func defaultModelScanDirs(extra []string) []string {
	home, _ := os.UserHomeDir()
	candidates := append([]string{
		filepath.Join(home, "IA", "models"),
		filepath.Join(home, ".unsloth", "studio", "models"),
		filepath.Join(home, "models"),
	}, extra...)
	seen := map[string]bool{}
	dirs := []string{}
	for _, d := range candidates {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if strings.HasPrefix(d, "~/") {
			d = filepath.Join(home, d[2:])
		}
		clean := filepath.Clean(d)
		if seen[clean] || !isDir(clean) {
			continue
		}
		seen[clean] = true
		dirs = append(dirs, clean)
	}
	return dirs
}

func scanLocalModels(dirs []string) []localAIModelFile {
	type shardGroup struct {
		file localAIModelFile
	}
	shards := map[string]*shardGroup{}
	models := []localAIModelFile{}

	for _, root := range dirs {
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if strings.HasPrefix(name, ".") || name == "node_modules" || name == "__pycache__" {
					return filepath.SkipDir
				}
				return nil
			}
			low := strings.ToLower(d.Name())
			if !strings.HasSuffix(low, ".gguf") && !strings.HasSuffix(low, ".safetensors") {
				return nil
			}
			info, err := d.Info()
			if err != nil || info.Size() < 10<<20 { // skip tiny tokenizer/test files < 10 MiB
				return nil
			}
			if strings.HasSuffix(low, ".gguf") {
				if m := ggufShardRe.FindStringSubmatch(d.Name()); len(m) == 3 {
					base := strings.TrimSuffix(d.Name(), m[0]) + ".gguf"
					key := filepath.Join(filepath.Dir(path), base)
					if g, ok := shards[key]; ok {
						g.file.Size += info.Size()
						g.file.Shards++
					} else {
						q := ""
						if qm := quantTokenRe.FindStringSubmatch(base); len(qm) > 1 {
							q = strings.ToUpper(qm[1])
						}
						shards[key] = &shardGroup{file: localAIModelFile{
							Name: base, Path: key, Dir: filepath.Dir(path), Size: info.Size(), Format: "GGUF", Quant: q, Shards: 1,
						}}
					}
					return nil
				}
				q := ""
				if qm := quantTokenRe.FindStringSubmatch(d.Name()); len(qm) > 1 {
					q = strings.ToUpper(qm[1])
				}
				models = append(models, localAIModelFile{
					Name: d.Name(), Path: path, Dir: filepath.Dir(path), Size: info.Size(), Format: "GGUF", Quant: q,
				})
				return nil
			}
			// Group safetensors by parent model folder
			parent := filepath.Dir(path)
			if g, ok := shards[parent]; ok {
				g.file.Size += info.Size()
				g.file.Shards++
			} else {
				shards[parent] = &shardGroup{file: localAIModelFile{
					Name: filepath.Base(parent), Path: parent, Dir: filepath.Dir(parent), Size: info.Size(), Format: "Safetensors", Shards: 1,
				}}
			}
			return nil
		})
	}
	for _, g := range shards {
		models = append(models, g.file)
	}
	sort.Slice(models, func(i, j int) bool {
		if models[i].Size != models[j].Size {
			return models[i].Size > models[j].Size
		}
		return models[i].Name < models[j].Name
	})
	return models
}

func probeLocalAIMachine(ctx context.Context, extraDirs []string) localAIMachineSnapshot {
	host, _ := os.Hostname()
	dirs := defaultModelScanDirs(extraDirs)
	snap := localAIMachineSnapshot{
		MachineID:   "local",
		MachineName: host,
		Hostname:    host,
		Online:      true,
		Unsloth:     probeLocalUnsloth(ctx),
		Engines:     probeLocalEngines(ctx),
		Models:      scanLocalModels(dirs),
		ModelDirs:   dirs,
		GPUs:        liveGPUs(),
		CheckedAt:   time.Now().UnixMilli(),
	}
	return snap
}

// Node endpoint: GET /api/node/local-ai
func handleNodeLocalAI(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	cfg := loadLocalAIObserverConfig()
	snap := probeLocalAIMachine(r.Context(), cfg.ModelDirs)
	sendJSON(w, 200, map[string]any{"ok": true, "snapshot": snap})
}

func collectLocalAISnapshots(ctx context.Context) ([]localAIMachineSnapshot, localAIObserverConfig) {
	cfg := loadLocalAIObserverConfig()
	machines := loadRemoteMachines()

	results := make([]localAIMachineSnapshot, 1+len(machines))
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		s := probeLocalAIMachine(ctx, cfg.ModelDirs)
		if u := cfg.UnslothURL["local"]; u != "" && s.Unsloth != nil {
			s.Unsloth.URL = u
		}
		results[0] = s
	}()

	for i, m := range machines {
		wg.Add(1)
		go func(idx int, rm RemoteMachine) {
			defer wg.Done()
			s := localAIMachineSnapshot{
				MachineID:   rm.ID,
				MachineName: rm.Name,
				Hostname:    rm.Hostname,
				Engines:     []localAIEngineInfo{},
				Models:      []localAIModelFile{},
				ModelDirs:   []string{},
				GPUs:        []map[string]any{},
				CheckedAt:   time.Now().UnixMilli(),
			}
			var resp struct {
				OK       bool                   `json:"ok"`
				Snapshot localAIMachineSnapshot `json:"snapshot"`
			}
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := nodeMachineJSON(cctx, rm, http.MethodGet, "/api/node/local-ai", nil, &resp)
			cancel()
			if err != nil {
				s.Error = err.Error()
			} else if resp.OK {
				s = resp.Snapshot
				s.MachineID = rm.ID
				if rm.Name != "" {
					s.MachineName = rm.Name
				}
				s.Online = true
			}
			if u := cfg.UnslothURL[rm.ID]; u != "" {
				if s.Unsloth == nil {
					s.Unsloth = &localAIEngineInfo{ID: "unsloth", Name: "Unsloth Studio"}
				}
				s.Unsloth.URL = u
			}
			results[idx+1] = s
		}(i, m)
	}
	wg.Wait()
	return results, cfg
}

// Hub endpoint: GET /api/local-ai (aggregates local + all paired Loom Nodes)
func handleLocalAI(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	results, cfg := collectLocalAISnapshots(r.Context())
	sendJSON(w, 200, map[string]any{
		"ok":       true,
		"machines": results,
		"config":   cfg,
	})
}

// POST /api/local-ai/config
func handleLocalAIConfig(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req localAIObserverConfig
	if !workspaceDecode(w, r, &req) {
		return
	}
	if req.UnslothURL == nil {
		req.UnslothURL = map[string]string{}
	}
	if err := putStoreJSON(bkState, localAIConfigState, req); err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "config": req})
}
