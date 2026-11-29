package loom

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The release tag and the published GitHub asset digest are fixed together.
// A replaced asset fails validation, even if it keeps the same file name.
type guidedArtifact struct {
	file, url, sha256 string
	size              int64
}

func guidedRelease(repo, tag, file, digest string, size int64) guidedArtifact {
	return guidedArtifact{file: file, url: "https://github.com/" + repo + "/releases/download/" + tag + "/" + file, sha256: digest, size: size}
}

func guidedEngineDir(kind string) string {
	base := engineInstallBase(kind)
	if base == "" {
		base = defaultEngineInstallBase()
	}
	return filepath.Join(base, kind, "guided")
}

// Keep incomplete installs in an isolated staging directory. An interrupted
// transfer or failed checksum cannot turn into an installed runtime on retry.
func installGuidedRelease(ctx context.Context, kind string, recipe guidedRecipe, progress engineDeployProgress) (string, error) {
	root := guidedEngineDir(kind)
	dir := filepath.Join(root, recipe.variant)
	if resolveGuidedBinary(dir, recipe.binary) != "" {
		return dir, nil
	}
	progress.phase("installing")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(root, ".install-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	payload := filepath.Join(stage, "runtime")
	if err := os.Mkdir(payload, 0o700); err != nil {
		return "", err
	}
	for _, a := range recipe.assets {
		dest := filepath.Join(stage, a.file)
		if err := fetchGuidedArtifact(ctx, a, dest, "installing", progress); err != nil {
			return "", err
		}
		switch {
		case strings.HasSuffix(a.file, ".tar.zst"):
			// This is Ollama's official manual installer layout. The pinned
			// archive has been verified before passing it to the system tar.
			err = runGuidedCommand(ctx, "", "tar", "--zstd", "-xf", dest, "-C", payload)
		case strings.HasSuffix(a.file, ".tar.gz"), strings.HasSuffix(a.file, ".tgz"), strings.HasSuffix(a.file, ".zip"):
			err = extractArchiveContext(ctx, dest, payload)
		default:
			if err = os.Chmod(dest, 0o755); err == nil {
				err = os.Rename(dest, filepath.Join(payload, a.file))
			}
		}
		if err != nil {
			return "", err
		}
	}
	if resolveGuidedBinary(payload, recipe.binary) == "" {
		return "", errors.New("release executable missing")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return dir, os.Rename(payload, dir)
}

func resolveGuidedBinary(dir, relative string) string {
	bin := filepath.Join(dir, filepath.FromSlash(relative))
	if regularFile(bin) {
		return bin
	}
	// Some releases put their entire portable layout in one directory.
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		bin := filepath.Join(dir, entry.Name(), filepath.FromSlash(relative))
		if entry.IsDir() && regularFile(bin) {
			return bin
		}
	}
	return ""
}

func fetchGuidedArtifact(ctx context.Context, a guidedArtifact, dest, phase string, progress engineDeployProgress) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.size > 0 {
		if err := checkDiskSpace(filepath.Dir(dest), a.size); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".download-")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(name)
	if err := downloadWithProgressContext(ctx, a.url, name, a.size, func(line string) {
		// The shared downloader emits byte counts and an optional percentage.
		if _, tail, ok := strings.Cut(line, "("); ok {
			if n, err := strconv.Atoi(strings.TrimSuffix(tail, "%)")); err == nil {
				progress(engineDeployUpdate{Phase: phase, Percent: new(min(100, n))})
			}
		}
	}); err != nil {
		return err
	}
	if err := verifyGuidedArtifact(ctx, a, name); err != nil {
		return err
	}
	return os.Rename(name, dest)
}

func verifyGuidedArtifact(ctx context.Context, a guidedArtifact, file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || a.size > 0 && st.Size() != a.size {
		return errors.New("artifact size mismatch")
	}
	if a.sha256 == "" { // Git-tracked model metadata uses a pinned revision.
		return ctx.Err()
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, archiveContextReader{ctx, f}); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != a.sha256 {
		return errors.New("artifact checksum mismatch")
	}
	return ctx.Err()
}

func runGuidedCommand(ctx context.Context, dir, bin string, args ...string) error {
	return guidedCommand(ctx, dir, nil, bin, args...).Run()
}

func guidedCommand(ctx context.Context, dir string, extra []string, bin string, args ...string) *exec.Cmd {
	if resolved, err := lifecycleLookPath(bin); err == nil {
		bin = resolved
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	for _, kv := range append([]string{"GIT_TERMINAL_PROMPT=0", "PIP_NO_INPUT=1", "UV_NO_PROGRESS=1"}, extra...) {
		if kv != "" {
			cmd.Env = upsertEnv(cmd.Env, kv)
		}
	}
	ownedProcessGroup(cmd)
	cmd.Cancel = func() error { killOwnedProcessGroup(cmd); return nil }
	cmd.WaitDelay = time.Second
	return cmd
}

func checkoutGuidedSource(ctx context.Context, dir, repo, revision string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, args := range [][]string{{"init", "--quiet"}, {"fetch", "--quiet", "--depth=1", repo, revision}, {"checkout", "--quiet", "--detach", revision}} {
		if err := runGuidedCommand(ctx, dir, "git", args...); err != nil {
			return err
		}
	}
	return nil
}
