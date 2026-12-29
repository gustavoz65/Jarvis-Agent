package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// Limits of background processes.
const (
	maxProcesses  = 8              // running, by user
	maxProcessAge = 24 * time.Hour // then it is stopped
	maxOutput     = 64 << 20       // on disk; a process that writes more is stopped
	keepFinished  = 7 * 24 * time.Hour
	maxWait       = 5 * time.Minute
)

// Processes keeps the background processes of this host. Everything about them is in files, so they
// outlive a restart of the agent and another process of the same host can follow them.
type Processes struct{ dir string }

// process is what is known about a background process, stored as meta.json.
type process struct {
	ID      string    `json:"id"`
	User    uuid.UUID `json:"user"`
	Session uuid.UUID `json:"session"`
	Command string    `json:"command"`
	Group   int       `json:"group"` // process group, led by the supervisor
	Birth   string    `json:"birth"` // tells the group leader from a later process with the same number
	Started time.Time `json:"started"`
	Stopped string    `json:"stopped,omitempty"` // why the agent stopped it
}

type processState struct {
	ID       string    `json:"id"`
	Command  string    `json:"command"`
	Status   string    `json:"status"` // running, exited, or lost when the host stopped it without a trace
	ExitCode *int      `json:"exit_code,omitempty"`
	Started  time.Time `json:"started"`
	Stopped  string    `json:"stopped,omitempty"`
	Output   int64     `json:"output_bytes"`
}

// supervisor runs $2 with the shell $1 and records how it ended. A second process holds the input open
// until it is closed on purpose.
const supervisor = `cd -- "$4" || exit 1
sleep 2147483647 > "$3/in" & holder=$!; echo $holder > "$3/holder"
"$1" -c "$2" < "$3/in" > "$3/out" 2>&1; code=$?
kill $holder 2>/dev/null
echo $code > "$3/exit.tmp" && mv "$3/exit.tmp" "$3/exit"`

// NewProcesses keeps its files in dir, which only this user may read.
func NewProcesses(dir string) (*Processes, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	for _, d := range []string{filepath.Dir(dir), dir} { // the parent may stand in a shared /tmp
		if info, err := os.Lstat(d); err != nil || !info.IsDir() || info.Mode().Perm()&0o022 != 0 || !ours(info) {
			return nil, fmt.Errorf("%s must be a directory of this user that nobody else can write to", d)
		}
	}
	return &Processes{dir}, nil
}

func (p *Processes) start(r *Run, principal permissions.Principal, command, cwd string) (processState, error) {
	running := 0
	for _, x := range p.list(principal.UserID) {
		if p.state(x).Status == "running" {
			running++
		}
	}
	if running >= maxProcesses {
		return processState{}, tools.Failf(tools.KindConflict, "%d background processes are already running; stop one first", running)
	}
	x := process{ID: uuid.NewString()[:8], User: principal.UserID, Session: principal.SessionID, Command: command, Started: time.Now().UTC()}
	home := filepath.Join(p.dir, x.ID)
	if err := os.Mkdir(home, 0o700); err != nil {
		return processState{}, err
	}
	var err error
	if x.Group, x.Birth, err = launch(r, home, command, cwd); err == nil {
		err = p.save(x)
	}
	if err != nil {
		if x.Group != 0 {
			_ = stopGroup(x.Group, x.Birth)
		}
		_ = os.RemoveAll(home)
		return processState{}, err
	}
	return p.state(x), nil
}

func (p *Processes) save(x process) error {
	b, err := json.Marshal(x)
	if err != nil {
		return err
	}
	file := filepath.Join(p.dir, x.ID, "meta.json")
	if err := os.WriteFile(file+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

func (p *Processes) load(id string) (process, error) {
	var x process
	b, err := os.ReadFile(filepath.Join(p.dir, id, "meta.json"))
	if err == nil {
		err = json.Unmarshal(b, &x)
	}
	return x, err
}

func (p *Processes) all() []process {
	entries, _ := os.ReadDir(p.dir)
	var out []process
	for _, e := range entries {
		if x, err := p.load(e.Name()); err == nil {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(a, b process) int { return a.Started.Compare(b.Started) })
	return out
}

func (p *Processes) list(user uuid.UUID) []process {
	return slices.DeleteFunc(p.all(), func(x process) bool { return x.User != user })
}

var processID = regexp.MustCompile(`^[0-9a-f]{8}$`)

func (p *Processes) find(user uuid.UUID, id string) (process, error) {
	if processID.MatchString(id) {
		if x, err := p.load(id); err == nil && x.User == user {
			return x, nil
		}
	}
	return process{}, tools.Failf(tools.KindNotFound, "there is no process %q on this host; list shows the ones there are", id)
}

func (p *Processes) state(x process) processState {
	home := filepath.Join(p.dir, x.ID)
	s := processState{ID: x.ID, Command: x.Command, Started: x.Started, Stopped: x.Stopped, Status: "running"}
	alive := x.Stopped == "" && birth(x.Group) == x.Birth // before the exit file, which is written last
	if b, err := os.ReadFile(filepath.Join(home, "exit")); err == nil {
		s.Status = "exited"
		if code, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			s.ExitCode = &code
		}
	} else if x.Stopped != "" {
		s.Status = "exited"
	} else if !alive {
		s.Status = "lost"
	}
	if info, err := os.Stat(filepath.Join(home, "out")); err == nil {
		s.Output = info.Size()
	}
	return s
}

func (p *Processes) stop(x process, why string) error {
	if p.state(x).Status != "running" {
		return nil
	}
	if err := stopGroup(x.Group, x.Birth); err != nil {
		return err
	}
	x.Stopped = why
	return p.save(x)
}

// Sweep stops what passed its limits and forgets what ended long ago. Call it now and then.
func (p *Processes) Sweep(context.Context) error {
	var errs []error
	for _, x := range p.all() {
		s := p.state(x)
		switch {
		case s.Status == "running" && s.Output > maxOutput:
			errs = append(errs, p.stop(x, fmt.Sprintf("it wrote more than %d MB", maxOutput>>20)))
		case s.Status == "running" && time.Since(x.Started) > maxProcessAge:
			errs = append(errs, p.stop(x, "it ran for "+maxProcessAge.String()))
		case s.Status != "running" && time.Since(x.Started) > keepFinished:
			errs = append(errs, os.RemoveAll(filepath.Join(p.dir, x.ID)))
		}
	}
	return errors.Join(errs...)
}

// Manage is the tool that follows background processes.
type Manage struct{ p *Processes }

type manageArgs struct {
	Action  string `json:"action"`
	ID      string `json:"id"`
	Offset  *int64 `json:"offset"`
	Data    string `json:"data"`
	Enter   bool   `json:"enter"`
	Seconds int    `json:"seconds"`
}

// Definition implements tools.Tool.
func (*Manage) Definition() tools.Definition {
	return tools.Definition{ID: "process.manage", Effect: permissions.Write, Location: tools.Local, Untrusted: true, Timeout: maxWait + 15*time.Second,
		Permissions: []string{permissions.TerminalExec},
		Description: "Follow the processes started by terminal_run with background. list shows them all. read returns the state and the output from byte offset, or the end of it without offset; continue with next_offset. wait returns when the process ends or after some seconds. write sends data to its input, with enter for a final line break. close_input ends its input. stop kills it.",
		Parameters: `{"type":"object","additionalProperties":false,"required":["action"],"properties":{
			"action":{"type":"string","enum":["list","read","wait","write","close_input","stop"]},
			"id":{"type":"string","description":"Required except for list"},
			"offset":{"type":"integer","minimum":0},
			"seconds":{"type":"integer","minimum":1,"maximum":300,"description":"For wait. Default 30"},
			"data":{"type":"string","maxLength":10000},"enter":{"type":"boolean"}}}`}
}

// Assess implements tools.Assessor. Input can make a shell or a REPL do anything, so a person sees it.
// Stopping what the agent itself started needs nobody.
func (*Manage) Assess(c tools.Call) tools.Assessment {
	var a manageArgs
	if err := c.Bind(&a); err != nil || a.Action == "write" {
		return tools.Assessment{Verdict: permissions.Ask, Reason: "types into a running process"}
	}
	return tools.Assessment{ReadOnly: true}
}

// Available implements tools.Availability.
func (*Manage) Available(context.Context, permissions.Principal) bool { return background }

// Execute implements tools.Tool.
func (m *Manage) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	var a manageArgs
	if err := c.Bind(&a); err != nil {
		return tools.Result{}, err
	}
	if a.Action == "list" {
		out := []processState{}
		for _, x := range m.p.list(c.Principal.UserID) {
			out = append(out, m.p.state(x))
		}
		return tools.JSON(map[string]any{"processes": out}), nil
	}
	x, err := m.p.find(c.Principal.UserID, a.ID)
	if err != nil {
		return tools.Result{}, err
	}
	home := filepath.Join(m.p.dir, x.ID)
	switch a.Action {
	case "wait":
		if a.Seconds == 0 {
			a.Seconds = 30
		}
		limit := time.After(time.Duration(a.Seconds) * time.Second)
		for tick := time.NewTicker(100 * time.Millisecond); m.p.state(x).Status == "running"; {
			select {
			case <-ctx.Done():
				return tools.Result{}, ctx.Err()
			case <-limit:
				return m.read(x, a.Offset)
			case <-tick.C:
			}
		}
	case "write", "close_input":
		if m.p.state(x).Status != "running" {
			return tools.Result{}, tools.Failf(tools.KindConflict, "the process has ended")
		}
		if a.Action == "write" {
			if a.Enter {
				a.Data += "\n"
			}
			err = feed(filepath.Join(home, "in"), a.Data)
		} else {
			err = closeInput(x, home)
		}
		if err != nil {
			return tools.Result{}, err
		}
		time.Sleep(300 * time.Millisecond) // often enough for the reaction to be in the output
	case "stop":
		if err := m.p.stop(x, "stopped by the agent"); err != nil {
			return tools.Result{}, err
		}
		x.Stopped = "stopped by the agent"
	}
	return m.read(x, a.Offset)
}

const processPage = 20_000

func (m *Manage) read(x process, offset *int64) (tools.Result, error) {
	s := m.p.state(x) // first, so that an ended process comes with all its output
	f, err := os.Open(filepath.Join(m.p.dir, x.ID, "out"))
	if err != nil {
		return tools.Result{}, err
	}
	defer f.Close()
	from := max(0, s.Output-processPage)
	if offset != nil {
		from = min(*offset, s.Output)
	}
	b := make([]byte, processPage)
	n, err := f.ReadAt(b, from)
	if err != nil && !errors.Is(err, io.EOF) {
		return tools.Result{}, err
	}
	return tools.JSON(struct {
		processState
		From int64  `json:"from"`
		Next int64  `json:"next_offset"`
		Text string `json:"output"`
	}{s, from, from + int64(n), strings.ToValidUTF8(string(b[:n]), "\uFFFD")}), nil
}
