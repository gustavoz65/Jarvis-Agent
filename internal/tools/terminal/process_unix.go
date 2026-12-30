//go:build linux || darwin

package terminal

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// supervisor runs $2 with the shell $1 and records how it ended. A second process holds the input open
// until it is closed on purpose.
const supervisor = `cd -- "$4" || exit 1
sleep 2147483647 > "$3/in" & holder=$!; echo $holder > "$3/holder"
"$1" -c "$2" < "$3/in" > "$3/out" 2>&1; code=$?
kill $holder 2>/dev/null
echo $code > "$3/exit.tmp" && mv "$3/exit.tmp" "$3/exit"`

const background = true // whether this system can keep processes running

// launch starts the supervisor as the leader of a new session, so that nothing sent to the agent
// reaches it.
func launch(r *Run, home, command, cwd string) (group int, born string, err error) {
	if err := syscall.Mkfifo(filepath.Join(home, "in"), 0o600); err != nil {
		return 0, "", err
	}
	if err := os.WriteFile(filepath.Join(home, "out"), nil, 0o600); err != nil {
		return 0, "", err
	}
	cmd := exec.Command(r.shell, "-c", supervisor, "jarvis-process", r.shell, command, home, cwd) //nolint:gosec,noctx // judged by policy.go before; it must outlive the call
	cmd.Dir, cmd.Env = cwd, environment(r.dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, "", err
	}
	born = birth(cmd.Process.Pid)
	go func() { _ = cmd.Wait() }()
	return cmd.Process.Pid, born, nil
}

// birth identifies a process beyond its number, which the system reuses. It is empty when there is none.
func birth(pid int) string {
	if pid <= 0 {
		return "none"
	}
	if linuxProc() {
		if f := stat(strconv.Itoa(pid)); f != nil {
			return f[19]
		}
		return ""
	}
	out, _ := exec.Command("ps", "-o", "lstart=", "-p", strconv.Itoa(pid)).Output() //nolint:gosec,noctx // a number
	return strings.TrimSpace(string(out))
}

func linuxProc() bool { _, err := os.Stat("/proc/self/stat"); return err == nil }

// stat returns the fields of /proc/pid/stat from the state on, or nil when the process has ended. The
// name before them, in parentheses, may hold anything.
func stat(pid string) []string {
	b, err := os.ReadFile("/proc/" + pid + "/stat") //nolint:gosec // a number
	if err != nil {
		return nil
	}
	f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
	if len(f) < 20 || f[0] == "Z" {
		return nil
	}
	return f
}

// groupRuns ignores the ended members that nobody collected yet, which a signal would still find.
func groupRuns(group int) bool {
	if !linuxProc() {
		return !errors.Is(syscall.Kill(-group, 0), syscall.ESRCH)
	}
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err == nil {
			if f := stat(e.Name()); f != nil && f[2] == strconv.Itoa(group) {
				return true
			}
		}
	}
	return false
}

// private reports whether a directory is of this user, and nobody else can write to it.
func private(info os.FileInfo) bool {
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(s.Uid) == os.Getuid() && info.Mode().Perm()&0o022 == 0
}

func stopGroup(group int, born string) error {
	if group <= 1 || born == "" || birth(group) != born {
		return nil
	}
	_ = syscall.Kill(-group, syscall.SIGTERM)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if !groupRuns(group) {
			return nil
		}
	}
	if err := syscall.Kill(-group, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// feed writes to the input without waiting for a process that does not read.
func feed(fifo, data string) error {
	f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	for try := 0; errors.Is(err, syscall.ENXIO) && try < 40; try++ { // it may have just started
		time.Sleep(50 * time.Millisecond)
		f, err = os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	}
	if errors.Is(err, syscall.ENXIO) {
		return tools.Failf(tools.KindConflict, "the process does not read its input")
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	if n, err := f.WriteString(data); err != nil {
		return tools.Failf(tools.KindFailed, "the process took only %d of %d bytes", n, len(data))
	}
	return nil
}

func closeInput(x process, home string) error {
	b, err := os.ReadFile(filepath.Join(home, "holder"))
	if err != nil {
		return err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return err
	}
	if g, err := syscall.Getpgid(pid); err != nil || g != x.Group {
		return tools.Failf(tools.KindConflict, "the input is already closed")
	}
	return syscall.Kill(pid, syscall.SIGTERM)
}
