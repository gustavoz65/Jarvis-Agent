package http_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/conversation"
	"github.com/gustavoz65/jarvis-agent/internal/scheduler"
	"github.com/gustavoz65/jarvis-agent/internal/skills"
	"github.com/gustavoz65/jarvis-agent/internal/tasks"
	"github.com/gustavoz65/jarvis-agent/internal/testllm"
)

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestTasksAndSchedules(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a, base, m := withModel(t, map[string]string{"JARVIS_WORKSPACE": dir}, func(r testllm.Request) testllm.Reply {
		if r.Last().Role == "user" && strings.Contains(r.Last().Content, "write") {
			return testllm.Use("fs_write", map[string]any{"path": "x", "content": "1"})
		}
		return testllm.Say("report on: %s", r.Last().Content)
	})
	c, _ := login(t, a, base, "Ana")
	var task, same tasks.Task
	c.do("POST", "/v1/tasks", map[string]any{"title": "News", "prompt": "write the news"}, 202, &task)
	var later tasks.Task
	c.do("POST", "/v1/tasks", map[string]any{"prompt": "tomorrow", "run_at": time.Now().Add(24 * time.Hour)}, 202, &later)
	work(t, a)
	until(t, "the task", func() bool { c.do("GET", "/v1/tasks/"+task.ID.String(), nil, 200, &same); return same.Status.Final() })
	if same.Status != tasks.Succeeded || !strings.Contains(same.Result, "nobody is present") || same.RunID == nil {
		t.Errorf("task %+v", same)
	}
	if _, err := os.Stat(filepath.Join(dir, "x")); err == nil {
		t.Error("an unattended run wrote a file without permission")
	}
	if sys := m.Seen()[0].System(); !strings.Contains(sys, "Nobody is watching") || m.Seen()[0].Has("schedule_manage") {
		t.Error("the background session was prepared as an interactive one")
	}
	c.do("POST", "/v1/tasks/"+later.ID.String()+"/cancel", nil, 200, &later)
	if later.Status != tasks.Cancelled {
		t.Errorf("cancelled task is %s", later.Status)
	}
	c.do("POST", "/v1/tasks/"+later.ID.String()+"/cancel", nil, 409, nil)

	c.do("POST", "/v1/schedules", map[string]any{"name": "s", "prompt": "check", "schedule": "whenever"}, 400, nil)
	var s scheduler.Schedule
	c.do("POST", "/v1/schedules", map[string]any{"name": "s", "prompt": "check the oven", "schedule": "every 1h"}, 201, &s)
	c.do("POST", "/v1/schedules", map[string]any{"name": "s", "prompt": "check", "schedule": "every 1h"}, 409, nil)
	if _, err := a.Store.Pool().Exec(t.Context(), `UPDATE schedules SET next_run_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup // the worker of this test ticks too
	for range 5 {
		wg.Go(func() { _, _ = a.Schedules.Tick(context.Background()) })
	}
	wg.Wait()
	var all struct{ Data []tasks.Task }
	until(t, "the scheduled run", func() bool {
		c.do("GET", "/v1/tasks?status=succeeded", nil, 200, &all)
		return len(all.Data) == 2
	})
	if got := all.Data[0]; got.Result != "report on: check the oven" || got.ScheduleID == nil || *got.ScheduleID != s.ID {
		t.Errorf("scheduled task %+v", got)
	}
	c.do("GET", "/v1/tasks", nil, 200, &all)
	if len(all.Data) != 3 {
		t.Errorf("%d tasks: an occurrence ran more than once", len(all.Data))
	}
	c.do("POST", "/v1/schedules/"+s.ID.String()+"/pause", nil, 200, &s)
	if s.Enabled || s.NextRunAt != nil {
		t.Errorf("paused schedule %+v", s)
	}
	c.do("POST", "/v1/schedules/"+s.ID.String()+"/resume", nil, 200, &s)
	if !s.Enabled || s.NextRunAt == nil || time.Until(*s.NextRunAt) < 59*time.Minute {
		t.Errorf("resumed schedule %+v", s)
	}
	c.do("DELETE", "/v1/schedules/"+s.ID.String(), nil, 204, nil)
}

func TestTaskSurvivesItsWorker(t *testing.T) {
	t.Parallel()
	a, base, m := withModel(t, nil, func(r testllm.Request) testllm.Reply { return testllm.Say("done once") })
	c, _ := login(t, a, base, "Ana")
	var task tasks.Task
	c.do("POST", "/v1/tasks", map[string]any{"prompt": "work"}, 202, &task)
	// A worker takes the task, completes the run and dies before storing the end of the task.
	held, err := a.Store.ClaimTask(t.Context(), "dead", 50*time.Millisecond, []string{tasks.KindPrompt})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Tasks.Handlers[tasks.KindPrompt](t.Context(), held); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	work(t, a)
	until(t, "the task", func() bool { c.do("GET", "/v1/tasks/"+task.ID.String(), nil, 200, &task); return task.Status.Final() })
	if task.Status != tasks.Succeeded || task.Result != "done once" || task.Attempts != 2 || len(m.Seen()) != 1 {
		t.Errorf("task %+v after %d inferences", task, len(m.Seen()))
	}
	if err := a.Store.EndTask(t.Context(), held.Lease(), tasks.Outcome{Status: tasks.Failed}); err == nil {
		t.Error("the dead worker could still change the task")
	}
}

func TestSubagents(t *testing.T) {
	t.Parallel()
	var together atomic.Int32
	both := make(chan struct{})
	a, base, m := withModel(t, nil, func(r testllm.Request) testllm.Reply {
		last := r.Last()
		switch {
		case strings.HasPrefix(last.Content, "count "):
			if together.Add(1) == 2 {
				close(both)
			}
			select { // each waits for the other, so that one after the other fails
			case <-both:
			case <-time.After(20 * time.Second):
				return testllm.Say("alone")
			}
			return testllm.Say("counted %s", strings.Fields(last.Content)[1])
		case last.Role == "user":
			return testllm.Use("agent_delegate", map[string]any{"tasks": []any{
				map[string]any{"goal": "count apples", "context": "there are 3"},
				map[string]any{"goal": "count pears", "tools": []string{"web_fetch"}}}})
		default:
			return testllm.Say("%s", last.Content)
		}
	})
	c, _ := login(t, a, base, "Ana")
	s := c.session()
	events := c.stream("POST", "/v1/sessions/"+s.ID.String()+"/runs", map[string]any{"message": "how many fruits? (private detail)", "stream": true}, nil)
	got := text(events)
	if !strings.Contains(got, "counted apples") || !strings.Contains(got, "counted pears") {
		t.Fatalf("answer %s", got)
	}
	children := 0
	for _, r := range m.Seen() {
		if !strings.HasPrefix(r.Last().Content, "count ") {
			continue
		}
		children++
		if strings.Contains(r.Text(), "private detail") {
			t.Error("a child saw the parent's conversation")
		}
		if !strings.Contains(r.System(), "You are a subagent") || !strings.Contains(r.System(), "Nobody is watching") {
			t.Error("the child does not know its role")
		}
		for _, forbidden := range []string{"agent_delegate", "memory_manage", "schedule_manage", "skill_propose"} {
			if r.Has(forbidden) {
				t.Errorf("a child was given %s", forbidden)
			}
		}
		if strings.Contains(r.Last().Content, "pears") && (len(r.Tools) != 1 || !r.Has("web_fetch")) {
			t.Errorf("tools of the restricted child: %+v", r.Tools)
		}
	}
	if children != 2 {
		t.Errorf("%d children", children)
	}
	var subs struct{ Data []conversation.Session }
	c.do("GET", "/v1/sessions?kind=subagent", nil, 200, &subs)
	if len(subs.Data) != 2 || subs.Data[0].Depth != 1 {
		t.Errorf("subagent sessions %+v", subs.Data)
	}
	c.do("GET", "/v1/sessions", nil, 200, &subs)
	if len(subs.Data) != 1 {
		t.Errorf("%d interactive sessions", len(subs.Data))
	}
}

func TestCancellingAParentStopsItsChildren(t *testing.T) {
	t.Parallel()
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	a, base, _ := withModel(t, map[string]string{"JARVIS_WORKER_LEASE": "1s"}, func(r testllm.Request) testllm.Reply {
		if r.Last().Content == "wait" {
			started <- struct{}{}
			<-release
		}
		if r.Has("agent_delegate") && r.Last().Role == "user" {
			return testllm.Use("agent_delegate", map[string]any{"tasks": []any{map[string]any{"goal": "wait"}}})
		}
		return testllm.Say("end")
	})
	defer close(release)
	c, _ := login(t, a, base, "Ana")
	var run conversation.Run
	c.do("POST", "/v1/sessions/"+c.session().ID.String()+"/runs", map[string]any{"message": "go"}, 202, &run)
	work(t, a)
	<-started
	c.do("POST", "/v1/runs/"+run.ID.String()+"/cancel", nil, 200, nil)
	c.wait(run.ID, conversation.RunCancelled)
	until(t, "the child", func() bool {
		var status string
		if err := a.Store.Pool().QueryRow(t.Context(), `SELECT status FROM runs WHERE parent_run_id = $1`, run.ID).Scan(&status); err != nil {
			t.Fatal(err)
		}
		return status == "cancelled"
	})
}

func TestEmergencyStopPausesRunningWork(t *testing.T) {
	t.Parallel()
	started := make(chan struct{}, 4)
	var calls atomic.Int32
	a, base, _ := withModel(t, map[string]string{"JARVIS_WORKER_LEASE": "1s"}, func(testllm.Request) testllm.Reply {
		if calls.Add(1) == 1 {
			started <- struct{}{}
			time.Sleep(1500 * time.Millisecond)
		}
		return testllm.Say("finished")
	})
	c, _ := login(t, a, base, "Ana")
	var run conversation.Run
	c.do("POST", "/v1/sessions/"+c.session().ID.String()+"/runs", map[string]any{"message": "go"}, 202, &run)
	work(t, a)
	<-started
	c.do("PUT", "/v1/admin/emergency-stop", map[string]any{"enabled": true}, 200, nil)
	c.wait(run.ID, conversation.RunQueued)
	time.Sleep(200 * time.Millisecond)
	c.wait(run.ID, conversation.RunQueued)
	if calls.Load() != 1 {
		t.Error("work went on during the emergency stop")
	}
	c.do("PUT", "/v1/admin/emergency-stop", map[string]any{"enabled": false}, 200, nil)
	c.wait(run.ID, conversation.RunSucceeded)
}

func TestSkillsNeedApproval(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	put := func(name, content string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("cooking/bread/SKILL.md", "---\nname: bread\ndescription: Bake bread\nmetadata: {x: 1}\n---\n# Bread\nSee references/flour.md")
	put("cooking/bread/references/flour.md", "type 65")
	put("cooking/bread/.env", "KEY=1")
	put("other/SKILL.md", "---\nname: mac-only\ndescription: x\nplatforms: [macos]\n---\nx")
	put("broken/SKILL.md", "no metadata")
	put("secret.txt", "outside the skill")
	a, base, m := withModel(t, map[string]string{"JARVIS_SKILL_DIRS": dir}, func(r testllm.Request) testllm.Reply {
		last := r.Last()
		if last.Role == "tool" {
			return testllm.Say("%s", last.Content)
		}
		name, rest, _ := strings.Cut(last.Content, " ")
		if name == "propose" {
			return testllm.Use("skill_propose", map[string]any{"name": "bread", "description": "Bake better bread", "content": "Use " + rest, "reason": "it worked"})
		}
		return testllm.Use("skill_view", map[string]any{"name": name, "file": rest})
	})
	c, _ := login(t, a, base, "Ana")
	say := func(msg string) string {
		t.Helper()
		return text(c.stream("POST", "/v1/sessions/"+c.session().ID.String()+"/runs", map[string]any{"message": msg, "stream": true}, nil))
	}
	if got := say("bread"); !strings.Contains(got, "See references") || !strings.Contains(got, "references/flour.md") || strings.Contains(got, ".env") {
		t.Errorf("bundled skill: %s", got)
	}
	if got := say("bread references/flour.md"); !strings.Contains(got, "type 65") {
		t.Errorf("file of a skill: %s", got)
	}
	for _, p := range []string{"../../secret.txt", ".env", "/etc/passwd"} {
		if got := say("bread " + p); strings.Contains(got, "outside the skill") || strings.Contains(got, "KEY") || strings.Contains(got, "root:") {
			t.Errorf("%s was read: %s", p, got)
		}
	}
	say("propose rye")
	if got := say("bread"); strings.Contains(got, "rye") {
		t.Error("a draft was used before its approval")
	}
	var versions struct{ Data []skills.Version }
	c.do("GET", "/v1/skills/versions?status=draft", nil, 200, &versions)
	if len(versions.Data) != 1 || versions.Data[0].Origin != skills.ByAgent || versions.Data[0].Reason != "it worked" {
		t.Fatalf("drafts %+v", versions.Data)
	}
	v := versions.Data[0]
	path := fmt.Sprintf("/v1/skills/%s/versions/%d", v.SkillID, v.Number)
	other, _ := login(t, a, base, "Eve")
	other.do("POST", path, map[string]any{"decision": "approve"}, 404, nil)
	c.do("POST", path, map[string]any{"decision": "approve"}, 200, &v)
	if v.Status != skills.Active || v.Content != "Use rye" {
		t.Errorf("approved %+v", v)
	}
	c.do("POST", path, map[string]any{"decision": "reject"}, 409, nil)
	if got := say("bread"); !strings.Contains(got, "rye") || !strings.Contains(got, "references/flour.md") {
		t.Errorf("approved skill, with the files of the one it replaces: %s", got)
	}
	if got := say("bread references/flour.md"); !strings.Contains(got, "type 65") {
		t.Errorf("file of the skill it replaces: %s", got)
	}
	seen := m.Seen()
	if sys := seen[len(seen)-1].System(); !strings.Contains(sys, "- bread: Bake better bread") || strings.Contains(sys, "mac-only") {
		t.Errorf("prompt: %s", sys)
	}
	c.do("POST", "/v1/skills", map[string]any{"name": "bread", "description": "Mine", "content": "Use spelt"}, 201, &v)
	if v.Number != 2 || v.Status != skills.Active {
		t.Errorf("new version %+v", v)
	}
	c.do("GET", "/v1/skills/versions", nil, 200, &versions)
	if i := slices.IndexFunc(versions.Data, func(v skills.Version) bool { return v.Number == 1 }); versions.Data[i].Status != skills.Retired {
		t.Errorf("previous version is %s", versions.Data[i].Status)
	}
	c.do("DELETE", "/v1/skills/"+v.SkillID.String(), nil, 204, nil)
	if got := say("bread"); !strings.Contains(got, "See references") {
		t.Errorf("after retiring, the bundled skill is back: %s", got)
	}
}

// What comes with the program must work here: a text that opens, that the user can change and store, and
// that names only tools that exist.
func TestShippedSkills(t *testing.T) {
	t.Parallel()
	a, base, _ := withModel(t, map[string]string{"JARVIS_WORKSPACE": t.TempDir(), "JARVIS_TERMINAL_ENABLED": "true", "JARVIS_BROWSER_ENABLED": "true",
		"JARVIS_STATE_DIR": t.TempDir(), "JARVIS_SEARCH_PROVIDER": "searxng", "JARVIS_SEARCH_URL": "http://127.0.0.1:1", "JARVIS_VISION_MODELS": "ollama:x"}, func(testllm.Request) testllm.Reply { return testllm.Say("ok") })
	c, _ := login(t, a, base, "Ana")
	var all struct{ Data []skills.Summary }
	c.do("GET", "/v1/skills", nil, 200, &all)
	if len(all.Data) != 18 {
		t.Errorf("%d skills", len(all.Data))
	}
	mentioned := regexp.MustCompile("`((?:agent|board|browser|code|connection|device|fs|image|memory|process|schedule|screen|session|skill|speech|terminal|todo|user|vision|weather|web)_[a-z_]+)`")
	tools, names := map[string]bool{}, map[string]bool{}
	for _, s := range all.Data {
		names[s.Name] = true
	}
	for _, s := range all.Data {
		var d skills.Document
		c.do("GET", "/v1/skills/text?name="+s.Name, nil, 200, &d)
		if s.Origin != skills.Bundled || s.Replaces || !strings.HasPrefix(d.Content, "# ") || len(d.Files) > 0 {
			t.Errorf("%+v %+v", s, d)
		}
		for _, m := range mentioned.FindAllStringSubmatch(d.Content, -1) {
			tools[strings.Replace(m[1], "_", ".", 1)] = true
		}
		for _, m := range regexp.MustCompile("(?:skill|use|com|para) `([a-z]+(?:-[a-z]+)+)`").FindAllStringSubmatch(d.Content, -1) {
			if !names[m[1]] {
				t.Errorf("%s names the skill %s, which does not exist", s.Name, m[1])
			}
		}
		raw, err := skills.Format(s.Description, d.Content)
		if err != nil {
			t.Fatal(err)
		}
		if about, content, err := skills.Parse(append([]byte("\ufeff"), bytes.ReplaceAll(raw, []byte("\n"), []byte("\r\n"))...)); err != nil || about != s.Description || content != strings.TrimSpace(d.Content) {
			t.Errorf("%s changes when it goes through an editor: %v", s.Name, err)
		}
		c.do("POST", "/v1/skills", map[string]any{"name": s.Name, "description": s.Description, "content": d.Content + "\nMais uma linha."}, 201, nil)
	}
	for id := range tools {
		c.do("PUT", "/v1/tools/"+id+"/policy", map[string]any{"verdict": "ask"}, 200, nil)
	}
	c.do("GET", "/v1/skills", nil, 200, &all)
	if len(all.Data) != 18 || !all.Data[0].Replaces || all.Data[0].Origin != skills.ByUser {
		t.Errorf("after changing them: %+v", all.Data)
	}
	c.do("GET", "/v1/skills/text?name=nothing", nil, 404, nil)
	c.do("GET", "/v1/skills/text", nil, 404, nil)
}
