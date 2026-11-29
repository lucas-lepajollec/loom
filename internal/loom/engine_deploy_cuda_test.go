package loom

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCUDARuntimeMajorsFromLinkerCacheAndToolkit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "libcudart.so.12.8.90"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ldconfig := "\tlibcudart.so.13 (libc6,x86-64) => /usr/local/cuda/targets/x86_64-linux/lib/libcudart.so.13\n\tlibcublas.so.13 (libc6,x86-64) => /x\n"
	got := cudaRuntimeMajors(ldconfig, []string{filepath.Join(dir, "libcudart.so.*")})
	if !slices.Equal(got, []string{"12", "13"}) {
		t.Fatalf("majors: %v", got)
	}
}

// The driver's CUDA version is a ceiling, not the installed runtime: an
// installed runtime chooses the archive.
func TestPrismPicksTheArchiveForTheInstalledRuntime(t *testing.T) {
	blackwell := catalogHost{OS: "linux", Arch: "amd64", VRAMMiB: 16311, NVIDIACap: "12.0", NVIDIADriver: "620.70.06", CUDA: "13.2", Glibc: "2.43"}
	for _, c := range []struct {
		runtimes []string
		want     string
	}{
		{[]string{"13"}, "13.3"},
		{[]string{"12"}, "12.8"},
		{nil, "13.3"},
	} {
		h := blackwell
		h.CUDARuntimes = c.runtimes
		if got := prismCUDAArchive(h); got != c.want {
			t.Fatalf("runtimes %v: got %s, want %s", c.runtimes, got, c.want)
		}
	}
	old := catalogHost{OS: "linux", NVIDIACap: "8.6", NVIDIADriver: "555.42", CUDA: "12.5", CUDARuntimes: []string{"12"}}
	if got := prismCUDAArchive(old); got != "12.4" {
		t.Fatalf("older driver: %s", got)
	}
	recipe, reason := prismRecipe(func() catalogHost { h := blackwell; h.CUDARuntimes = []string{"13"}; return h }(), nil)
	if reason != "" || recipe.backend != "cuda" || len(recipe.assets) != 1 || recipe.assets[0].file != prismReleaseAssets["linux-cuda-13.3-x64"].file {
		t.Fatalf("recipe: %+v %s", recipe, reason)
	}
}

func TestCopyCUDALibsKeepsSiblingLinksOnly(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	for _, f := range []string{"libcudart.so.13.3.29", "libcublas.so.13.5.1.27", "libnvblas.so.13", "readme.txt"} {
		if err := os.WriteFile(filepath.Join(from, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Symlink("libcudart.so.13.3.29", filepath.Join(from, "libcudart.so.13"))
	_ = os.Symlink("/etc/passwd", filepath.Join(from, "libcublas.so.13"))
	if err := copyCUDALibs(from, to); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(to, "libcudart.so.13")); err != nil || target != "libcudart.so.13.3.29" {
		t.Fatalf("sibling link: %q %v", target, err)
	}
	if _, err := os.Lstat(filepath.Join(to, "libcublas.so.13")); !os.IsNotExist(err) {
		t.Fatal("a link outside the folder was copied")
	}
	if _, err := os.Stat(filepath.Join(to, "libnvblas.so.13")); !os.IsNotExist(err) {
		t.Fatal("an unrelated library was copied")
	}
	if cudaMajorOf("libcublasLt.so.12") != "12" || cudaMajorOf("libcudart.so.13") != "13" {
		t.Fatal("major parsing")
	}
}
