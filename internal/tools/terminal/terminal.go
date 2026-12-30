// Package terminal runs shell commands. It is off by default.
//
// The policy reduces mistakes and obvious abuse; it is not a sandbox. An approved command runs with
// the rights of this process, so on a server run the worker in a container.
package terminal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"mvdan.cc/sh/v3/syntax"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

const (
	defaultTimeout = 2 * time.Minute
	maxTimeout     = 10 * time.Minute
)

// Run is the terminal tool.
type Run struct {
	dir       string
	shell     string
	lang      syntax.LangVariant
	processes *Processes
	logins    bool
}

// Tools returns the terminal tools.
func (r *Run) Tools() []tools.Tool { return []tools.Tool{r, &Manage{r.processes}} }

// New confines the working directory to dir. Without a shell in the host the tools are not offered. With
// logins the programs find what the user configured for them, such as the accounts of git and gh.
func New(dir string, logins bool, p *Processes) (*Run, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return nil, fmt.Errorf("workspace: %w", err)
	}
	shell, lang := FindShell()
	return &Run{abs, shell, lang, p, logins}, nil
}

// FindShell returns the shell that runs the commands, empty when there is none, and the language it
// speaks: the policy must parse the same one.
func FindShell() (string, syntax.LangVariant) {
	if onWindows {
		return gitBash(), syntax.LangBash
	}
	if shell, err := exec.LookPath("bash"); err == nil {
		return shell, syntax.LangBash
	}
	shell, _ := exec.LookPath("sh")
	return shell, syntax.LangPOSIX
}

// gitBash finds the shell of Git for Windows. The bash of the PATH may be the one of WSL, which is
// another system, with other files, and may have no distribution installed.
func gitBash() string {
	var roots []string
	if git, err := exec.LookPath("git"); err == nil {
		dir := filepath.Dir(git) // Git\cmd, Git\bin or Git\mingw64\bin
		roots = append(roots, filepath.Dir(dir), filepath.Dir(filepath.Dir(dir)))
	}
	roots = append(roots, filepath.Join(os.Getenv("ProgramFiles"), "Git"), filepath.Join(os.Getenv("LocalAppData"), "Programs", "Git"))
	for _, root := range roots {
		shell := filepath.Join(root, "bin", "bash.exe")
		if info, err := os.Stat(shell); err == nil && info.Mode().IsRegular() && filepath.IsAbs(shell) { //nolint:gosec // where Git is installed
			return shell
		}
	}
	return ""
}

// Available implements tools.Availability.
func (r *Run) Available(context.Context, permissions.Principal) bool { return r.shell != "" }

type args struct {
	Command    string `json:"command"`
	Dir        string `json:"dir"`
	Timeout    int    `json:"timeout_seconds"`
	Background bool   `json:"background"`
}

// Definition implements tools.Tool.
func (*Run) Definition() tools.Definition {
	return tools.Definition{ID: "terminal.run", Effect: permissions.Write, Location: tools.Local, Untrusted: true, Timeout: maxTimeout + 15*time.Second,
		Permissions: []string{permissions.TerminalExec},
		Description: "Run a shell command in the workspace and return its exit code and output. There is no input and no terminal, so never run interactive programs. Prefer the fs tools for reading and editing files. For servers, watchers and anything longer than ten minutes set background: it returns at once with an ID for process_manage.",
		Parameters: `{"type":"object","additionalProperties":false,"required":["command"],"properties":{
			"command":{"type":"string","minLength":1,"maxLength":20000},
			"dir":{"type":"string","description":"Directory relative to the workspace"},
			"timeout_seconds":{"type":"integer","minimum":1,"maximum":600,"description":"Default 120"},
			"background":{"type":"boolean","description":"Keep it running and return its ID"}}}`}
}

// Assess implements tools.Assessor.
func (r *Run) Assess(_ context.Context, c tools.Call) tools.Assessment {
	var a args
	if err := c.Bind(&a); err != nil {
		return tools.Assessment{Verdict: permissions.Deny, Reason: "invalid arguments"}
	}
	risk := judge(a.Command, r.lang)
	if a.Background {
		risk.ReadOnly = false // it goes on when nobody looks
	}
	return risk
}

// Execute implements tools.Tool. A non-zero exit code is a result, not a failure of the tool.
func (r *Run) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	var a args
	if err := c.Bind(&a); err != nil {
		return tools.Result{}, err
	}
	dir, err := r.resolve(a.Dir)
	if err != nil {
		return tools.Result{}, err
	}
	if a.Background {
		s, err := r.processes.start(r, c.Principal, a.Command, dir)
		return tools.JSON(s), err
	}
	limit := defaultTimeout
	if a.Timeout > 0 {
		limit = min(time.Duration(a.Timeout)*time.Second, maxTimeout)
	}
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(cctx, r.shell, "-c", a.Command) //nolint:gosec // judged by policy.go before
	cmd.Dir = dir
	cmd.Env = r.environment()
	var out tools.Capture
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = 3 * time.Second
	start := time.Now()
	err = runIsolated(cmd)
	took := time.Since(start).Round(10 * time.Millisecond)
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return tools.Text(out.String()), ctx.Err()
	case cctx.Err() != nil:
		return tools.Text(out.String()), tools.Failf(tools.KindTimeout, "the command was stopped after %s", limit)
	case errors.As(err, &exit), errors.Is(err, exec.ErrWaitDelay), err == nil:
		return tools.Text(fmt.Sprintf("exit code: %d (%s)\n%s", cmd.ProcessState.ExitCode(), took, out.String())), nil
	default:
		return tools.Result{}, err
	}
}

// resolve keeps the working directory inside the workspace, links included.
func (r *Run) resolve(dir string) (string, error) {
	p, err := filepath.EvalSymlinks(filepath.Join(r.dir, filepath.Clean("/"+dir)))
	if err != nil {
		return "", tools.Failf(tools.KindNotFound, "%s does not exist in the workspace", dir)
	}
	if p != r.dir && !strings.HasPrefix(p, r.dir+string(filepath.Separator)) {
		return "", tools.Failf(tools.KindDenied, "%s is outside the workspace", dir)
	}
	return p, nil
}

// environment starts from nothing: the variables of this process hold credentials. The home directory is
// the workspace, so that programs do not find the logins of the user, unless the user wants that.
func (r *Run) environment() []string {
	home, own := r.dir, ""
	if r.logins {
		own, _ = os.UserHomeDir()
	}
	if own != "" {
		home = own
	}
	path := os.Getenv("PATH")
	if path == "" {
		path = "/usr/local/bin:/usr/bin:/bin"
	}
	env := []string{"PATH=" + path, "HOME=" + home, "TERM=dumb", "LANG=C.UTF-8", "PAGER=cat", "GIT_TERMINAL_PROMPT=0", "CI=1"}
	if own != "" {
		// Where programs keep their settings, and how they reach the keys that the system guards.
		for _, name := range []string{"USER", "USERNAME", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "SSH_AUTH_SOCK"} {
			if v := os.Getenv(name); v != "" {
				env = append(env, name+"="+v)
			}
		}
	}
	if onWindows { // without these its programs do not start, or do not know where to keep their files
		env = append(env, "USERPROFILE="+home)
	}
	if onWindows && own == "" {
		env = append(env, "APPDATA="+filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"))
	}
	for _, name := range []string{"TZ", "SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC", "PATHEXT", "TEMP", "TMP", "PROGRAMDATA", "PROGRAMFILES", "PROGRAMFILES(X86)"} {
		if v := os.Getenv(name); v != "" && (onWindows || name == "TZ") {
			env = append(env, name+"="+v)
		}
	}
	return env
}
