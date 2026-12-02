package platform

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ExistingDirectory resolves filesystem aliases and opens the directory before it is used.
func ExistingDirectory(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" || strings.ContainsRune(dir, '\x00') {
		return "", errors.New("working directory is required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(realPath)
	if err != nil {
		return "", errors.New("working directory does not exist")
	}
	_ = root.Close()
	return filepath.Clean(realPath), nil
}
