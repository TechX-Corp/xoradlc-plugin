//go:build !windows

package update

import (
	"os/exec"
	"syscall"
)

// detach starts cmd in its own session so it outlives the hook / MCP process group.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
