//go:build unix

package nativeagent

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// Structured CLIs can be a launcher plus several children holding stdio open.
// Give the group a single owner so handoff releases every writer.
func ownProtocolProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
