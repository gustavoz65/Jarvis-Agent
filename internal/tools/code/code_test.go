package code

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// each runs a test in every sandbox of this machine. In CI all of them must be there.
func each(t *testing.T, test func(t *testing.T, r *Run)) {
	for name := range sandboxes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := exec.Command(name, "--version").Run()
			if err == nil && name == Docker {
				err = exec.Command("docker", "image", "inspect", "python:3.13-slim").Run()
			}
			if err != nil {
				if os.Getenv("CI") != "" {
					t.Fatalf("%s is not ready: %v", name, err)
				}
				t.Skipf("%s is not ready: %v", name, err)
			}
			r, err := New(name, "python:3.13-slim")
			if err != nil {
				t.Fatal(err)
			}
			test(t, r)
		})
	}
}

func run(ctx context.Context, r *Run, a args, use func(name, args string, approved bool) (string, error)) (string, error) {
	raw, _ := json.Marshal(a)
	res, err := r.Execute(ctx, tools.Call{Args: raw, Use: func(_ context.Context, name string, args json.RawMessage, approved bool) (string, error) {
		return use(name, string(args), approved)
	}})
	return res.Text, err
}

func TestScriptsCallTools(t *testing.T) {
	each(t, func(t *testing.T, r *Run) {
		out, err := run(t.Context(), r, args{Changes: true, Code: `
import jarvis, sys
from jarvis import fs_read, ToolError
total = sum(int(line) for line in fs_read(path="números.txt", raw=True).splitlines())
print("total", total)
try:
    jarvis.fs_write(path="x", content="1")
except ToolError as e:
    print("refused:", e, file=sys.stderr)
def deeper(): raise ValueError("ação")
deeper()
`}, func(name, args string, approved bool) (string, error) {
			if name == "fs_read" && args == `{"path": "n\u00fameros.txt", "raw": true}` && approved {
				return "1\n2\n39\n", nil
			}
			return "", tools.Failf(tools.KindDenied, "not here: %s", name)
		})
		if err != nil || !strings.HasPrefix(out, "exit code: 1 (") || !strings.Contains(out, "total 42\nrefused: not here: fs_write\n") ||
			!strings.Contains(out, `def deeper(): raise ValueError("ação")`) || strings.Contains(out, "<string>") {
			t.Errorf("%v\n%s", err, out)
		}
	})
}

func TestTheSandboxHoldsNothing(t *testing.T) {
	t.Setenv("NVIDIA_API_KEY", "nvapi-should-not-leak")
	each(t, func(t *testing.T, r *Run) {
		out, err := run(t.Context(), r, args{Code: `
import os, socket, subprocess
print("env", sorted(os.environ))
for name in ("/home/user", "/root/.ssh", "/etc/shadow", "/var/run/docker.sock", "/proc/1/environ"):
    try:
        found = os.listdir(name) if os.path.isdir(name) else open(name, "rb").read()
        print("read", name, len(found), b"nvapi" in found if isinstance(found, bytes) else found)
    except OSError as e:
        print("no", name)
for address in (("1.1.1.1", 53), ("127.0.0.1", 5432), ("169.254.169.254", 80)):
    try:
        socket.create_connection(address, 2); print("connected", address)
    except OSError:
        pass
for name in ("/usr/x", "/etc/x", "/x"):
    try:
        open(name, "w"); print("wrote", name)
    except OSError:
        pass
print("child:", subprocess.run(["id", "-u"], capture_output=True, text=True).returncode)
open("/tmp/x", "w").write("scratch"); print(open("/tmp/x").read())
`}, nil)
		if err != nil || strings.Contains(out, "nvapi") || strings.Contains(out, "API_KEY") || strings.Contains(out, "connected") || strings.Contains(out, "wrote") ||
			strings.Contains(out, "read /home") || strings.Contains(out, "read /root") || strings.Contains(out, "read /var") || !strings.Contains(out, "read /proc/1/environ") || strings.Contains(out, " True") || !strings.Contains(out, "scratch") {
			t.Errorf("%v\n%s", err, out)
		}
	})
}

func TestScriptsHaveLimits(t *testing.T) {
	each(t, func(t *testing.T, r *Run) {
		for name, c := range map[string]struct {
			code, kind, text string
		}{
			"time":     {`print("before", flush=True)` + "\nwhile True: pass", tools.KindTimeout, "before"},
			"calls":    {"import jarvis\nfor i in range(60): jarvis.time_now()", "", "a script may call tools 50 times"},
			"memory":   {"x = 'x' * (3 << 30)\nprint('has it')", "", "exit code: 1"},
			"channel":  {"import os\nfor fd in range(3, 20):\n  try: os.write(fd, b'rubbish\\n')\n  except OSError: pass\nimport time; time.sleep(20)", tools.KindFailed, ""},
			"output":   {"print('A' * 3_000_000); print('END')", "", "END"},
			"exits":    {"import sys; sys.exit(3)", "", "exit code: 3"},
			"no input": {"print(repr(input()))", "", "EOFError"},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				started := time.Now()
				out, err := run(t.Context(), r, args{Code: c.code, Timeout: 5}, func(string, string, bool) (string, error) { return "now", nil })
				var f *tools.Failure
				if errors.As(err, &f); c.kind == "" && err != nil || c.kind != "" && (f == nil || f.Kind != c.kind) || !strings.Contains(out, c.text) || strings.Contains(out, "has it") {
					t.Errorf("%v\n%.2000s", err, out)
				}
				if len(out) > 1<<20 || time.Since(started) > 12*time.Second {
					t.Errorf("%d bytes in %s", len(out), time.Since(started))
				}
			})
		}
	})
}

func TestStoppingLeavesNoContainer(t *testing.T) {
	each(t, func(t *testing.T, r *Run) {
		ctx, cancel := context.WithCancel(t.Context())
		if _, err := run(ctx, r, args{Code: "import jarvis\njarvis.wait()\nwhile True: pass"}, func(string, string, bool) (string, error) {
			time.AfterFunc(100*time.Millisecond, cancel)
			return "", nil
		}); !errors.Is(err, context.Canceled) {
			t.Errorf("error %v", err)
		}
	})
}
