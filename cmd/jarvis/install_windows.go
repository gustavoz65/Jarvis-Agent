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

// afterwards runs when this program is about to end. It waits for that, and for whoever still looks at
// the file, such as an antivirus.
const afterwards = `$ErrorActionPreference = 'SilentlyContinue'
Wait-Process -Id $env:JARVIS_REMOVE_AFTER -Timeout 60
foreach ($i in 1..30) {
  Remove-Item -LiteralPath $env:JARVIS_REMOVE -Force
  if (-not (Test-Path -LiteralPath $env:JARVIS_REMOVE)) { break }
  Start-Sleep -Seconds 1
}
if (-not (Get-ChildItem -LiteralPath $env:JARVIS_REMOVE_DIR -Force)) { Remove-Item -LiteralPath $env:JARVIS_REMOVE_DIR }`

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
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), //nolint:gosec,noctx // of the system; it outlives this program
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", afterwards)
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), fmt.Sprintf("JARVIS_REMOVE_AFTER=%d", os.Getpid()), "JARVIS_REMOVE="+away, "JARVIS_REMOVE_DIR="+dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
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
