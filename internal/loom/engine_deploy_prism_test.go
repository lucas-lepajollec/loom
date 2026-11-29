package loom

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEngineInstallDirectoryOwnership(t *testing.T) {
	testHome(t)
	parent := filepath.Join(t.TempDir(), "folder with spaces")
	dir, err := prepareEngineInstallDir("ollama", parent)
	if err != nil || !samePath(dir, filepath.Join(parent, "ollama")) {
		t.Fatalf("dir = %q, %v", dir, err)
	}
	if got, err := prepareEngineInstallDir("ollama", ""); err != nil || got != dir {
		t.Fatalf("remembered dir = %q, %v", got, err)
	}
	if err := os.Mkdir(filepath.Join(parent, "koboldcpp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareEngineInstallDir("koboldcpp", parent); err == nil || err.Error() != "directory_busy" {
		t.Fatalf("adopted unmanaged directory: %v", err)
	}
	for _, path := range []string{"relative", filepath.VolumeName(parent) + string(filepath.Separator), parent + string(filepath.Separator) + ".."} {
		if _, err := prepareEngineInstallDir("vllm", path); err == nil {
			t.Fatalf("accepted %q", path)
		}
	}
	if !validInstallPath(`D:\Models\Portable`, true) || validInstallPath(`D:\Models\..\Windows`, true) || validInstallPath(`D:\`, true) {
		t.Fatal("Windows absolute path validation")
	}
	if runtime.GOOS == "linux" {
		alias := filepath.Join(parent, "system")
		if err := os.Symlink("/usr", alias); err != nil {
			t.Fatal(err)
		}
		if _, err := prepareEngineInstallDir("mlx", filepath.Join(alias, "test-fixture")); err == nil {
			t.Fatal("accepted a system symlink")
		}
	}
}

func TestPrismBlackwellAndBonsaiVariants(t *testing.T) {
	host := catalogHost{OS: "linux", Arch: "amd64", Glibc: "2.39", RAMMiB: 16384, VRAMMiB: 12288, NVIDIACap: "12.0", CUDA: "12.4"}
	recipe, reason := prismRecipe(host, nil)
	if reason != "" || recipe.backend != "cpu" {
		t.Fatalf("Blackwell with CUDA 12.4: %+v, %s", recipe, reason)
	}
	host.CUDA = "12.8"
	recipe, reason = prismRecipe(host, nil)
	if reason != "" || recipe.backend != "cuda" || !strings.Contains(recipe.assets[0].file, "12.8-x64") {
		t.Fatalf("Blackwell with CUDA 12.8: %+v, %s", recipe, reason)
	}
	model, variants := prismRecommendation(host, recipe.backend)
	if !strings.HasSuffix(model, "27B-PTQ1_0.gguf") || len(variants) != 2 || !strings.HasSuffix(variants[1], "-mtp.gguf") {
		t.Fatal(model, variants)
	}
	values := prismPresetValues(variants[1], "cuda", true)
	if values["CTX"] != "32768" || values["NP"] != "1" || values["NGL"] != "99" || values["MIN_P"] != "0" || !strings.Contains(values["EXTRA_ARGS"], "--spec-type draft-mtp --spec-draft-n-min 0 --spec-draft-n-max 3 --spec-draft-p-min 0.1") {
		t.Fatal(values)
	}
	if direct := prismPresetValues(model, "cpu", false); direct["REASONING"] != "off" || direct["NGL"] != "0" || direct["PRESENCE_PENALTY"] != "1.5" || direct["TEMP"] != "0.7" {
		t.Fatal(direct)
	}
	host.RAMMiB = 8192
	if model, _ := prismRecommendation(host, "metal"); !strings.HasSuffix(model, "9B-PQ2_0.gguf") {
		t.Fatal(model)
	}
}
