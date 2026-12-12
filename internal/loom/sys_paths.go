package loom

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
)

type loomPaths struct {
	Home      string `json:"home"`
	Database  string `json:"database"`
	Exe       string `json:"exe"`
	Installed string `json:"installed"`
	Files     string `json:"files"`
	Skills    string `json:"skills"`
}

func currentPaths() loomPaths {
	exe, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return loomPaths{
		Home:      LoomHome(),
		Database:  dbPath(),
		Exe:       exe,
		Installed: installedExePath(),
		Files:     secondBrainDir(),
		Skills:    loomSkillsDir(),
	}
}

func cmdWhere(args []string) error {
	p := currentPaths()
	fmt.Printf("Loom locations\n\n")
	for _, row := range [][2]string{
		{"data (LOOM_HOME)", p.Home},
		{"database", p.Database},
		{"running binary", p.Exe},
		{"installed binary", p.Installed},
		{"files root", p.Files},
		{"skills", p.Skills},
	} {
		fmt.Printf("  %-20s %s\n", row[0], row[1])
	}
	if p.Exe != p.Installed {
		fmt.Printf("\n%s you are running a copy that is NOT the installed binary.\n", dim("[info]"))
		fmt.Printf("  Updates from the application only modify the running copy.\n")
	}
	return nil
}

func handlePaths(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, currentPaths())
}
