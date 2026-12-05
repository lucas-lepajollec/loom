// web_api.go — handlers REST /api/* (statut, config, presets, modèles,
// mémoire, agent, clés, bench…) du serveur web local.
package loom

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lucas-lepajollec/loom/internal/loom/resources"
)

// procBoot marque l'instant de démarrage de CE process (celui qui sert l'UI et
// détient le coffre mémoire déchiffré en RAM). Exposé dans /api/status : quand le
// navigateur voit cette valeur changer, c'est que le serveur a redémarré et que
// le coffre s'est reverrouillé — il relance alors le déverrouillage automatique
// sans qu'on ait à rafraîchir la page. Voir loadStatus côté UI.
var procBoot = time.Now().UnixMilli()

func handlePing(w http.ResponseWriter, r *http.Request) {
	host, _ := os.Hostname()
	sendJSON(w, 200, map[string]any{"ok": true, "service": "loom", "version": Version, "hostname": host})
}

// handleStatus reports service state cross-platform via serviceIsActive
// (systemd sous Linux, supervision par PID-file sous Windows — voir sys_service_*.go).
func handleStatus(w http.ResponseWriter, r *http.Request) {
	active := serviceIsActive()
	state := "inactive"
	if active {
		state = "active"
	}
	health := false
	if active {
		health = healthCheck()
	}
	cfg := ReadConfig()
	ctx := effectiveCtx(cfg)
	// Si le modèle n'est pas prêt, on regarde POURQUOI : une tentative de
	// chargement qui a échoué (souvent un modèle incompatible avec le moteur)
	// doit être signalée clairement plutôt que de laisser un « chargement… »
	// perpétuel / un crash-loop muet.
	loadErr := ""
	if !health {
		loadErr = getLlamaLastError()
		if loadErr == "" {
			loadErr = modelLoadError()
		}
	}
	model := strings.TrimSpace(cfg["MODEL"])
	if ownedLlamaManaged() && !ownedLlamaRunning() {
		model = ""
	}
	modelName := ""
	if model != "" {
		modelName = filepath.Base(model)
	}
	native := 0
	if model != "" {
		native = modelNativeCtx(model)
	}
	presetID := getStr(bkState, "active_preset")
	if model == "" {
		presetID = ""
	}
	presetName := ""
	if presetID != "" {
		if body, err := ReadPreset(presetID); err == nil {
			presetName = presetDisplayName(body, presetID)
		}
	}
	viaAPI := false
	// Un autre modèle demandé par /v1 a pu remplacer celui de la
	// configuration : on montre celui qui tourne vraiment.
	if health {
		if cur, ok := routerModelStatus(routerCurrentName()); !ok || cur.Status != "loaded" {
			if other := routerLoadedOther(routerCurrentName()); other != "" {
				modelName, presetName, viaAPI = routerDisplayName(other), "", true
			}
		}
	}
	host, _ := os.Hostname()
	var ctxObserved *int
	if model != "" && health {
		ctxObserved = observedEngineCtx()
	}
	sendJSON(w, 200, map[string]any{
		"ctx_effective":    ctxObserved,
		"engine_kind":      configuredCatalogEngine(cfg),
		"state":            state,
		"active":           active,
		"health":           health,
		"port":             LLMPort(),
		"ctx":              ctx,
		"ctx_native":       native,
		"version":          Version,
		"hostname":         host,
		"warn":             appWarning(), // ex. App Translocation macOS — vide si tout va bien
		"load_error":       loadErr,      // modèle qui ne charge pas (incompat moteur…) — vide sinon
		"boot":             procBoot,     // empreinte de démarrage du process (détecte un redémarrage côté UI)
		"model":            model,
		"model_name":       modelName,
		"preset_id":        presetID,
		"preset_name":      presetName,
		"naked_remembered": presetID == "" && model != "" && rememberedNaked(model) != nil,
		"via_api":          viaAPI, // modèle chargé par une application via /v1, pas la sélection enregistrée
	})
}

// modelLoadError inspecte la fin du journal du service et renvoie un message
// clair quand la DERNIÈRE tentative de chargement du modèle s'est soldée par un
// échec. Le cas le plus courant : un GGUF dont le format de quantification n'est
// pas reconnu par le moteur (BIN) sélectionné — typiquement un modèle ternaire
// qui exige un fork de llama.cpp. Renvoie "" quand le dernier chargement a
// réussi ou qu'aucune tentative n'est visible (évite les faux positifs sur un
// service simplement arrêté).
func modelLoadError() string {
	return parseModelLoadError(serviceLogTail(200))
}

func parseModelLoadError(log string) string {
	if log == "" {
		return ""
	}
	lines := strings.Split(log, "\n")
	// On ne considère que ce qui suit la DERNIÈRE tentative de chargement.
	start := 0
	for i, l := range lines {
		if strings.Contains(l, "loading model") || strings.Contains(l, "load_model") {
			start = i
		}
	}
	loaded, reason := false, ""
	for _, l := range lines[start:] {
		low := strings.ToLower(l)
		switch {
		case strings.Contains(low, "model loaded"), strings.Contains(low, "server is listening"):
			loaded = true
		case strings.Contains(l, "has offset") && strings.Contains(l, "expected"):
			reason = "quantization format not recognized by this engine"
		case strings.Contains(low, "unknown model architecture"),
			strings.Contains(low, "unknown ftype"),
			strings.Contains(low, "unknown type"),
			strings.Contains(low, "unsupported"):
			if reason == "" {
				reason = "model type/architecture unknown to this engine"
			}
		case strings.Contains(low, "out of memory"),
			strings.Contains(low, "cudamalloc failed"),
			strings.Contains(low, "failed to allocate"),
			strings.Contains(low, "failed to create context"),
			strings.Contains(low, "failed to create_context"):
			if reason == "" {
				reason = "insufficient GPU memory"
			}
		case strings.Contains(low, "error loading model"),
			strings.Contains(low, "failed to load model"),
			strings.Contains(low, "failed to read tensor data"),
			strings.Contains(low, "exiting due to model loading error"):
			if reason == "" {
				reason = "model loading failed"
			}
		}
	}
	if loaded || reason == "" {
		return ""
	}
	// Message PRÉCIS selon la cause : n'affirmer l'incompatibilité que quand le
	// journal la montre vraiment (quant/architecture). Un échec générique de
	// chargement peut avoir bien d'autres causes (mémoire, fichier, tenseur) — on
	// renvoie alors vers le journal plutôt que d'accuser à tort le moteur.
	switch reason {
	case "quantization format not recognized by this engine",
		"model type/architecture unknown to this engine":
		return "Model incompatible with the engine: " + reason +
			". Choose another backend (edit the model → Engine)."
	case "insufficient GPU memory":
		return "Not enough VRAM to load this model with these parameters."
	default:
		return "The model could not load (" + reason +
			"). Open the engine log for details."
	}
}

// handleServiceLog (GET /api/service/log) : dernières lignes du journal du
// service, pour que l'UI puisse montrer POURQUOI le modèle ne se charge pas
// (fichier .gguf illisible, VRAM insuffisante, bibliothèque manquante…) au lieu
// d'un « chargement… » perpétuel sans explication.
func handleServiceLog(w http.ResponseWriter, r *http.Request) {
	n := 80
	if v := r.URL.Query().Get("n"); v != "" {
		if k, err := strconv.Atoi(v); err == nil && k > 0 && k <= 500 {
			n = k
		}
	}
	sendJSON(w, 200, map[string]any{"log": serviceLogTail(n)})
}

func handleVram(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, liveGPUs())
}

// liveGPUs lit la VRAM réellement présente (NVIDIA d'abord, sinon AMD).
// used/total sont en Mo, comme /api/vram.
func liveGPUs() []map[string]any {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return liveGPUsWithRunner(gpuRunner(ctx))
}

// GPU commands and parsers are shared by engine observations and machine metrics.
type gpuCommandRunner func(string, ...string) ([]byte, error)

var gpuQueries = []struct {
	id, name string
	args     []string
}{
	{"nvidia", "nvidia-smi", []string{"--query-gpu=name,memory.used,memory.total,utilization.gpu,temperature.gpu", "--format=csv,noheader,nounits"}},
	{"amd-static", "amd-smi", []string{"static", "--json"}},
	{"amd-metric", "amd-smi", []string{"metric", "--json"}},
	{"rocm", "rocm-smi", []string{"--showproductname", "--showmeminfo", "vram", "--showuse", "--showtemp", "--json"}},
}

func gpuRunner(ctx context.Context) gpuCommandRunner {
	return func(name string, args ...string) ([]byte, error) {
		cmd := hideCmd(exec.CommandContext(ctx, name, args...))
		cmd.WaitDelay = 100 * time.Millisecond
		return cmd.Output()
	}
}

func liveGPUsWithRunner(run gpuCommandRunner) []map[string]any {
	out, err := run(gpuQueries[0].name, gpuQueries[0].args...)
	gpus := parseNvidiaGPUs(out, err)
	if len(gpus) == 0 {
		gpus = amdVramGPUsWithRunner(run)
	}
	if len(gpus) == 0 {
		gpus = rocmVramGPUsWithRunner(run)
	}
	if gpus == nil {
		gpus = []map[string]any{}
	}
	return gpus
}

func parseNvidiaGPUs(out []byte, err error) []map[string]any {
	gpus := []map[string]any{}
	if err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			parts := strings.Split(line, ",")
			if len(parts) != 5 {
				continue
			}
			for i := range parts {
				parts[i] = strings.TrimSpace(parts[i])
			}
			used, _ := strconv.Atoi(parts[1])
			total, _ := strconv.Atoi(parts[2])
			util, _ := strconv.Atoi(parts[3])
			temp, _ := strconv.Atoi(parts[4])
			gpus = append(gpus, map[string]any{
				"name": parts[0], "used": used, "total": total, "util": util, "temp": temp,
			})
		}
	}
	return gpus
}

// handleRam renvoie la RAM système {used, total} en Mo (mêmes unités que
// /api/vram → l'UI divise par 1024 pour des Gio). La mesure est spécifique à
// l'OS (ramUsageMB : /proc/meminfo sous Linux, sysctl+vm_stat sur macOS,
// GlobalMemoryStatusEx sous Windows). total=0 → l'UI masque le bloc.
func handleRam(w http.ResponseWriter, r *http.Request) {
	used, total := ramUsageMB()
	sendJSON(w, 200, map[string]any{"used": used, "total": total})
}

func handleConfigEnv(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, publicEngineConfig())
}

// handleReasoning (POST {effort}) change l'effort de réflexion de la config
// ACTIVE à chaud : REASONING_EFFORT est relu par applySampling à chaque tour, il
// prend donc effet dès le prochain message, sans redémarrage du moteur. C'est le
// raccourci du composeur (à côté du bouton « postes distants ») pour ajuster le
// niveau sans rouvrir l'éditeur de preset.
//
// La valeur n'a d'effet réel que si le moteur tourne avec --jinja ; on ne montre
// le raccourci côté UI que lorsque le preset a déjà défini un effort (donc --jinja
// posé), et on n'ajoute rien ici — écrire --jinja imposerait un redémarrage, tout
// l'intérêt du raccourci étant justement de l'éviter.
//
// Effort accepté : "" (défaut du modèle), low, medium, high, xhigh. Une valeur
// inconnue est refusée pour ne pas glisser n'importe quoi dans chat_template_kwargs.
func handleReasoning(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Effort string `json:"effort"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	eff := strings.TrimSpace(req.Effort)
	switch eff {
	case "", "low", "medium", "high", "xhigh":
	default:
		sendJSON(w, 400, map[string]any{"ok": false, "error": "unknown effort"})
		return
	}
	if err := SetConfigKey("REASONING_EFFORT", eff); err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "effort": eff})
}

// handleBackends scans LOOM_HOME/backends/<name>/ for a llama-server binary,
// trying common build subpaths (build/bin, build-sm120/bin, bin, .).
// Returns [{name, path}].
func handleBackends(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, listBackendBins())
}

// listBackendBins scanne LOOM_HOME/backends/<name>/ pour un binaire llama-server
// (essaie les sous-chemins des différents générateurs CMake). Renvoie
// [{name, path}] — un par dossier de backend contenant un binaire.
func listBackendBins() []map[string]any {
	root := LoomHome() + "/backends"
	entries, err := os.ReadDir(root)
	if err != nil {
		return []map[string]any{}
	}
	subpaths := []string{
		"build/bin/llama-server", "build-sm120/bin/llama-server",
		"build/llama-server", "bin/llama-server", "llama-server",
		// Layout du générateur Visual Studio (multi-config) + suffixe .exe Windows.
		"build/bin/Release/llama-server.exe", "build/bin/llama-server.exe",
		"build/bin/Release/llama-server", "llama-server.exe",
	}
	out := []map[string]any{}
	for _, e := range entries {
		// e can be a directory or a symlink to one; either is fine.
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		for _, sp := range subpaths {
			p := root + "/" + name + "/" + sp
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
				out = append(out, map[string]any{"name": name, "path": p})
				break
			}
		}
	}
	return out
}

// handleBackendsCustom liste les seuls backends CUSTOM : les dossiers de
// backends/ hors moteurs gérés par les cartes ⚡ (prebuilt) et 🔧 (build
// canonique). Marque celui qui sert de moteur au modèle actif (in_use).
func handleBackendsCustom(w http.ResponseWriter, r *http.Request) {
	canonical := filepath.Base(defaultRepoDir()) // "llama.cpp"
	prebuilt := filepath.Base(prebuiltDir())     // "llama.cpp-prebuilt"
	cfgBin := ReadConfig()["BIN"]
	out := []map[string]any{}
	for _, b := range listBackendBins() {
		name, _ := b["name"].(string)
		if name == canonical || name == prebuilt {
			continue
		}
		path, _ := b["path"].(string)
		out = append(out, map[string]any{"name": name, "path": path, "in_use": samePath(path, cfgBin)})
	}
	sendJSON(w, 200, out)
}

// handleLlamacppUninstallCustom supprime le dossier d'un backend custom
// (backends/<name>). Refuse les moteurs gérés (canonique / prebuilt) et un
// backend actuellement utilisé par le modèle actif (il faut d'abord basculer de
// moteur pour ce modèle).
func handleLlamacppUninstallCustom(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !legacyControlDecode(w, r, &req) {
		return
	}
	name := sanitizeBackendName(req.Name)
	if name == "" {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "name required"})
		return
	}
	if name == filepath.Base(defaultRepoDir()) || name == filepath.Base(prebuiltDir()) {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "this engine is managed from the ⚡ / 🔧 cards"})
		return
	}
	dir, err := backendDir(name)
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if !isDir(dir) {
		sendJSON(w, 404, map[string]any{"ok": false, "error": "backend not found"})
		return
	}
	cfgBin := ReadConfig()["BIN"]
	for _, b := range listBackendBins() {
		if b["name"] == name {
			if p, _ := b["path"].(string); samePath(p, cfgBin) {
				sendJSON(w, 409, map[string]any{"ok": false, "error": "backend used by the active model — switch that model to another engine first"})
				return
			}
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

// handleModels lists *.gguf files (size in bytes) for the preset editor's model
// picker, dans LOOM_HOME ET dans les dossiers supplémentaires déclarés (disque
// externe…). "value" est ce qu'il faut écrire dans MODEL= : un simple nom de
// fichier pour LOOM_HOME (compatibilité avec l'existant), le chemin complet
// pour un dossier externe.
func handleModels(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, localModelEntries())
}

// localModelEntries lists the GGUF files of the model folders, whichever
// engine is serving at the moment.
func localModelEntries() []map[string]any {
	out := []map[string]any{}
	seen := map[string]bool{}
	home := LoomHome()
	for _, dir := range modelDirs() {
		isHome := normDir(dir) == normDir(home) || normDir(dir) == normDir(modelsDir())
		for _, g := range listGGUFFiles(dir) {
			if seen[normDir(g.Path)] {
				continue
			}
			seen[normDir(g.Path)] = true
			parent := filepath.Dir(g.Path)
			value := g.Path
			if isHome && normDir(parent) == normDir(dir) {
				value = g.Name
			}
			// `dir` = dossier déclaré (pas le snapshots/ HF) : le sélecteur
			// groupe les GGUF de base, pas chaque sous-dossier.
			m := map[string]any{
				"name": g.Name, "size": g.Size, "value": value,
				"path": g.Path, "dir": dir, "home": isHome,
				"mmproj": ggufIsMmproj(g.Name),
			}
			if _, total, ok := shardInfo(g.Name); ok {
				m["shards"] = total
				m["size"] = shardFamilySize(parent, g.Name)
				if missing := shardFamilyMissing(parent, g.Name); len(missing) > 0 {
					m["missing"] = missing
				}
			}
			out = append(out, m)
		}
	}
	return out
}

func handlePresets(w http.ResponseWriter, r *http.Request) {
	list, err := ListPresets()
	if err != nil {
		sendJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	store := loadBenchStore()
	out := []map[string]any{}
	for _, p := range list {
		item := map[string]any{"id": p.ID, "name": p.Name, "active": p.Active}
		if content, err := ReadPreset(p.ID); err == nil {
			env := parseEnv(content)
			if m := strings.TrimSpace(env["MODEL"]); m != "" {
				item["model"] = m
			}
			// A preset can run its own llama.cpp build (BIN); the library names it.
			if bin := strings.TrimSpace(env["BIN"]); bin != "" {
				item["bin"] = bin
			}
			if q := detectQuant(content); q != "" {
				item["quant"] = q
			}
			if c := presetCtx(content); c != "" {
				item["ctx"] = c
			}
			if r := presetReasoning(content); reasoningActive(r) {
				item["reasoning"] = strings.ToLower(r)
			}
			// Vision : le preset charge un projecteur multimodal (MMPROJ) → il sait
			// recevoir des images. L'UI affiche un œil pour le repérer sans ouvrir
			// les options (issue #35).
			if strings.TrimSpace(parseEnv(content)["MMPROJ"]) != "" {
				item["vision"] = true
			}
		}
		if sb, ok := store[p.ID]; ok {
			item["bench"] = map[string]any{
				"prefill": sb.Result.PromptPerSecond,
				"decode":  sb.Result.PredictedPerSec,
				"at":      sb.At,
			}
		}
		out = append(out, item)
	}
	sendJSON(w, 200, out)
}

// handlePresetsOrder enregistre l'ordre d'affichage des presets (drag & drop de
// l'UI). On stocke la liste d'IDs telle quelle ; ListPresets s'en sert ensuite.
func handlePresetsOrder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := savePresetOrder(req.IDs); err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

func handlePreset(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		sendJSON(w, 200, map[string]any{"id": "", "name": "", "content": formatEnv(newPresetSeed())})
		return
	}
	content, err := ReadPreset(id)
	if err != nil {
		sendJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	sendJSON(w, 200, map[string]any{"id": id, "name": presetDisplayName(content, id), "content": presetWithoutCredentials(content)})
}

// presetSaveReq is the preset editor payload. `id` identifies an existing
// preset to update ("" creates a new one); `name` is the display name.
type presetSaveReq struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Content     string `json:"content"`
	DeleteModel bool   `json:"deleteModel"`
}

// saveReq is the skill editor payload (skills keep name-as-identity + rename).
type saveReq struct {
	Name    string `json:"name"`
	Old     string `json:"old"`
	Content string `json:"content"`
}

func handlePresetSave(w http.ResponseWriter, r *http.Request) {
	var req presetSaveReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	newID, err := SavePreset(req.ID, req.Name, req.Content)
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "id": newID, "name": req.Name})
}

func handlePresetDelete(w http.ResponseWriter, r *http.Request) {
	var req presetSaveReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	// Capture the referenced model before the preset file disappears, so we can
	// optionally delete the .gguf alongside it.
	model := ""
	if req.DeleteModel {
		if content, err := ReadPreset(req.ID); err == nil {
			model = modelFromPresetContent(content)
		}
	}
	if err := DeletePreset(req.ID); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	modelDeleted, modelErr := "", ""
	if req.DeleteModel && model != "" {
		if err := deleteModelFile(model); err != nil {
			modelErr = err.Error()
		} else {
			modelDeleted = model
		}
	}
	sendJSON(w, 200, map[string]any{"ok": true, "modelDeleted": modelDeleted, "modelError": modelErr})
}

// handleAgent renvoie l'état du mode agent ET la liste des pages mémoire (que
// l'IA gère via les outils mem_*) — un seul aller-retour pour l'UI. La clé
// "skills" est conservée en miroir de "pages" pour l'ancien portail loom.local.
func handleAgent(w http.ResponseWriter, r *http.Request) {
	pages := MemList()
	out := []map[string]any{}
	for _, p := range pages {
		out = append(out, map[string]any{"name": p.Name, "desc": p.Title})
	}
	sendJSON(w, 200, map[string]any{"enabled": agentEnabled(), "compact": compactEnabled(), "mem_mode": string(memMode()), "pages": out, "skills": out})
}

// handleMemoryMode lit/écrit le mode mémoire (off / ondemand).
//
//	GET  → {mode}
//	POST {mode} → persiste MEM_MODE
func handleMemoryMode(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req struct {
			Mode string `json:"mode"`
		}
		if !legacyControlDecode(w, r, &req) {
			return
		}
		m := MemOff
		switch MemMode(strings.ToLower(strings.TrimSpace(req.Mode))) {
		case MemOff:
			m = MemOff
		case MemOnDemand:
			m = MemOnDemand
		}
		if err := setMemMode(m); err != nil {
			sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
	}
	sendJSON(w, 200, map[string]any{"ok": true, "mode": string(memMode())})
}

// handleCompactToggle active/désactive le compactage automatique du contexte
// (config.env COMPACT). On=compacte (défaut), off=jamais.
func handleCompactToggle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		On bool `json:"on"`
	}
	if !legacyControlDecode(w, r, &req) {
		return
	}
	val := ""
	if !req.On {
		val = "off"
	}
	if err := SetConfigKey("COMPACT", val); err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "compact": compactEnabled()})
}

func handleAgentToggle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		On bool `json:"on"`
	}
	if !legacyControlDecode(w, r, &req) {
		return
	}
	if err := setAgentEnabled(req.On); err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "enabled": agentEnabled()})
}

// handleInternet pilote l'accès web de l'IA (serveur Crawl4AI).
//
//	GET  → {enabled, url, reachable}
//	POST {enabled, url, key} → enregistre CRAWL4AI_URL / CRAWL4AI_KEY + le
//	drapeau .internet_enabled. La clé n'est jamais relue par GET (juste un indice).
//
// handleAPIKey expose et pilote la clé d'accès à l'endpoint compatible OpenAI
// (llama-server /v1). GET renvoie l'état ; POST {action:"generate"|"set"|"clear"|"require",
// key?, on?} l'écrit. generate/set/clear redémarrent le moteur ; require n'en
// génère une (et redémarre) que si l'obligation s'allume sans clé existante.
func handleAPIKey(w http.ResponseWriter, r *http.Request) {
	generated := ""
	if r.Method == http.MethodPost {
		var req struct {
			Action string `json:"action"`
			Key    string `json:"key"`
			On     bool   `json:"on"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		restart := false
		switch req.Action {
		case "generate":
			generated = genAPIKey()
			if err := writeAPIKey(generated); err != nil {
				sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			restart = true
		case "set":
			if err := writeAPIKey(strings.TrimSpace(req.Key)); err != nil {
				sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			restart = true
		case "clear":
			if apiKeyRequired() {
				sendJSON(w, 400, map[string]any{"ok": false, "error": "key required: disable the requirement first"})
				return
			}
			if err := writeAPIKey(""); err != nil {
				sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			restart = true
		case "require":
			had := readAPIKey()
			if err := setAPIKeyRequired(req.On); err != nil {
				sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			restart = req.On && had != readAPIKey()
		default:
			sendJSON(w, 400, map[string]any{"ok": false, "error": "unknown action"})
			return
		}
		if restart && serviceIsActive() {
			_ = serviceAction("restart")
		}
	}
	k := readAPIKey()
	out := map[string]any{
		"ok":       true,
		"set":      k != "",
		"masked":   maskAPIKey(k),
		"required": apiKeyRequired(),
		"port":     LLMPort(),
		"host":     localIP(),
	}
	if generated != "" {
		out["key"] = generated
	}
	sendJSON(w, 200, out)
}

// localIP best-effort renvoie l'IPv4 LAN primaire de la machine (l'IP source du
// trafic sortant), ou "localhost" à défaut. Sert à annoncer l'endpoint OpenAI
// avec une adresse correcte sur le réseau local MÊME quand l'UI est atteinte via
// le tunnel loom.local (où location.hostname serait le domaine du relais, faux).
func localIP() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return "localhost"
	}
	defer conn.Close()
	if a, ok := conn.LocalAddr().(*net.UDPAddr); ok && a.IP != nil {
		return a.IP.String()
	}
	return "localhost"
}

func handleInternet(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req struct {
			Enabled *bool   `json:"enabled"`
			URL     *string `json:"url"`
			Key     *string `json:"key"`
			Engine  *string `json:"engine"`
		}
		if !legacyControlDecode(w, r, &req) {
			return
		}
		// Moteur web : "go" (intégré, rien à installer) ou "crawl4ai" (serveur
		// externe, rendu JavaScript).
		if req.Engine != nil {
			if err := setWebEngine(strings.ToLower(strings.TrimSpace(*req.Engine))); err != nil {
				sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
				return
			}
		}
		// Clé d'accès au serveur Crawl4AI : chaîne vide = on l'enlève.
		if req.Key != nil {
			if err := writeCrawlKey(strings.TrimSpace(*req.Key)); err != nil {
				sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			reachMu.Lock()
			reachURL = ""
			reachMu.Unlock()
		}
		if req.URL != nil {
			u := strings.TrimRight(strings.TrimSpace(*req.URL), "/")
			if err := SetConfigKey("CRAWL4AI_URL", u); err != nil {
				sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			reachMu.Lock()
			reachURL = "" // invalide le cache de reachability
			reachMu.Unlock()
		}
		if req.Enabled != nil {
			if err := setInternetEnabled(*req.Enabled); err != nil {
				sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
				return
			}
		}
	}
	// La clé n'est JAMAIS renvoyée en clair : l'UI n'a besoin que de savoir
	// qu'elle existe (et de ses 4 derniers caractères pour la reconnaître).
	key, hint := crawl4aiKey(), ""
	if n := len([]rune(key)); n > 4 {
		hint = "…" + string([]rune(key)[n-4:])
	} else if key != "" {
		hint = "…"
	}
	sendJSON(w, 200, map[string]any{
		"ok":        true,
		"enabled":   getBool(bkState, "internet"),
		"engine":    webEngine(),
		"url":       crawl4aiURL(),
		"reachable": crawlReachable(),
		"key_set":   key != "",
		"key_hint":  hint,
	})
}

// ─── Serveurs MCP ────────────────────────────────────────────────────────────
//
// Gestion des serveurs MCP depuis l'UI. Même modèle de protection que le reste
// de /api/* : la clé web est le seul garde. Un serveur MCP stdio exécute du code
// arbitraire sur l'hôte, au même titre que l'outil `bash` du mode agent — donc
// réservé de fait au propriétaire de la machine qui détient la clé.

// mcpSaveReq est le payload d'ajout/édition d'un serveur MCP.
type mcpSaveReq struct {
	Name         string            `json:"name"`
	Command      string            `json:"command"`
	Args         []string          `json:"args"`
	Env          map[string]string `json:"env"`
	URL          string            `json:"url"`
	Headers      map[string]string `json:"headers"`
	Enabled      *bool             `json:"enabled"`
	Type         string            `json:"type"`
	Description  *string           `json:"description"`
	Exposure     string            `json:"exposure"`
	ExposureOnly bool              `json:"exposure_only"`
	CreateOnly   bool              `json:"create_only"`
}

// handleMCP renvoie l'état de tous les serveurs MCP configurés (connexion tentée
// pour ceux activés → l'UI voit l'état réel + les outils découverts).
func handleMCP(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) {
		return
	}
	respondMCPStatus(w, nil)
}

func respondMCPStatus(w http.ResponseWriter, fields map[string]any) {
	w.Header().Set("Cache-Control", "no-store")
	list, exposed, err := mcpMgr.StatusWithTools()
	if err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	state, _ := loadGatewayState()
	if fields == nil {
		fields = make(map[string]any)
	}
	fields["ok"] = true
	fields["servers"] = list
	fields["tool_mode"] = effectiveMCPMode(state.ToolMode)
	fields["token_budget"] = estimateMCPBudget(list, exposed, state.ToolMode)
	sendJSON(w, 200, fields)
}

// handleMCPSave ajoute ou remplace un serveur MCP.
func handleMCPSave(w http.ResponseWriter, r *http.Request) {
	var req mcpSaveReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	cfg := MCPServerConfig{
		Type:     req.Type,
		Command:  strings.TrimSpace(req.Command),
		Args:     req.Args,
		Env:      req.Env,
		URL:      strings.TrimSpace(req.URL),
		Headers:  req.Headers,
		Enabled:  enabled,
		Exposure: req.Exposure,
	}
	if req.Description != nil {
		cfg.Description = strings.TrimSpace(*req.Description)
	}
	if cfg.URL != "" && !resources.ValidMCPURL(cfg.URL) {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "expected an HTTP(S) URL without embedded credentials"})
		return
	}
	opts := mcpSaveOptions{createOnly: req.CreateOnly, preserveExisting: true, exposureOnly: req.ExposureOnly, enabled: req.Enabled, description: req.Description}
	if err := setMCPServer(req.Name, cfg, opts); err != nil {
		code := http.StatusBadRequest
		if err == errMCPAdoptConflict {
			code = http.StatusConflict
		}
		sendJSON(w, code, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	respondMCPStatus(w, nil)
}

// handleMCPDelete retire un serveur MCP.
func handleMCPDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := DeleteMCPServer(req.Name); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

// handleMCPToggle active/désactive un serveur MCP.
func handleMCPToggle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		On   bool   `json:"on"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := SetMCPServerEnabled(req.Name, req.On); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	respondMCPStatus(w, nil)
}

// handleMCPTool masque/démasque un outil précis d'un serveur.
func handleMCPTool(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		Tool string `json:"tool"`
		On   bool   `json:"on"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := SetMCPToolEnabled(req.Name, req.Tool, req.On); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	respondMCPStatus(w, nil)
}

// handleMCPTest force une reconnexion d'un serveur et renvoie son état (bouton
// « tester/rafraîchir » de l'UI).
func handleMCPTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	servers, err := LoadMCPConfig()
	if err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	cfg, ok := servers[req.Name]
	if !ok || !cfg.Enabled {
		respondMCPStatus(w, nil)
		return
	}
	mcpInvalidate(req.Name)
	started := time.Now()
	mcpMgr.Ensure(req.Name, cfg)
	respondMCPStatus(w, map[string]any{"latency_ms": time.Since(started).Milliseconds()})
}

// handleMem / handleMemSave / handleMemDelete : éditeur web des pages mémoire
// (memory/<nom>.md). Payload partagé saveReq (name/old/content) ; "name" = nom
// de fichier de la page.
func handleMem(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		sendJSON(w, 200, map[string]any{"name": "", "content": "# new page\n\nWrite here what Loom should remember between sessions.\n"})
		return
	}
	c := MemContent(name)
	if c == "" {
		sendJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	sendJSON(w, 200, map[string]any{"name": name, "content": c})
}

func handleMemSave(w http.ResponseWriter, r *http.Request) {
	var req saveReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := MemSave(req.Name, req.Old, req.Content); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "name": req.Name})
}

func handleMemDelete(w http.ResponseWriter, r *http.Request) {
	var req saveReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := MemDelete(req.Name); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

// --- Chiffrement de la mémoire -----------------------------------------------

// handleMemHealth renvoie l'état de santé (chiffré ? verrouillé ? pages lisibles ?
// copies du keyvault, snapshots…). Sans secret, sûr à appeler à tout moment.
func handleMemHealth(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, memHealth())
}

// handleMemEncrypt active le chiffrement. Le corps porte le mot de passe mémoire.
// La réponse contient la CLÉ DE RÉCUPÉRATION, à afficher UNE fois : elle n'est
// jamais reconsultable ensuite.
func handleMemEncrypt(w http.ResponseWriter, r *http.Request) {
	done, ok := loginWork(w, r)
	if !ok {
		return
	}
	defer done()
	var req struct {
		Password string `json:"password"`
	}
	if !legacyControlDecode(w, r, &req) {
		return
	}
	rec, err := EnableMemEncryption(req.Password)
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "recovery": rec, "health": memHealth()})
}

// handleMemDecrypt remet la mémoire en clair (exige d'être déverrouillé).
func handleMemDecrypt(w http.ResponseWriter, r *http.Request) {
	if err := DisableMemEncryption(); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "health": memHealth()})
}

// handleMemUnlock déverrouille la mémoire : accepte le mot de passe OU la clé de
// récupération (on tente les deux formes). Charge la DEK en RAM.
func handleMemUnlock(w http.ResponseWriter, r *http.Request) {
	done, ok := loginWork(w, r)
	if !ok {
		return
	}
	defer done()
	var req struct {
		Secret string `json:"secret"`
	}
	if !legacyControlDecode(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Secret) == "" {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "empty secret"})
		return
	}
	v, err := loadVault()
	if err != nil || v == nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "no keyvault (memory not encrypted?)"})
		return
	}
	dek, kind, err := v.unlockWith(req.Secret)
	if err != nil {
		// La clé de récupération se saisit avec tirets/espaces : on retente normalisée.
		if d2, k2, e2 := v.unlockWith(normalizeRecovery(req.Secret)); e2 == nil {
			dek, kind, err = d2, k2, e2
		}
	}
	if err != nil {
		sendJSON(w, 401, map[string]any{"ok": false, "error": "incorrect secret"})
		return
	}
	setMemDEK(dek)
	resumeMemMigration()    // si une migration attendait le déverrouillage
	reloadEncryptedStores() // recharge la conversation chiffrée en RAM
	// Migration douce : chiffre les conversations restées en clair (ex. mémoire
	// activée avant que le chiffrement des conversations existe). Idempotent :
	// n'encode que ce qui ne l'est pas encore.
	if memEncActive() && memUnlocked() {
		_ = reencryptChatStores()
	}
	sendJSON(w, 200, map[string]any{"ok": true, "kind": kind, "health": memHealth()})
}

// handleMemAddKey ajoute un nouveau wrap au coffre DÉJÀ OUVERT (DEK en RAM), sans
// re-chiffrer. Sert à la migration douce : quand on déverrouille avec l'ancien
// mot de passe, le client ajoute la clé d'API comme wrap pour que le
// déverrouillage automatique marche ensuite. Zéro-connaissance préservé : le
// serveur ne stocke pas ce secret, il ne fait que l'enfermer dans le coffre.
func handleMemAddKey(w http.ResponseWriter, r *http.Request) {
	done, ok := loginWork(w, r)
	if !ok {
		return
	}
	defer done()
	var req struct {
		Secret string `json:"secret"`
	}
	if !legacyControlDecode(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Secret) == "" {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "empty secret"})
		return
	}
	dek, err := currentDEK()
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "memory locked"})
		return
	}
	v, _ := loadVault()
	if v == nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "no vault"})
		return
	}
	if _, _, e := v.unlockWith(req.Secret); e == nil {
		sendJSON(w, 200, map[string]any{"ok": true}) // déjà un wrap pour ce secret
		return
	}
	if err := v.addSecretWrap(dek, wrapPassword, "API key", req.Secret); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := saveVault(v); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

// handleMemLock purge la DEK de la RAM (reverrouille sans redémarrer).
func handleMemLock(w http.ResponseWriter, r *http.Request) {
	clearMemDEK()
	sendJSON(w, 200, map[string]any{"ok": true, "health": memHealth()})
}

// handleMemSnapshots : GET liste les snapshots, POST {id} en restaure un.
func handleMemSnapshots(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req struct {
			ID string `json:"id"`
		}
		if !legacyControlDecode(w, r, &req) {
			return
		}
		if err := restoreSnapshot(req.ID); err != nil {
			sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "snapshots": listSnapshots()})
}

func handleSwitch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		N int `json:"n"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	list, err := ListPresets()
	if err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if req.N < 1 || req.N > len(list) {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "index out of bounds"})
		return
	}
	target := list[req.N-1]
	// On écrit config.env TOUT DE SUITE (c'est lui qui décide du preset actif),
	// puis on répond — le redémarrage du service part en arrière-plan. Passer par
	// SwitchToPreset bloquait la réponse pendant tout l'arrêt de llama-server plus
	// les 2 s de vérification de checkStarted : côté UI, le clic paraissait mou et
	// la sélection ne bougeait qu'au bout de plusieurs secondes, pour rien.
	clearOAIRuntime()
	if err := applyPresetFile(target.Path); err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	fmt.Printf("%s config.env <- %s\n", green("[ok]"), filepath.Base(target.Path))
	fmt.Println(dim("[info] restarting engine..."))
	go func() {
		if err := localEngine().Load(context.Background(), ModelConfig{}); err != nil {
			fmt.Printf("%s restart after switching: %v\n", red("[ERREUR]"), err)
		}
	}()
	sendJSON(w, 200, map[string]any{"ok": true, "preset": target.Name})
}

func handleLoadModel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string `json:"model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	clearOAIRuntime()
	if err := loadNakedModel(req.Model); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	fmt.Printf("%s bare model <- %s\n", green("[ok]"), filepath.Base(strings.TrimSpace(req.Model)))
	fmt.Println(dim("[info] restarting engine..."))
	go func() {
		if err := localEngine().Load(context.Background(), ModelConfig{}); err != nil {
			fmt.Printf("%s restart after loading: %v\n", red("[ERREUR]"), err)
		}
	}()
	sendJSON(w, 200, map[string]any{"ok": true, "model": strings.TrimSpace(req.Model)})
}

func handleUnload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string `json:"model"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req)
	clearOAIRuntime()
	if err := localEngine().Unload(r.Context(), strings.TrimSpace(req.Model)); err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	fmt.Println(green("[ok]") + " model unloaded")
	sendJSON(w, 200, map[string]any{"ok": true})
}

func handleApplyLive(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Content  string `json:"content"`
		PresetID string `json:"preset_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "empty configuration"})
		return
	}
	id := strings.TrimSpace(req.PresetID)
	clearOAIRuntime()
	if err := applyLiveConfig(req.Content, id); err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if id == "" {
		refreshRememberedNakedIfAny(req.Content)
	}
	go func() {
		if err := localEngine().Load(context.Background(), ModelConfig{}); err != nil {
			fmt.Printf("%s restart after configuration: %v\n", red("[ERREUR]"), err)
		}
	}()
	sendJSON(w, 200, map[string]any{"ok": true, "preset_id": id})
}

// handleNakedRemember : GET dit si CE .gguf a un souvenir ; POST fige le
// panneau pour le prochain chargement nu (sans redémarrer).
func handleNakedRemember(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		model := strings.TrimSpace(r.URL.Query().Get("model"))
		if model == "" {
			model = strings.TrimSpace(ReadConfig()["MODEL"])
		}
		rem := rememberedNaked(model)
		out := map[string]any{"ok": true, "remembered": rem != nil}
		if rem != nil {
			out["content"] = formatEnv(nakedLoadEnv(model))
		}
		sendJSON(w, 200, out)
		return
	}
	if r.Method != http.MethodPost {
		sendJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	var req struct {
		Content string `json:"content"`
		Model   string `json:"model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = strings.TrimSpace(ReadConfig()["MODEL"])
	}
	if strings.TrimSpace(req.Content) == "" {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "empty configuration"})
		return
	}
	if err := rememberNakedFromContent(model, req.Content); err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true})
}

func handleNakedDefaults(w http.ResponseWriter, r *http.Request) {
	model := strings.TrimSpace(r.URL.Query().Get("model"))
	if model == "" {
		model = strings.TrimSpace(ReadConfig()["MODEL"])
	}
	if model == "" {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "no model"})
		return
	}
	seed := nakedDefaults(model)
	meta := loadGGUFMetaForModel(model)
	sendJSON(w, 200, map[string]any{
		"ok":             true,
		"content":        formatEnv(seed),
		"ctx":            meta.ContextLength,
		"native_ctx":     meta.ContextLength,
		"arch":           meta.Arch,
		"n_layers":       meta.NLayers,
		"thinks":         meta.Thinks,
		"has_effort":     meta.HasEffort,
		"effort":         meta.EffortLevels,
		"effort_default": meta.EffortDefault,
		"nextn":          meta.NextN,
		"mmproj":         findMmprojNear(model),
	})
}

func handleLlamaFlags(w http.ResponseWriter, r *http.Request) {
	bin := strings.TrimSpace(ReadConfig()["BIN"])
	flags := llamaFlagsPublic(bin)
	sendJSON(w, 200, map[string]any{"ok": true, "bin": bin, "flags": flags})
}

func handleModelCaps(w http.ResponseWriter, r *http.Request) {
	model := strings.TrimSpace(r.URL.Query().Get("model"))
	if model == "" {
		model = strings.TrimSpace(ReadConfig()["MODEL"])
	}
	if model == "" {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "no model"})
		return
	}
	c := capsForModel(model)
	sendJSON(w, 200, map[string]any{
		"ok": true, "native_ctx": c.NativeCtx, "n_layers": c.NLayers,
		"thinks": c.Thinks, "has_effort": c.HasEffort, "effort": c.Effort,
		"effort_default": c.EffortDefault, "vision": c.Vision, "tools": c.Tools, "mmproj": c.Mmproj,
		"nextn": c.NextN, "arch": c.Arch,
	})
}

func handleEstimate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model   string `json:"model"`
		Content string `json:"content"`
	}
	if r.Method == http.MethodGet {
		req.Model = strings.TrimSpace(r.URL.Query().Get("model"))
	} else {
		if !legacyControlDecode(w, r, &req) {
			return
		}
	}
	if strings.TrimSpace(req.Model) == "" {
		req.Model = strings.TrimSpace(ReadConfig()["MODEL"])
	}
	if strings.TrimSpace(req.Model) == "" {
		sendJSON(w, 400, map[string]any{"ok": false, "error": "no model"})
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		req.Content = formatEnv(nakedLoadEnv(req.Model))
	}
	est := localEngine().Estimate(ModelConfig{Model: req.Model, Content: req.Content})
	sendJSON(w, 200, vramEstJSON(est))
}

// svcHandler returns an HTTP handler that triggers a start/stop/restart through
// the cross-platform serviceAction (systemd sous Linux, supervision PID-file
// sous Windows — voir sys_service_*.go). C'est ce qui permet à un client distant
// de relancer Loom.
func svcHandler(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if action == "start" || action == "restart" {
			if err := ensureLoomEngineBind(); err != nil {
				sendJSON(w, 200, map[string]any{"ok": false, "out": err.Error()})
				return
			}
			if err := preflightEngine(); err != nil {
				sendJSON(w, 200, map[string]any{"ok": false, "out": err.Error()})
				return
			}
		}
		err := serviceAction(action)
		msg := "ok"
		if err != nil {
			msg = err.Error()
		}
		sendJSON(w, 200, map[string]any{"ok": err == nil, "out": msg})
	}
}

// handleChat is the SSE proxy with tool-calling. The HTTP handler writes raw
// data: lines matching what the embedded JS expects (delta.content,
// delta.reasoning_content, delta.tool_used).
// handleBench runs `runBench` synchronously. Long enough (~30-60s) that we
// rely on the client side to show a spinner / disable the button.
func handleBench(w http.ResponseWriter, r *http.Request) {
	nPrompt, nPredict := 2000, 300
	if v := r.URL.Query().Get("prompt"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			nPrompt = parsed
		}
	}
	if v := r.URL.Query().Get("n"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			nPredict = parsed
		}
	}
	res, err := runBench(nPrompt, nPredict)
	if err != nil {
		sendJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "result": res})
}

// handleBenchLast returns the most recent persisted benchmark, or {ok:false}
// when none has been run yet.
func handleBenchLast(w http.ResponseWriter, r *http.Request) {
	sb := loadLastBench()
	if sb == nil {
		sendJSON(w, 200, map[string]any{"ok": false})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "result": sb.Result, "model": sb.Model, "at": sb.At})
}

// chatReq est le corps d'une requête de chat (commun au chat clair et au chat E2E).
//
// `messages` et `ctx_used`, que les clients envoyaient du temps où l'historique
// vivait dans le navigateur, ont été RETIRÉS : depuis que la conversation est
// possédée par le serveur (chat_conversation.go), plus personne ne les lisait.
// Les garder laissait croire qu'un client pouvait encore imposer son historique
// ou son décompte de contexte. Un client qui les envoie encore n'est pas gêné :
// le décodeur JSON ignore les champs qu'il ne connaît pas.
type chatReq struct {
	Temperature float64 `json:"temperature"`
	// Surcharges par requête, portées par les agents loom.local qui ont leurs
	// propres interrupteurs. nil = on prend la configuration de la machine.
	// ⚠️ Elles ne peuvent que RESTREINDRE, jamais rallumer (voir capsFromBody).
	// Tools/Skills : rétro-compat des anciens clients relais.
	Agent  *bool `json:"agent"`
	Tools  *bool `json:"tools"`
	Skills *bool `json:"skills"`
	// Surcharge par requête de l'accès internet (outils web) et des serveurs MCP.
	Internet *bool `json:"internet"`
	MCP      *bool `json:"mcp"`
	// Message = texte du tour à lancer (/api/chat/send) ; From = dernier Seq déjà
	// vu par le client (le flux d'abonnement rejoue Log[From:] puis suit le direct).
	Message string `json:"message"`
	From    int    `json:"from"`
	// Files = chemins relatifs des fichiers déposés juste avant par
	// /api/chat/upload ("uploads/rapport.pdf"). Ils sont annoncés au modèle en
	// tête du message (voir attachNote) ; le contenu, lui, reste sur le disque et
	// n'entre dans le contexte que si le modèle décide de le lire.
	Files []string `json:"files"`
}
