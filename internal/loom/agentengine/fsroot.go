package agentengine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// openHostPath opens the filesystem root containing abs and returns the
// confined *os.Root along with the relative path inside it.
func openHostPath(abs string) (*os.Root, string, error) {
	clean := filepath.Clean(abs)
	if !filepath.IsAbs(clean) {
		return nil, "", errors.New("path must be absolute")
	}
	base := filepath.VolumeName(clean) + string(filepath.Separator)
	rel, err := filepath.Rel(base, clean)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, "", err
	}
	return root, rel, nil
}

func hostStat(abs string) (fs.FileInfo, error) {
	root, rel, err := openHostPath(abs)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Stat(rel)
}

func hostOpen(abs string) (*os.File, error) {
	root, rel, err := openHostPath(abs)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(rel)
}

func hostReadFile(abs string) ([]byte, error) {
	root, rel, err := openHostPath(abs)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.ReadFile(rel)
}

func hostReadDir(abs string) ([]os.DirEntry, error) {
	root, rel, err := openHostPath(abs)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}
