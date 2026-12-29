//go:build !windows

package connections

import (
	"os/exec"
	"syscall"
)

// apart keeps a program from receiving the Ctrl-C that was meant for the conversation.
func apart(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
