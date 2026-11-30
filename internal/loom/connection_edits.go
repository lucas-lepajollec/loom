package loom

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lucas-lepajollec/loom/internal/loom/resources"
)

// Modifier les skills et les serveurs MCP sans risque d'accident : chaque
// suppression ou modification garde l'état précédent pendant une semaine,
// d'où on peut le restaurer (une restauration est elle-même annulable). Les
// demandes des agents passent par la confirmation du propriétaire.

const (
	connHistoryKeep     = 7 * 24 * time.Hour
	connHistoryMax      = 120
	skillCopyMax        = 4 << 20 // copie gardée d'un skill supprimé
	skillFileMax        = 1 << 20
	connLogoMax         = 256 << 10
	skillsManageSubject = "skills.manage"
	connManageSubject   = "connections.manage"
)

// mcpChangeBy nomme l'auteur de l'écriture en cours (sous mcpConfigMu).
var mcpChangeBy string

var skillNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

type connRevision struct {
	ID      string            `json:"id"`
	Kind    string            `json:"kind"`   // mcp ou skill
	Name    string            `json:"name"`   // nom du serveur ou du skill
	Action  string            `json:"action"` // deleted ou changed
	At      int64             `json:"at"`
	Expires int64             `json:"expires"`
	By      string            `json:"by,omitempty"` // agent ou vide pour l'interface
	MCP     *MCPServerConfig  `json:"mcp,omitempty"`
	Files   map[string]string `json:"files,omitempty"` // skill : chemin → contenu (base64: préfixé)
	Dir     string            `json:"dir,omitempty"`   // skill : dossier relatif au dossier des skills
}

var connHistory struct {
	sync.Mutex
	loaded bool
	list   []connRevision
}

func connHistoryPath() string { return filepath.Join(LoomHome(), "connections-history.json") }

func connHistoryLoadLocked() {
	if connHistory.loaded {
		return
	}
	connHistory.loaded = true
	connHistory.list = nil
	if b, err := os.ReadFile(connHistoryPath()); err == nil {
		_ = json.Unmarshal(b, &connHistory.list)
	}
}

func connHistoryPruneLocked(now time.Time) {
	keep := connHistory.list[:0]
	for _, r := range connHistory.list {
		if r.Expires > now.UnixMilli() {
			keep = append(keep, r)
		}
	}
	connHistory.list = keep
	if n := len(connHistory.list); n > connHistoryMax {
		connHistory.list = append([]connRevision(nil), connHistory.list[n-connHistoryMax:]...)
	}
}

func connHistorySaveLocked() error {
	b, err := json.Marshal(connHistory.list)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(LoomHome(), 0700); err != nil {
		return err
	}
	return memWriteFileAtomic(connHistoryPath(), b, 0600)
}

func recordConnRevision(r connRevision) {
	now := time.Now()
	var id [8]byte
	_, _ = rand.Read(id[:])
	r.ID, r.At, r.Expires = hex.EncodeToString(id[:]), now.UnixMilli(), now.Add(connHistoryKeep).UnixMilli()
	connHistory.Lock()
	defer connHistory.Unlock()
	connHistoryLoadLocked()
	connHistoryPruneLocked(now)
	connHistory.list = append(connHistory.list, r)
	if err := connHistorySaveLocked(); err != nil {
		log.Printf("connections history: %v", err)
	}
}

// recordMCPChanges garde chaque serveur supprimé ou modifié entre deux
// versions de la configuration, quel que soit le chemin de la modification
// (Connexions, agent, import, éditeur de fichier).
func recordMCPChanges(before, after map[string]MCPServerConfig, by string) {
	for _, name := range slices.Sorted(maps.Keys(before)) {
		old := before[name]
		cur, ok := after[name]
		if ok && reflect.DeepEqual(old, cur) {
			continue
		}
		action := "changed"
		if !ok {
			action = "deleted"
		}
		cfg := old
		recordConnRevision(connRevision{Kind: "mcp", Name: name, Action: action, MCP: &cfg, By: by})
	}
}

// ---- Skills ----

func skillsRoot() (string, error) {
	dir := capabilitiesDir()
	if dir == "" {
		return "", errors.New("choose a capabilities folder first")
	}
	return filepath.Join(dir, "skills"), nil
}

func findFolderSkill(name string) (folderSkill, string, error) {
	root, err := skillsRoot()
	if err != nil {
		return folderSkill{}, "", err
	}
	for _, s := range readFolderSkills(root) {
		if s.Name == name {
			return s, root, nil
		}
	}
	return folderSkill{}, root, errors.New("skill not found")
}

// skillMarkdown vérifie un SKILL.md complet : un en-tête avec name et
// description, puis des instructions.
func checkSkillMarkdown(raw string) error {
	if len(raw) > skillFileMax || !utf8.ValidString(raw) {
		return errors.New("SKILL.md must be UTF-8 text under 1 MB")
	}
	meta, body := resources.ParseSkillMarkdown(raw)
	if strings.TrimSpace(meta["name"]) == "" || strings.TrimSpace(meta["description"]) == "" {
		return errors.New("SKILL.md needs a front matter with name and description")
	}
	if strings.TrimSpace(body) == "" {
		return errors.New("SKILL.md needs instructions after its front matter")
	}
	return nil
}

func newSkillMarkdown(name, description, body string) string {
	desc := strings.Join(strings.Fields(description), " ")
	b, _ := json.Marshal(desc)
	return "---\nname: " + name + "\ndescription: " + string(b) + "\n---\n\n" + strings.TrimSpace(body) + "\n"
}

// snapshotSkill copie les fichiers d'un skill pour pouvoir le restaurer.
func snapshotSkill(dir string) (map[string]string, error) {
	files, total := map[string]string{}, 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != dir && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules") {
				return errors.New("the skill holds hidden or dependency folders; remove it from its folder instead")
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("the skill holds links or special files; remove it from its folder instead")
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		total += len(b)
		if total > skillCopyMax {
			return errors.New("the skill is too large to keep a copy; remove it from its folder instead")
		}
		rel, _ := filepath.Rel(dir, path)
		if utf8.Valid(b) {
			files[filepath.ToSlash(rel)] = string(b)
		} else {
			files[filepath.ToSlash(rel)] = "base64:" + base64.StdEncoding.EncodeToString(b)
		}
		return nil
	})
	return files, err
}

func writeSkillFiles(dir string, files map[string]string) error {
	for rel, content := range files {
		clean, err := cleanRel(rel)
		if err != nil || clean == "." {
			return fmt.Errorf("invalid file %q", rel)
		}
		data := []byte(content)
		if strings.HasPrefix(content, "base64:") {
			if data, err = base64.StdEncoding.DecodeString(content[7:]); err != nil {
				return err
			}
		}
		path := filepath.Join(dir, filepath.FromSlash(clean))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		mode := os.FileMode(0644)
		if strings.HasPrefix(clean, "scripts/") {
			mode = 0755
		}
		if err := memWriteFileAtomic(path, data, mode); err != nil {
			return err
		}
	}
	return nil
}

var skillEditMu sync.Mutex

type skillEdit struct {
	Action      string `json:"action"` // create, save ou delete
	Name        string `json:"name"`
	Description string `json:"description,omitempty"` // create
	Body        string `json:"body,omitempty"`        // create : instructions
	Raw         string `json:"raw,omitempty"`         // save : SKILL.md complet
	Expect      string `json:"expect,omitempty"`      // save : SKILL.md lu avant la modification
}

func applySkillEdit(e skillEdit, by string) (string, error) {
	skillEditMu.Lock()
	defer skillEditMu.Unlock()
	switch e.Action {
	case "create":
		if !skillNameRe.MatchString(e.Name) {
			return "", errors.New("skill names use lowercase letters, digits and dashes")
		}
		root, err := skillsRoot()
		if err != nil {
			return "", err
		}
		if _, _, err := findFolderSkill(e.Name); err == nil {
			return "", errors.New("a skill with this name already exists")
		}
		dir := filepath.Join(root, e.Name)
		if _, err := os.Lstat(dir); err == nil {
			return "", errors.New("a folder with this name already exists")
		}
		raw := newSkillMarkdown(e.Name, e.Description, e.Body)
		if err := checkSkillMarkdown(raw); err != nil {
			return "", err
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			return "", err
		}
		if err := memWriteFileAtomic(filepath.Join(dir, "SKILL.md"), []byte(raw), 0644); err != nil {
			return "", err
		}
		return e.Name, nil
	case "save":
		s, _, err := findFolderSkill(e.Name)
		if err != nil {
			return "", err
		}
		if err := checkSkillMarkdown(e.Raw); err != nil {
			return "", err
		}
		path := filepath.Join(s.Dir, "SKILL.md")
		old, err := readSmall(path)
		if err != nil {
			return "", err
		}
		if e.Expect != "" && e.Expect != old {
			return "", errors.New("the skill changed since it was opened; reopen it before saving")
		}
		if old == e.Raw {
			return e.Name, nil
		}
		root, _ := skillsRoot()
		rel, _ := filepath.Rel(root, s.Dir)
		recordConnRevision(connRevision{Kind: "skill", Name: e.Name, Action: "changed", Files: map[string]string{"SKILL.md": old}, Dir: filepath.ToSlash(rel), By: by})
		return e.Name, memWriteFileAtomic(path, []byte(e.Raw), 0644)
	case "delete":
		s, root, err := findFolderSkill(e.Name)
		if err != nil {
			return "", err
		}
		files, err := snapshotSkill(s.Dir)
		if err != nil {
			return "", err
		}
		rel, _ := filepath.Rel(root, s.Dir)
		recordConnRevision(connRevision{Kind: "skill", Name: e.Name, Action: "deleted", Files: files, Dir: filepath.ToSlash(rel), By: by})
		if err := os.RemoveAll(s.Dir); err != nil {
			return "", err
		}
		// Les liens vers ce skill dans les dossiers des CLI deviennent orphelins :
		// Connexions les signale et « Relier » les retire.
		return e.Name, nil
	}
	return "", errors.New("unknown skill action")
}

// ---- Restauration ----

func restoreConnRevision(id, by string) (connRevision, error) {
	connHistory.Lock()
	connHistoryLoadLocked()
	connHistoryPruneLocked(time.Now())
	i := slices.IndexFunc(connHistory.list, func(r connRevision) bool { return r.ID == id })
	if i < 0 {
		connHistory.Unlock()
		return connRevision{}, errors.New("this change can no longer be restored")
	}
	r := connHistory.list[i]
	connHistory.Unlock()
	switch r.Kind {
	case "mcp":
		if r.MCP == nil {
			return r, errors.New("nothing to restore")
		}
		mcpConfigMu.Lock()
		config, err := loadMCPConfigForWriteLocked()
		if err == nil {
			next := maps.Clone(config)
			next[r.Name] = *r.MCP
			mcpChangeBy = by
			err = saveMCPConfigLocked(next)
			mcpChangeBy = ""
		}
		mcpConfigMu.Unlock()
		if err != nil {
			return r, err
		}
		mcpInvalidate(r.Name)
	case "skill":
		root, err := skillsRoot()
		if err != nil {
			return r, err
		}
		rel, err := cleanRel(r.Dir)
		if err != nil || rel == "." {
			return r, errors.New("invalid skill folder")
		}
		dir := filepath.Join(root, filepath.FromSlash(rel))
		skillEditMu.Lock()
		defer skillEditMu.Unlock()
		if _, err := os.Stat(dir); err == nil {
			// L'état actuel reste lui aussi restaurable.
			if cur, err := snapshotSkill(dir); err == nil {
				recordConnRevision(connRevision{Kind: "skill", Name: r.Name, Action: "changed", Files: cur, Dir: r.Dir, By: by})
			}
		}
		if err := writeSkillFiles(dir, r.Files); err != nil {
			return r, err
		}
	default:
		return r, errors.New("unknown change")
	}
	connHistory.Lock()
	connHistoryLoadLocked()
	connHistory.list = slices.DeleteFunc(connHistory.list, func(x connRevision) bool { return x.ID == id })
	_ = connHistorySaveLocked()
	connHistory.Unlock()
	return r, nil
}

type connRevisionView struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Name    string   `json:"name"`
	Action  string   `json:"action"`
	At      int64    `json:"at"`
	Expires int64    `json:"expires"`
	By      string   `json:"by,omitempty"`
	Files   []string `json:"files,omitempty"`
}

func listConnRevisions() []connRevisionView {
	connHistory.Lock()
	defer connHistory.Unlock()
	connHistoryLoadLocked()
	connHistoryPruneLocked(time.Now())
	out := make([]connRevisionView, 0, len(connHistory.list))
	for i := len(connHistory.list) - 1; i >= 0; i-- {
		r := connHistory.list[i]
		v := connRevisionView{ID: r.ID, Kind: r.Kind, Name: r.Name, Action: r.Action, At: r.At, Expires: r.Expires, By: r.By}
		for f := range r.Files {
			v.Files = append(v.Files, f)
		}
		sort.Strings(v.Files)
		out = append(out, v)
	}
	return out
}

// ---- Logos ----

type connLogo struct {
	Type      string `json:"type"`
	At        int64  `json:"at"`
	Versioned bool   `json:"versioned,omitempty"`
}

var connLogos struct {
	sync.Mutex
	loaded bool
	list   map[string]connLogo
}

var connLogoKeyRe = regexp.MustCompile(`^(mcp|skill|engine):[A-Za-z0-9._-]{1,96}$`)
var connLogoTypes = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif", "image/svg+xml": ".svg"}

func connLogoDir() string { return filepath.Join(LoomHome(), "connection-logos") }

func connLogosLoadLocked() {
	if connLogos.loaded {
		return
	}
	connLogos.loaded = true
	connLogos.list = map[string]connLogo{}
	if b, err := os.ReadFile(filepath.Join(connLogoDir(), "index.json")); err == nil {
		_ = json.Unmarshal(b, &connLogos.list)
	}
}

func validConnLogoKey(key string) bool {
	if connLogoKeyRe.MatchString(key) {
		return true
	}
	// A capabilities folder can contain qualified skill names and spaces.
	name, skill := strings.CutPrefix(key, "skill:")
	return skill && utf8.ValidString(name) && len(name) > 0 && len(name) <= 511 &&
		!strings.ContainsAny(name, "/\\\x00\r\n")
}

func connLogoFile(key string, l connLogo) string {
	name := strings.ReplaceAll(key, ":", "_")
	if !connLogoKeyRe.MatchString(key) {
		sum := sha256.Sum256([]byte(key))
		name = "skill-" + hex.EncodeToString(sum[:])
	}
	if l.Versioned {
		name = fmt.Sprintf("%s-%d", name, l.At)
	}
	return filepath.Join(connLogoDir(), name+connLogoTypes[l.Type])
}

// detectLogoType reconnaît l'image par son contenu, jamais par ce qui est annoncé.
func detectLogoType(b []byte) (string, error) {
	if len(b) == 0 || len(b) > connLogoMax {
		return "", errors.New("logos are images up to 256 KB")
	}
	if ct := http.DetectContentType(b); connLogoTypes[ct] != "" && ct != "image/svg+xml" {
		return ct, nil
	}
	head := strings.ToLower(strings.TrimSpace(string(b[:min(len(b), 512)])))
	if utf8.Valid(b) && (strings.HasPrefix(head, "<svg") || strings.HasPrefix(head, "<?xml")) && strings.Contains(strings.ToLower(string(b)), "<svg") {
		return "image/svg+xml", nil
	}
	return "", errors.New("logos are PNG, JPEG, WebP, GIF or SVG images")
}

func setConnLogo(key string, data []byte) error {
	if !validConnLogoKey(key) {
		return errors.New("invalid logo key")
	}
	typ := ""
	if len(data) > 0 {
		var err error
		if typ, err = detectLogoType(data); err != nil {
			return err
		}
	}
	connLogos.Lock()
	defer connLogos.Unlock()
	connLogosLoadLocked()
	old, existed := connLogos.list[key]
	if len(data) == 0 && !existed {
		return nil
	}
	next := maps.Clone(connLogos.list)
	var filename string
	if len(data) > 0 {
		logo := connLogo{Type: typ, At: max(time.Now().UnixMilli(), old.At+1), Versioned: true}
		if err := os.MkdirAll(connLogoDir(), 0700); err != nil {
			return err
		}
		filename = connLogoFile(key, logo)
		if err := memWriteFileAtomic(filename, data, 0600); err != nil {
			return err
		}
		next[key] = logo
	} else {
		delete(next, key)
	}
	b, _ := json.Marshal(next)
	if err := memWriteFileAtomic(filepath.Join(connLogoDir(), "index.json"), b, 0600); err != nil {
		if filename != "" {
			_ = os.Remove(filename)
		}
		return err
	}
	connLogos.list = next
	if existed && connLogoFile(key, old) != filename {
		_ = os.Remove(connLogoFile(key, old))
	}
	return nil
}

func listConnLogos() map[string]int64 {
	connLogos.Lock()
	defer connLogos.Unlock()
	connLogosLoadLocked()
	out := map[string]int64{}
	for k, l := range connLogos.list {
		out[k] = l.At
	}
	return out
}

// ---- HTTP ----

func handleSkillEdit(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var e skillEdit
	if !workspaceDecode(w, r, &e) {
		return
	}
	name, err := applySkillEdit(e, "")
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	resp := capabilitiesFolderState()
	resp["ok"], resp["name"] = true, name
	sendJSON(w, 200, resp)
}

func handleConnHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if !workspaceMethod(w, r, http.MethodGet) {
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "history": listConnRevisions(), "keep_ms": connHistoryKeep.Milliseconds()})
		return
	}
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if !workspaceDecode(w, r, &req) {
		return
	}
	rev, err := restoreConnRevision(req.ID, "")
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "kind": rev.Kind, "name": rev.Name})
}

func handleConnLogo(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if !workspaceMethod(w, r, http.MethodGet) {
			return
		}
		key := r.URL.Query().Get("key")
		if key == "" {
			sendJSON(w, 200, map[string]any{"ok": true, "logos": listConnLogos()})
			return
		}
		connLogos.Lock()
		connLogosLoadLocked()
		l, ok := connLogos.list[key]
		if !ok || !validConnLogoKey(key) {
			connLogos.Unlock()
			http.NotFound(w, r)
			return
		}
		b, err := os.ReadFile(connLogoFile(key, l))
		connLogos.Unlock()
		if err != nil {
			http.NotFound(w, r)
			return
		}
		// Une image SVG ne s'exécute jamais : affichée en <img>, et bloquée si
		// on l'ouvre seule.
		w.Header().Set("Content-Type", l.Type)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
		w.Header().Set("Cache-Control", "private, max-age=86400")
		_, _ = w.Write(b)
		return
	}
	if !workspaceMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Key  string `json:"key"`
		Data string `json:"data"` // data URL ou base64 ; vide retire le logo
	}
	// Base64 and the JSON envelope are larger than the checked image bytes.
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		sendJSON(w, http.StatusUnsupportedMediaType, map[string]any{"ok": false, "error": "Content-Type application/json required"})
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, (connLogoMax+2)/3*4+4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || decoder.Decode(new(any)) != io.EOF {
		sendJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid or oversized logo upload"})
		return
	}
	data, err := decodeLogoData(req.Data)
	if err == nil {
		err = setConnLogo(req.Key, data)
	}
	if err != nil {
		sendJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "logos": listConnLogos()})
}

func decodeLogoData(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if strings.HasPrefix(s, "data:") {
		_, rest, ok := strings.Cut(s, ",")
		if !ok || !strings.Contains(s[:len(s)-len(rest)], ";base64") {
			return nil, errors.New("logo data URLs must be base64")
		}
		s = rest
	}
	if len(s) > connLogoMax*4/3+8 {
		return nil, errors.New("logos are images up to 256 KB")
	}
	return base64.StdEncoding.DecodeString(s)
}
