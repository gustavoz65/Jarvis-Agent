//go:build !windows

package main

import "os"

// removeProgram deletes the installed command. This process goes on until it ends.
func removeProgram(exe string) error { return os.Remove(exe) }
