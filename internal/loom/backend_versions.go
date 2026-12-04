package loom

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

var (
	llamaVersionMu    sync.Mutex
	llamaVersionCache = map[string]llamaVersionEntry{}
	llamaBuildPattern = regexp.MustCompile(`build[ :=]+(\d+)`)
)

type llamaVersionEntry struct {
	mod     time.Time
	size    int64
	version string
}

// llamaBuildVersions reads "--version" from each llama-server once per binary
// change, with its own library folder, so builds sharing a machine are told
// apart by their release number ("b12977").
func llamaBuildVersions(bins []string) map[string]string {
	out := map[string]string{}
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, bin := range bins {
		if bin == "" {
			continue
		}
		wg.Go(func() {
			if v := llamaBuildVersion(bin); v != "" {
				mu.Lock()
				out[bin] = v
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return out
}

func llamaBuildVersion(bin string) string {
	info, err := os.Stat(bin)
	if err != nil || info.IsDir() {
		return ""
	}
	llamaVersionMu.Lock()
	cached, ok := llamaVersionCache[bin]
	llamaVersionMu.Unlock()
	if ok && cached.mod.Equal(info.ModTime()) && cached.size == info.Size() {
		return cached.version
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version")
	name, value := libraryPathValue(filepath.Dir(bin))
	cmd.Env = append(os.Environ(), name+"="+value)
	raw, _ := cmd.CombinedOutput()
	version := ""
	if m := llamaBuildPattern.FindSubmatch(raw); m != nil {
		version = "b" + string(m[1])
	}
	llamaVersionMu.Lock()
	llamaVersionCache[bin] = llamaVersionEntry{mod: info.ModTime(), size: info.Size(), version: version}
	llamaVersionMu.Unlock()
	return version
}
