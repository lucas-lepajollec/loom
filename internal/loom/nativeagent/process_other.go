//go:build !unix

package nativeagent

import "os/exec"

// Durable sessions require a Unix tmux host. Keep other Loom targets buildable.
func ownProtocolProcess(cmd *exec.Cmd) {}
