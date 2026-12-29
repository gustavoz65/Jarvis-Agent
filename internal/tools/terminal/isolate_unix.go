//go:build unix

package terminal

import (
	"os/exec"
	"syscall"
)

// runIsolated runs the command in a process group of its own, so that stopping it also stops its children.
func runIsolated(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return cmd.Run()
}
