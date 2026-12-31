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
			if err := startContainers(t.Context(), []string{databaseContainer}, func() {}); (err != nil) != tc.fails {
				t.Errorf("err %v", err)
			}
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if got := strings.Join(strings.Fields(string(calls)), " "); err != nil || got != tc.calls {
				t.Errorf("Docker was asked to %q (%v), want %q", got, err, tc.calls)
			}
		})
	}
}

// fakeDocker replaces Docker with the lines of a shell script. $dir is a folder of the test.
func fakeDocker(t *testing.T, lines string) (dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the Docker of this test is a shell script")
	}
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\ndir='"+dir+"'\n"+lines+"\n"), 0o700); err != nil { //nolint:gosec // a program
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

// A Docker Desktop that is closed is opened, and waited for. Its message about pipes is not for people.
func TestDockerThatIsClosed(t *testing.T) {
	const closed = `failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine`
	for name, tc := range map[string]struct {
		script string
		opened bool
		err    string
	}{
		"running":     {`exit 0`, false, ""},
		"closed":      {`case "$1" in desktop) touch "$dir/open" ;; info) [ -e "$dir/open" ] || { echo "` + closed + `" >&2; exit 1; } ;; esac`, true, ""},
		"no Desktop":  {`echo "` + closed + `" >&2; exit 1`, false, "Docker is"},
		"not allowed": {`[ "$1" = info ] && { echo "permission denied while trying to connect" >&2; exit 1; }`, false, "may not use Docker"},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "no Desktop" && runtime.GOOS != "linux" {
				t.Skip("it would open the one of this machine")
			}
			fakeDocker(t, tc.script)
			opened := false
			err := wakeDocker(t.Context(), func() { opened = true })
			if opened != tc.opened || (err == nil) != (tc.err == "") || err != nil && (!strings.Contains(err.Error(), tc.err) || strings.Contains(err.Error(), "npipe")) {
				t.Errorf("opened %v, %v", opened, err)
			}
		})
	}
}

// Nobody waits for the container of a tool to talk.
func TestContainersOfTheConversation(t *testing.T) {
	t.Parallel()
	const all = "jarvis-db,jarvis-ollama,jarvis-search"
	for provider, want := range map[string]int{"nvidia": 1, "ollama": 2} {
		if needed, others := splitContainers(all, provider); len(needed) != want || len(others) != 3-want {
			t.Errorf("%s: %q %q", provider, needed, others)
		}
	}
	if needed, others := splitContainers("", "nvidia"); len(needed)+len(others) != 0 {
		t.Errorf("%q %q", needed, others)
	}
}
