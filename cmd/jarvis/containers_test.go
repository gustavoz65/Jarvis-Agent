package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A container that Docker Desktop brought back with Windows may run without its port: `docker start` then
// changes nothing, and only a restart opens it.
func TestAContainerWithoutItsPortIsRestarted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Docker of this test is a shell script")
	}
	for name, tc := range map[string]struct {
		missing, after string // the ports that are missing, before and after a restart
		calls          string
		fails          bool
	}{
		"reachable":          {"", "", "info start container", false},
		"without its port":   {"5432/tcp ", "", "info start container restart container", false},
		"not even restarted": {"5432/tcp ", "5432/tcp ", "info start container restart container", true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			script := `#!/bin/sh
echo "$1" >> "` + dir + `/calls"
case "$1" in
container) cat "` + dir + `/missing" ;;
restart) cp "` + dir + `/after" "` + dir + `/missing" ;;
esac
`
			for file, content := range map[string]string{"docker": script, "missing": tc.missing, "after": tc.after} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o700); err != nil { //nolint:gosec // one of them is a program
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			if err := startContainers(t.Context(), []string{databaseContainer}); (err != nil) != tc.fails {
				t.Errorf("err %v", err)
			}
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if got := strings.Join(strings.Fields(string(calls)), " "); err != nil || got != tc.calls {
				t.Errorf("Docker was asked to %q (%v), want %q", got, err, tc.calls)
			}
		})
	}
}
