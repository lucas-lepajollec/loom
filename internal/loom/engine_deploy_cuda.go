package loom

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Prebuilt CUDA engines for Linux link against the CUDA runtime (libcudart,
// libcublas) without shipping it. The driver alone does not provide these
// libraries, and nvidia-smi only reports the newest CUDA version the driver
// supports, not the runtime that is installed. Loom therefore reads which
// runtime majors are present, picks the archive that matches them, and when
// none matches it places NVIDIA's official redistributable runtime next to
// the engine binary (its RUNPATH is $ORIGIN).

const cudaRedistBase = "https://developer.download.nvidia.com/compute/cuda/redist/"

// Pinned from NVIDIA's redistrib_12.8.1.json and redistrib_13.3.0.json.
var cudaRuntimeRedist = map[string][]guidedArtifact{
	"12": {
		{file: "cuda_cudart-linux-x86_64-12.8.90-archive.tar.xz", url: cudaRedistBase + "cuda_cudart/linux-x86_64/cuda_cudart-linux-x86_64-12.8.90-archive.tar.xz", sha256: "8d566b5fe745c46842dc16945cf36686227536decd2302c372be86da37faca68", size: 1354240},
		{file: "libcublas-linux-x86_64-12.8.4.1-archive.tar.xz", url: cudaRedistBase + "libcublas/linux-x86_64/libcublas-linux-x86_64-12.8.4.1-archive.tar.xz", sha256: "21718957c2cf000bacd69d36c95708a2319199e39e056f8b4f0f68e3b9f323bb", size: 938651324},
	},
	"13": {
		{file: "cuda_cudart-linux-x86_64-13.3.29-archive.tar.xz", url: cudaRedistBase + "cuda_cudart/linux-x86_64/cuda_cudart-linux-x86_64-13.3.29-archive.tar.xz", sha256: "1e59c4888267d27ba1a9bd0f3669a6439db1334a96e754cd9013c7c73e18dc9d", size: 1573744},
		{file: "libcublas-linux-x86_64-13.5.1.27-archive.tar.xz", url: cudaRedistBase + "libcublas/linux-x86_64/libcublas-linux-x86_64-13.5.1.27-archive.tar.xz", sha256: "35a898360520d6101ffcaf36c0d04496b54d4fc2afb82f7fce44218c54513808", size: 813601980},
	},
}

var cudartSoname = regexp.MustCompile(`libcudart\.so\.(\d+)`)

// cudaRuntimeMajors lists the CUDA runtime majors whose libcudart the dynamic
// linker can find, from `ldconfig -p` output and the usual toolkit folders.
func cudaRuntimeMajors(ldconfig string, globs []string) []string {
	seen := map[string]bool{}
	for _, m := range cudartSoname.FindAllStringSubmatch(ldconfig, -1) {
		seen[m[1]] = true
	}
	for _, g := range globs {
		paths, _ := filepath.Glob(g)
		for _, p := range paths {
			if m := cudartSoname.FindStringSubmatch(filepath.Base(p)); m != nil {
				seen[m[1]] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func localCUDARuntimeMajors(ctx context.Context) []string {
	var ldconfig string
	for _, bin := range []string{"ldconfig", "/sbin/ldconfig", "/usr/sbin/ldconfig"} {
		if b, err := hideCmd(exec.CommandContext(ctx, bin, "-p")).Output(); err == nil {
			ldconfig = string(b)
			break
		}
	}
	return cudaRuntimeMajors(ldconfig, []string{
		"/usr/local/cuda*/targets/*/lib/libcudart.so.*",
		"/usr/local/cuda*/lib64/libcudart.so.*",
	})
}

// Shell lines for the SSH probe: one "cudart=<major>" token per runtime found.
const cudaRuntimeProbe = `{ ldconfig -p 2>/dev/null || /sbin/ldconfig -p 2>/dev/null; ls /usr/local/cuda*/targets/*/lib/ /usr/local/cuda*/lib64/ 2>/dev/null; } | grep -o 'libcudart\.so\.[0-9]*' | sort -u | sed 's/libcudart\.so\./cudart=/'
`

// missingCUDALibs returns the CUDA runtime libraries that the engine binary
// or its CUDA backend (libggml-cuda.so next to it) cannot resolve.
func missingCUDALibs(ctx context.Context, bin string) []string {
	var missing []string
	for _, file := range []string{bin, filepath.Join(filepath.Dir(bin), "libggml-cuda.so")} {
		if !regularFile(file) {
			continue
		}
		out, _ := hideCmd(exec.CommandContext(ctx, "ldd", file)).Output()
		for _, line := range strings.Split(string(out), "\n") {
			name, rest, ok := strings.Cut(strings.TrimSpace(line), " => ")
			if ok && strings.Contains(rest, "not found") && (strings.HasPrefix(name, "libcudart") || strings.HasPrefix(name, "libcublas")) && !slices.Contains(missing, name) {
				missing = append(missing, name)
			}
		}
	}
	return missing
}

var soMajor = regexp.MustCompile(`\.so\.(\d+)`)

func cudaMajorOf(lib string) string {
	if m := soMajor.FindStringSubmatch(lib); m != nil {
		return m[1]
	}
	return ""
}

// ensureCUDARuntime places NVIDIA's redistributable runtime next to the engine
// when its CUDA libraries are missing. Archives are pinned and checked.
func ensureCUDARuntime(ctx context.Context, bin string, progress engineDeployProgress) error {
	binDir := filepath.Dir(bin)
	missing := missingCUDALibs(ctx, bin)
	if len(missing) == 0 {
		return nil
	}
	major := cudaMajorOf(missing[0])
	assets := cudaRuntimeRedist[major]
	if len(assets) == 0 {
		return errors.New("cuda_runtime")
	}
	stage, err := os.MkdirTemp(filepath.Dir(binDir), ".cuda-runtime-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, a := range assets {
		archive := filepath.Join(stage, a.file)
		if err := fetchGuidedArtifact(ctx, a, archive, "installing", progress); err != nil {
			return err
		}
		out := filepath.Join(stage, strings.TrimSuffix(a.file, ".tar.xz"))
		if err := os.Mkdir(out, 0o700); err != nil {
			return err
		}
		if err := runGuidedCommand(ctx, "", "tar", "-xJf", archive, "-C", out, "--strip-components=1"); err != nil {
			return err
		}
		if err := copyCUDALibs(filepath.Join(out, "lib"), binDir); err != nil {
			return err
		}
		_ = os.Remove(archive)
	}
	if left := missingCUDALibs(ctx, bin); len(left) > 0 {
		return errors.New("cuda_runtime")
	}
	return nil
}

// copyCUDALibs copies the runtime libraries (and their version symlinks)
// from an extracted redistributable into the engine folder.
func copyCUDALibs(from, to string) error {
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	keep := func(name string) bool {
		return slices.ContainsFunc([]string{"libcudart.so", "libcublas.so", "libcublasLt.so"}, func(p string) bool { return strings.HasPrefix(name, p) })
	}
	for _, e := range entries {
		name := e.Name()
		if !keep(name) {
			continue
		}
		src, dst := filepath.Join(from, name), filepath.Join(to, name)
		info, err := os.Lstat(src)
		if err != nil {
			return err
		}
		_ = os.Remove(dst)
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(src)
			if err != nil || strings.Contains(target, "/") {
				continue // only sibling links, never paths outside the folder
			}
			if err := os.Symlink(target, dst); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if err := copyRegularFile(src, dst, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func copyRegularFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
