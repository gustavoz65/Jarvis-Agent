package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// afterwards runs when this program is about to end. It tries for a minute, since the file is in use
// until then, and an antivirus may look at it for longer.
const afterwards = `cmd.exe /d /c "for /l %%i in (1,1,60) do @(if exist "%[1]s" (del /f /q "%[1]s" & ping -n 2 127.0.0.1 >nul) else (rmdir "%[2]s" & exit))"`

// removeProgram deletes the installed command. Windows does not delete a program that is running, but
// lets it move away; another process deletes it when this one has ended.
func removeProgram(exe string) error {
	away := filepath.Join(os.TempDir(), fmt.Sprintf("jarvis-removed-%d.exe", os.Getpid()))
	if os.Rename(exe, away) != nil { // the temporary folder is on another disk
		away = exe + ".old"
		_ = os.Remove(away)
		if err := os.Rename(exe, away); err != nil {
			return err
		}
	}
	dir := filepath.Dir(exe)
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")) //nolint:gosec,noctx // of the system; it outlives this program
	cmd.Dir = filepath.Dir(away)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, CmdLine: fmt.Sprintf(afterwards, away, dir)}
	if err := cmd.Start(); err != nil {
		return err
	}
	return forgetPath(dir)
}

// forgetPath takes the folder out of the PATH of the user, where the installer put it.
func forgetPath(dir string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	path, kind, err := k.GetStringValue("Path")
	if err != nil {
		return nil //nolint:nilerr // there is none
	}
	parts := strings.Split(path, ";")
	left := slices.DeleteFunc(slices.Clone(parts), func(p string) bool { return strings.EqualFold(strings.TrimRight(p, `\`), dir) })
	if len(left) == len(parts) {
		return nil
	}
	if kind == registry.EXPAND_SZ {
		return k.SetExpandStringValue("Path", strings.Join(left, ";"))
	}
	return k.SetStringValue("Path", strings.Join(left, ";"))
}
