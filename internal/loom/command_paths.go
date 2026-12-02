package loom

import (
	"github.com/lucas-lepajollec/loom/internal/loom/platform"

	"runtime"
	"strings"
)

func lifecycleOS(m *RemoteMachine) string {
	osName := runtime.GOOS
	if m != nil {
		osName = strings.ToLower(m.OS)
	}
	if strings.Contains(osName, "windows") || osName == "win32" {
		return "windows"
	}
	return "unix"
}

func lifecycleLocalPath() string                    { return platform.LocalCLIPath() }
func lifecycleLookPath(name string) (string, error) { return platform.LookCLIPath(name) }
