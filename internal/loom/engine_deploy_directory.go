package loom

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const guidedOwnershipFile = ".loom-engine"

func engineInstallBase(kind string) string {
	return getStr(bkState, "engine_install_base:"+kind)
}

func defaultEngineInstallBase() string { return filepath.Join(LoomHome(), "engine-installs") }

func validInstallPath(path string, windows bool) bool {
	if path == "" || len(path) > 4096 || strings.TrimSpace(path) != path || strings.ContainsAny(path, "\x00\r\n") {
		return false
	}
	if slices.Contains(strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }), "..") {
		return false
	}
	if windows {
		return len(path) > 3 && path[1] == ':' && (path[2] == '\\' || path[2] == '/') && !strings.ContainsAny(path[2:], `:<>|?*`)
	}
	return strings.HasPrefix(path, "/") && strings.Trim(path, "/.") != ""
}

func systemInstallPath(path string) bool {
	path = strings.ToLower(filepath.ToSlash(filepath.Clean(path)))
	if runtime.GOOS == "windows" {
		_, after, _ := strings.Cut(path, ":")
		path = after
	}
	root, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if root == "" {
		return true
	}
	blocked := []string{"bin", "sbin", "usr", "etc", "lib", "lib32", "lib64", "libexec", "boot", "dev", "proc", "sys", "run", "system", "windows", "program files", "program files (x86)", "programdata", "recovery", "$recycle.bin", "progra~1", "progra~2", "window~1"}
	if slices.Contains(blocked, root) {
		return true
	}
	return path == "/var" || path == "/private" || path == "/private/var" || strings.HasPrefix(path, "/private/etc/") || path == "/private/etc" ||
		strings.HasPrefix(path, "/var/lib/") || path == "/var/lib" || strings.HasPrefix(path, "/var/log/") || path == "/var/log"
}

// Resolve ancestors before creating any directories. A symlink in a chosen
// path cannot turn a valid-looking folder into a system destination.
func canonicalInstallPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved, nil
	}
	if !errors.Is(err, os.ErrNotExist) || filepath.Dir(path) == path {
		return "", err
	}
	if _, err := os.Lstat(path); err == nil {
		return "", errors.New("unresolved symbolic path")
	}
	parent, err := canonicalInstallPath(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

func ownedInstallDir(dir, kind string) bool {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	marker := filepath.Join(dir, guidedOwnershipFile)
	info, err = os.Lstat(marker)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(kind)+1) {
		return false
	}
	data, err := os.ReadFile(marker)
	return err == nil && string(data) == kind+"\n"
}

func prepareEngineInstallDir(kind, requested string) (string, error) {
	if !quickEngine(kind) {
		return "", errors.New("platform")
	}
	if requested == "" {
		requested = engineInstallBase(kind)
	}
	if requested == "" {
		requested = defaultEngineInstallBase()
	}
	if !validInstallPath(requested, runtime.GOOS == "windows") || !filepath.IsAbs(requested) {
		return "", errors.New("directory")
	}
	base, err := canonicalInstallPath(filepath.Clean(requested))
	if err != nil || systemInstallPath(base) && !samePath(base, defaultEngineInstallBase()) {
		return "", errors.New("directory")
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", errors.New("directory")
	}
	if real, err := filepath.EvalSymlinks(base); err != nil || filepath.Clean(real) != filepath.Clean(base) {
		return "", errors.New("directory")
	}
	dir := filepath.Join(base, kind)
	if err := os.Mkdir(dir, 0o700); err == nil {
		if err := os.WriteFile(filepath.Join(dir, guidedOwnershipFile), []byte(kind+"\n"), 0o600); err != nil {
			_ = os.Remove(dir)
			return "", errors.New("directory")
		}
	} else if !errors.Is(err, os.ErrExist) || !ownedInstallDir(dir, kind) {
		return "", errors.New("directory_busy")
	}
	if err := putStr(bkState, "engine_install_base:"+kind, base); err != nil {
		return "", errors.New("save")
	}
	return dir, nil
}

func installedEngineDir(kind string) string {
	dir := getStr(bkState, "engine_install_active:"+kind)
	if dir != "" && ownedInstallDir(dir, kind) {
		return dir
	}
	return ""
}

func handleEngineDeployFolders(w http.ResponseWriter, r *http.Request) {
	if !workspaceMethod(w, r, http.MethodGet) || !usageVaultAccess(w) {
		return
	}
	machine := r.URL.Query().Get("machine")
	if machine == "" || machine == "local" {
		handleNodeFolders(w, r)
		return
	}
	m, err := workspaceMachine(machine)
	if err == nil && usesNodeTransport(m) {
		var result map[string]any
		result, err = nodeFolders(r.Context(), m, r.URL.Query().Get("path"))
		if err == nil {
			sendJSON(w, 200, result)
			return
		}
	}
	sendJSON(w, 502, map[string]any{"ok": false, "error": "folder list unavailable"})
}

func scopedEngineEnv(dir string) (env, cache string) {
	if dir == "" {
		return "", ""
	}
	return filepath.Join(dir, "venv"), filepath.Join(dir, "models")
}

func engineInstallKindForBin(bin string) string {
	if !filepath.IsAbs(bin) {
		return ""
	}
	for path, depth := filepath.Dir(bin), 0; depth < 8 && filepath.Dir(path) != path; path, depth = filepath.Dir(path), depth+1 {
		kind := filepath.Base(path)
		if (kind == "llama.cpp" || kind == prismEngineKind) && ownedInstallDir(path, kind) {
			return kind
		}
	}
	return ""
}
