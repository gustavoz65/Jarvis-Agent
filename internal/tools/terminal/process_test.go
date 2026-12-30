//go:build linux || darwin

package terminal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

type bench struct {
	t    *testing.T
	run  *Run
	user uuid.UUID
}

type seen struct {
	ID, Status, Output, Stopped string
	Code                        *int  `json:"exit_code"`
	Next                        int64 `json:"next_offset"`
}

func newBench(t *testing.T, state string) *bench {
	t.Helper()
	p, err := NewProcesses(state)
	if err != nil {
		t.Fatal(err)
	}
	r, err := New(t.TempDir(), false, p)
	if err != nil {
		t.Fatal(err)
	}
	b := &bench{t, r, uuid.New()}
	t.Cleanup(func() {
		for _, x := range p.all() {
			_ = p.stop(x, "the test ended")
		}
	})
	return b
}

func (b *bench) call(tool tools.Tool, args map[string]any) (seen, error) {
	b.t.Helper()
	raw, _ := json.Marshal(args)
	res, err := tool.Execute(b.t.Context(), tools.Call{Args: raw, Principal: permissions.Principal{UserID: b.user}})
	var s seen
	if err == nil {
		out, _ := json.Marshal(res.Data)
		if err := json.Unmarshal(out, &s); err != nil {
			b.t.Fatal(err)
		}
	}
	return s, err
}

func (b *bench) start(command string) string {
	b.t.Helper()
	s, err := b.call(b.run, map[string]any{"command": command, "background": true})
	if err != nil || s.Status != "running" {
		b.t.Fatalf("%q: %+v %v", command, s, err)
	}
	return s.ID
}

func (b *bench) manage(action, id string, more ...any) seen {
	b.t.Helper()
	args := map[string]any{"action": action, "id": id}
	for i := 0; i < len(more); i += 2 {
		args[more[i].(string)] = more[i+1]
	}
	s, err := b.call(&Manage{b.run.processes}, args)
	if err != nil {
		b.t.Fatalf("%s: %v", action, err)
	}
	return s
}

func TestProcessLifecycle(t *testing.T) {
	t.Parallel()
	state := filepath.Join(t.TempDir(), "processes")
	b := newBench(t, state)

	id := b.start(`echo one; echo "$NVIDIA_API_KEY$DATABASE_URL"; sleep 0.3; echo two; exit 3`)
	s := b.manage("wait", id, "seconds", 20)
	if s.Status != "exited" || s.Code == nil || *s.Code != 3 || s.Output != "one\n\ntwo\n" {
		t.Errorf("finished: %+v", s)
	}
	if s = b.manage("read", id, "offset", 5); s.Output != "two\n" || s.Next != 9 {
		t.Errorf("page: %+v", s)
	}

	// Another process of the agent, on the same host, follows the ones that this one started.
	id = b.start(`while read -r line; do echo "got $line"; done; echo bye`)
	again := newBench(t, state)
	again.user = b.user
	if s = again.manage("write", id, "data", "hello", "enter", true); !strings.Contains(s.Output, "got hello") {
		t.Errorf("after writing: %+v", s)
	}
	again.manage("close_input", id)
	if s = b.manage("wait", id); s.Status != "exited" || !strings.HasSuffix(s.Output, "bye\n") {
		t.Errorf("after the end of input: %+v", s)
	}

	id = b.start(`trap '' TERM; (trap '' TERM; while :; do sleep 0.05; echo child >> beat; done) & while :; do sleep 0.05; done`)
	time.Sleep(300 * time.Millisecond)
	if s = b.manage("stop", id); s.Status != "exited" || s.Stopped == "" {
		t.Errorf("stopped: %+v", s)
	}
	size := func() int64 { i, _ := os.Stat(filepath.Join(b.run.dir, "beat")); return i.Size() }
	before := size()
	if time.Sleep(300 * time.Millisecond); before == 0 || size() != before {
		t.Error("a child survived the stop")
	}

	stranger := &bench{t, b.run, uuid.New()}
	for _, bad := range []string{id, "../" + id, "", "ffffffff"} {
		if _, err := stranger.call(&Manage{b.run.processes}, map[string]any{"action": "read", "id": bad}); err == nil {
			t.Errorf("a stranger read %q", bad)
		}
	}
}

func TestProcessLimits(t *testing.T) {
	t.Parallel()
	b := newBench(t, filepath.Join(t.TempDir(), "processes"))
	for range maxProcesses {
		b.start("sleep 30")
	}
	if _, err := b.call(b.run, map[string]any{"command": "sleep 30", "background": true}); err == nil {
		t.Error("too many processes")
	}
	all := b.run.processes.list(b.user)
	old, lost, done := all[0], all[1], all[2]
	old.Started = time.Now().Add(-maxProcessAge - time.Hour)
	_ = b.run.processes.save(old)
	lost.Birth = "another process with the same number"
	_ = b.run.processes.save(lost)
	b.manage("stop", done.ID)
	done, _ = b.run.processes.load(done.ID)
	done.Started = time.Now().Add(-keepFinished - time.Hour)
	_ = b.run.processes.save(done)
	if err := b.run.processes.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s := b.manage("read", old.ID); s.Status != "exited" || !strings.Contains(s.Stopped, "24h") {
		t.Errorf("old: %+v", s)
	}
	if s := b.manage("read", lost.ID); s.Status != "lost" {
		t.Errorf("lost: %+v", s)
	}
	if _, err := b.run.processes.find(b.user, done.ID); err == nil {
		t.Error("an ended process was kept for too long")
	}
	lost.Birth = birth(lost.Group) // so that the cleanup of the test finds it
	_ = b.run.processes.save(lost)
}

func TestProcessRisk(t *testing.T) {
	t.Parallel()
	m := &Manage{}
	for args, free := range map[string]bool{`{"action":"list"}`: true, `{"action":"stop","id":"x"}`: true, `{"action":"write","id":"x","data":"rm -rf /"}`: false} {
		if got := m.Assess(t.Context(), tools.Call{Args: json.RawMessage(args)}); got.ReadOnly != free {
			t.Errorf("%s: %+v", args, got)
		}
	}
	r := &Run{lang: 0}
	if got := r.Assess(t.Context(), tools.Call{Args: json.RawMessage(`{"command":"ls","background":true}`)}); got.ReadOnly {
		t.Error("a background process needs no approval")
	}
}
