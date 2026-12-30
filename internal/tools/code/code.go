// Package code runs Python written by the model, in a sandbox, with the tools of the session at hand. It
// is off by default.
//
// The sandbox has no network and none of the files or credentials of this machine. Whatever the script
// wants from outside goes through the tools, where each call is judged and recorded as if the model had
// made it.
package code

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

//go:embed boot.py
var boot string

const (
	defaultTimeout = 2 * time.Minute
	maxTimeout     = 10 * time.Minute
	maxCalls       = 50
	maxMessage     = 8 << 20
)

// Run is the tool.
type Run struct{ sandbox sandbox }

// New uses the sandbox with the given name. The image is for Docker.
func New(name, image string) (*Run, error) {
	build, ok := sandboxes[name]
	if !ok {
		return nil, fmt.Errorf("there is no sandbox %q; use %s or %s", name, Docker, Bubblewrap)
	}
	if _, err := exec.LookPath(name); err != nil {
		return nil, fmt.Errorf("the sandbox needs the program %s: %w", name, err)
	}
	return &Run{build(image)}, nil
}

type args struct {
	Code    string `json:"code"`
	Changes bool   `json:"allow_changes"`
	Timeout int    `json:"timeout_seconds"`
}

// Definition implements tools.Tool. The script alone reaches nothing outside the sandbox, so running it
// changes nothing.
func (*Run) Definition() tools.Definition {
	return tools.Definition{ID: "code.run", Effect: permissions.Internal, Location: tools.Local, Untrusted: true, Timeout: maxTimeout + 30*time.Second,
		Permissions: []string{permissions.CodeRun},
		Description: "Run a Python 3 script and return what it prints. Use it for calculations, for data, and to call several tools with logic between the calls. " +
			"The script starts from nothing each time, without network or files, and has the standard library. It reaches your tools through the module jarvis, with the arguments they always take: " +
			"jarvis.fs_read(path=\"a.csv\", raw=True) returns text, and JSON results come as JSON text. A tool that fails raises jarvis.ToolError. Tools that need approval fail, unless allow_changes is set.",
		Parameters: `{"type":"object","additionalProperties":false,"required":["code"],"properties":{
			"code":{"type":"string","minLength":1,"maxLength":100000},
			"allow_changes":{"type":"boolean","description":"Ask the user to approve the script, so that its tools may change things such as files"},
			"timeout_seconds":{"type":"integer","minimum":1,"maximum":600,"description":"Default 120"}}}`}
}

// Assess implements tools.Assessor. The user reads the script before it may change anything.
func (*Run) Assess(_ context.Context, c tools.Call) tools.Assessment {
	var a args
	if err := c.Bind(&a); err != nil {
		return tools.Assessment{Verdict: permissions.Deny, Reason: "invalid arguments"}
	}
	if a.Changes {
		return tools.Assessment{Verdict: permissions.Ask, Reason: "the script may change things through the tools", Destroys: true}
	}
	return tools.Assessment{}
}

// Execute implements tools.Tool. A script that fails is a result, not a failure of the tool.
func (r *Run) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	var a args
	if err := c.Bind(&a); err != nil {
		return tools.Result{}, err
	}
	limit := defaultTimeout
	if a.Timeout > 0 {
		limit = time.Duration(a.Timeout) * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd, stop := r.sandbox.start(cctx)
	in, err := cmd.StdinPipe()
	if err != nil {
		return tools.Result{}, err
	}
	calls, err := cmd.StdoutPipe()
	if err != nil {
		return tools.Result{}, err
	}
	var out tools.Capture
	cmd.Stderr = &out
	cmd.WaitDelay = 3 * time.Second
	started := time.Now()
	if err := cmd.Start(); err != nil {
		return tools.Result{}, err
	}
	served := serve(cctx, in, calls, c, a, r.sandbox.limits)
	if served != nil || cctx.Err() != nil {
		cancel()
		stop()
	}
	err = cmd.Wait()
	took := time.Since(started).Round(10 * time.Millisecond)
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return tools.Text(out.String()), ctx.Err()
	case served != nil:
		return tools.Text(out.String()), served
	case cctx.Err() != nil:
		return tools.Text(out.String()), tools.Failf(tools.KindTimeout, "the script was stopped after %s", limit)
	case errors.As(err, &exit) || err == nil:
		return tools.Text(fmt.Sprintf("exit code: %d (%s)\n%s", cmd.ProcessState.ExitCode(), took, out.String())), nil
	}
	return tools.Result{}, err
}

type request struct {
	Tool string          `json:"tool"`
	Args json.RawMessage `json:"args"`
}

// serve hands the job over and answers the calls of the script until it ends.
func serve(ctx context.Context, in io.WriteCloser, calls io.Reader, c tools.Call, a args, limits map[string]int64) error {
	defer in.Close()
	to := json.NewEncoder(in)
	if err := to.Encode(map[string]any{"code": a.Code, "limits": limits}); err != nil {
		return nil //nolint:nilerr // the interpreter did not start, and its output says why
	}
	made := 0
	lines := bufio.NewScanner(calls)
	lines.Buffer(nil, maxMessage)
	for lines.Scan() {
		var r request
		if err := json.Unmarshal(lines.Bytes(), &r); err != nil {
			return tools.Failf(tools.KindFailed, "the script broke the channel to the tools")
		}
		answer := map[string]string{}
		if made++; made > maxCalls {
			answer["error"] = fmt.Sprintf("a script may call tools %d times", maxCalls)
		} else if text, err := c.Use(ctx, r.Tool, r.Args, a.Changes); err == nil {
			answer["text"] = text
		} else if failure := new(tools.Failure); errors.As(err, &failure) {
			answer["error"] = failure.Message
		} else {
			return err
		}
		if err := to.Encode(answer); err != nil {
			return nil //nolint:nilerr // the script ended without waiting for the answer
		}
	}
	if err := lines.Err(); errors.Is(err, bufio.ErrTooLong) {
		return tools.Failf(tools.KindFailed, "a call of the script has more than %d MB", maxMessage>>20)
	}
	return nil
}
