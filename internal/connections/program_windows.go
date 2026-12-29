package connections

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// apart keeps a program from receiving the Ctrl-C that was meant for the conversation.
func apart(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW}
}
