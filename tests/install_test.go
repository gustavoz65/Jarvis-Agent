package tests

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// release writes the files of a release for the installer that looks for one named os.
func release(t *testing.T, os_, program string) string {
	t.Helper()
	dir := t.TempDir()
	content, err := os.ReadFile(filepath.Join(bin, "jarvis"))
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("jarvis_%s_%s.tar.gz", os_, runtime.GOARCH)
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sum := sha256.New()
	z, _ := gzip.NewWriterLevel(tee{f, sum}, gzip.BestSpeed)
	w := tar.NewWriter(z)
	if err := w.WriteHeader(&tar.Header{Name: "./" + program, Mode: 0o755, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(content)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "checksums.txt"), fmt.Sprintf("%x  %s\n", sum.Sum(nil), name), 0o644)
	return dir
}

type tee struct {
	a, b interface{ Write([]byte) (int, error) }
}

func (t tee) Write(p []byte) (int, error) { _, _ = t.b.Write(p); return t.a.Write(p) }

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// ghShim stands for the GitHub CLI: it hands out the files of $RELEASE.
const ghShim = `#!/bin/sh
[ "$1" = auth ] && { echo token; exit 0; }
[ "$1 $2" = "api repos/gustavoz65/Jarvis-Agent/contents/install.sh" ] && exec cat "$INSTALLER"
[ "$1 $2" = "release download" ] || exit 1
shift 2
while [ $# -gt 0 ]; do case $1 in --pattern) p=$2; shift ;; --dir) d=$2; shift ;; esac; shift; done
cp "$RELEASE/$p" "$d/"
`

func TestInstallers(t *testing.T) {
	for name, c := range map[string]struct {
		run         []string
		os, program string
	}{
		"install.sh":  {[]string{"sh", "../install.sh"}, runtime.GOOS, "jarvis"},
		"install.ps1": {[]string{"pwsh", "-NoProfile", "-NonInteractive", "-File", "../install.ps1"}, "windows", "jarvis.exe"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			shell, err := exec.LookPath(c.run[0])
			if err != nil {
				t.Skip(c.run[0] + " is not installed")
			}
			home, tools, files := t.TempDir(), t.TempDir(), release(t, c.os, c.program)
			write(t, filepath.Join(tools, "gh"), ghShim, 0o755)
			dir := filepath.Join(home, "bin")
			install := func(env ...string) (string, error) {
				cmd := exec.CommandContext(t.Context(), shell, c.run[1:]...)
				cmd.Env = append([]string{"PATH=" + tools + ":/usr/bin:/bin", "HOME=" + home, "SHELL=/bin/bash", "RELEASE=" + files,
					"JARVIS_INSTALL_DIR=" + dir, "DOTNET_SYSTEM_GLOBALIZATION_INVARIANT=1", "NO_COLOR=1"}, env...)
				out, err := cmd.CombinedOutput()
				return string(out), err
			}
			for range 2 { // again over itself, as an update
				if out, err := install(); err != nil || !strings.Contains(out, "Installed dev") {
					t.Fatalf("install: %v\n%s", err, out)
				}
			}
			if out, err := exec.CommandContext(t.Context(), filepath.Join(dir, c.program), "version").Output(); err != nil || string(out) != "dev\n" {
				t.Errorf("installed command: %v %s", err, out)
			}
			if name == "install.sh" {
				script, _ := filepath.Abs("../install.sh")
				update := exec.CommandContext(t.Context(), filepath.Join(dir, c.program), "update")
				update.Env = []string{"PATH=" + tools + ":/usr/bin:/bin", "HOME=" + home, "SHELL=/bin/bash", "RELEASE=" + files, "INSTALLER=" + script, "NO_COLOR=1"}
				if out, err := update.CombinedOutput(); err != nil || !strings.Contains(string(out), "Installed dev in "+dir) {
					t.Errorf("update: %v\n%s", err, out)
				}
			}
			if b, _ := os.ReadFile(filepath.Join(home, ".bashrc")); name == "install.sh" && strings.Count(string(b), dir) != 1 {
				t.Errorf(".bashrc: %s", b)
			}
			dir = filepath.Join(home, "other")
			if out, err := install("JARVIS_VERSION=v9", "RELEASE=/nowhere"); err == nil || !strings.Contains(out, "no release v9") {
				t.Errorf("a version that does not exist: %v\n%s", err, out)
			}
			write(t, filepath.Join(files, "checksums.txt"), strings.Repeat("0", 64)+fmt.Sprintf("  jarvis_%s_%s.tar.gz\n", c.os, runtime.GOARCH), 0o644)
			if out, err := install(); err == nil || !strings.Contains(out, "checksum") {
				t.Errorf("a damaged download: %v\n%s", err, out)
			}
			if _, err := os.Stat(dir); err == nil {
				t.Error("something was installed after a failure")
			}
		})
	}
}
