package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/api"
	"github.com/gustavoz65/jarvis-agent/internal/app"
	"github.com/gustavoz65/jarvis-agent/internal/board"
	"github.com/gustavoz65/jarvis-agent/internal/conversation"
	"github.com/gustavoz65/jarvis-agent/internal/testllm"
)

// tend runs the worker and looks at the boards more often than it does.
func tend(t *testing.T, a *app.App) {
	t.Helper()
	work(t, a)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			if n, _ := a.Board.Dispatch(ctx); n > 0 {
				a.Tasks.Wake()
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
}

func (c client) card(number int) (d board.Details) {
	c.t.Helper()
	c.do("GET", fmt.Sprintf("/v1/cards/%d", number), nil, 200, &d)
	return d
}

func (c client) becomes(number int, want board.Status) board.Details {
	c.t.Helper()
	var d board.Details
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if d = c.card(number); d.Status == want {
			return d
		}
	}
	raw, _ := json.MarshalIndent(d, "", " ")
	c.t.Fatalf("card %d never became %s: %s", number, want, raw)
	return d
}

func (c client) newCard(r map[string]any) board.Card {
	c.t.Helper()
	var out board.Card
	c.do("POST", "/v1/cards", r, 201, &out)
	return out
}

func TestBoardFromConversationToDone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plan.txt"), []byte("the plan"), 0o600); err != nil {
		t.Fatal(err)
	}
	var reviews atomic.Int32
	a, base, m := withModel(t, map[string]string{"JARVIS_WORKSPACE": dir}, func(r testllm.Request) testllm.Reply {
		first, last := r.Messages[1].Content, r.Last()
		tool := last.Role == "tool"
		switch {
		case strings.Contains(first, "organise the trip"): // the conversation
			switch n := len(r.Messages); {
			case !tool:
				return testllm.Use("board_create", map[string]any{"title": "Find the train", "body": "Which train leaves first?"})
			case n == 4:
				return testllm.Use("board_create", map[string]any{"title": "Write the itinerary", "body": "Use the train.", "waits_for": []int{1}})
			case n == 6:
				return testllm.Use("board_attach", map[string]any{"card": 2, "path": "plan.txt"})
			}
			return testllm.Say("It is on the board.")
		case strings.Contains(first, "You review card 2"):
			if tool {
				return testllm.Say("reviewed")
			}
			if reviews.Add(1) == 1 {
				return testllm.Use("board_request_changes", map[string]any{"text": "the time is missing"})
			}
			return testllm.Use("board_complete", map[string]any{"text": "checked the time"})
		case strings.Contains(first, "worker of card 1"):
			if tool {
				return testllm.Say("finished")
			}
			return testllm.Use("board_complete", map[string]any{"text": "It leaves at 7:10", "facts": map[string]any{"train": "IC 12"}})
		case strings.Contains(first, "worker of card 2"):
			switch {
			case !tool:
				return testllm.Use("board_attachments", map[string]any{"file": 1})
			case strings.Contains(last.Content, "the plan"):
				text := "written"
				if strings.Contains(first, "the time is missing") {
					text = "written, with the time"
				}
				return testllm.Use("board_request_review", map[string]any{"text": text, "reviewer": "agent"})
			}
			return testllm.Say("handed over")
		}
		return testllm.Say("unexpected: %s", first)
	})
	c, _ := login(t, a, base, "Ana")
	c.stream("POST", "/v1/sessions/"+c.session().ID.String()+"/runs", map[string]any{"message": "organise the trip", "stream": true}, nil)
	if d := c.card(2); d.Status != board.Todo || len(d.Parents) != 1 || len(d.Files) != 1 || d.Files[0].Name != "plan.txt" || d.History[0].Actor != board.Agent {
		t.Fatalf("second card %+v", d)
	}
	tend(t, a)
	d := c.becomes(2, board.Done)
	if d.Summary != "written, with the time" || reviews.Load() != 2 || d.Parents[0].Status != board.Done || d.FinishedAt == nil {
		t.Errorf("card after two rounds of review: %+v", d)
	}
	var kinds []string
	for _, e := range d.History {
		kinds = append(kinds, e.Kind)
	}
	if got, want := strings.Join(kinds, ", "), "created, attached, started, sent to review, review started, changes requested, started, sent to review, review started, completed"; got != want {
		t.Errorf("history: %s", got)
	}
	for _, r := range m.Seen() {
		first := r.Messages[1].Content
		worker, review := strings.Contains(first, "worker of card"), strings.Contains(first, "You review")
		if strings.Contains(first, "worker of card 2") && (!strings.Contains(first, "It leaves at 7:10") || !strings.Contains(first, "IC 12")) {
			t.Errorf("the worker did not receive what the first card delivered: %s", first)
		}
		if r.Has("board_request_review") != worker || r.Has("board_heartbeat") != (worker || review) || (worker || review) && (r.Has("board_unblock") || r.Has("user_ask")) {
			t.Errorf("wrong verdict tools for %.60q", first)
		}
	}
}

func TestBoardWorkersThatFail(t *testing.T) {
	t.Parallel()
	a, base, _ := withModel(t, nil, func(r testllm.Request) testllm.Reply {
		first, tool := r.Messages[1].Content, r.Last().Role == "tool"
		switch {
		case strings.Contains(first, "# silent"):
			return testllm.Say("I looked at it and it seems fine")
		case strings.Contains(first, "# broken"):
			return testllm.Reply{Fail: true}
		case strings.Contains(first, "# stuck") && !tool:
			return testllm.Use("board_block", map[string]any{"text": "which account?", "kind": "needs_input"})
		}
		return testllm.Say("%s", r.Last().Content)
	})
	c, _ := login(t, a, base, "Ana")
	tend(t, a)
	silent, broken, stuck := c.newCard(map[string]any{"title": "silent"}), c.newCard(map[string]any{"title": "broken"}), c.newCard(map[string]any{"title": "stuck"})

	if d := c.becomes(silent.Number, board.Review); d.Reviewer != board.User || d.Summary != "I looked at it and it seems fine" {
		t.Errorf("a worker without a verdict should leave a review to the user: %+v", d)
	}
	if d := c.becomes(broken.Number, board.Blocked); !strings.Contains(d.Reason, "failed 3 times") {
		t.Errorf("reason %q", d.Reason)
	}
	if d := c.becomes(stuck.Number, board.Blocked); d.Reason != "which account?" || d.Block != board.NeedsInput {
		t.Errorf("blocked card %+v", d)
	}
	c.do("POST", fmt.Sprintf("/v1/cards/%d/comments", stuck.Number), map[string]any{"text": "the usual"}, 204, nil)
	// It blocks for the third time without a person in between, so it needs another decision.
	if _, err := a.Store.Pool().Exec(t.Context(), `UPDATE cards SET blocks = 2, status = 'ready' WHERE number = $1`, stuck.Number); err != nil {
		t.Fatal(err)
	}
	if d := c.becomes(stuck.Number, board.Triage); len(d.Comments) != 1 || d.Comments[0].Actor != board.User {
		t.Errorf("comments %+v", d.Comments)
	}
	// A reviewer who is a person.
	c.do("POST", fmt.Sprintf("/v1/cards/%d", silent.Number), map[string]any{"action": "request_changes"}, 400, nil)
	c.do("POST", fmt.Sprintf("/v1/cards/%d", silent.Number), map[string]any{"action": "complete"}, 200, nil)
	if d := c.card(silent.Number); d.Status != board.Done || d.Summary == "" {
		t.Errorf("approved card %+v", d)
	}
}

func TestBoardTakingACardStopsItsWorker(t *testing.T) {
	t.Parallel()
	calls := atomic.Int32{}
	started, release := make(chan struct{}, 10), make(chan struct{})
	a, base, _ := withModel(t, map[string]string{"JARVIS_WORKER_CONCURRENCY": "4"}, func(r testllm.Request) testllm.Reply {
		if strings.Contains(r.Messages[1].Content, "worker of card") {
			calls.Add(1)
			started <- struct{}{}
			<-release
			return testllm.Use("time_now", map[string]any{})
		}
		if r.Last().Role == "tool" {
			return testllm.Say("%s", r.Last().Content)
		}
		return testllm.Use("board_complete", map[string]any{"card": 1, "text": "done by the conversation"})
	})
	c, _ := login(t, a, base, "Ana")
	tend(t, a)
	n := c.newCard(map[string]any{"title": "long"}).Number
	<-started
	if out := text(c.stream("POST", "/v1/sessions/"+c.session().ID.String()+"/runs", map[string]any{"message": "finish card 1", "stream": true}, nil)); !strings.Contains(out, "in the hands of a worker") {
		t.Errorf("a conversation gave the verdict of somebody else's card: %s", out)
	}
	c.do("POST", fmt.Sprintf("/v1/cards/%d", n), map[string]any{"action": "hold", "text": "wait"}, 200, nil)
	var run conversation.RunStatus
	until(t, "the run of the worker to stop", func() bool {
		if err := a.Store.Pool().QueryRow(t.Context(), `SELECT r.status FROM runs r JOIN sessions s ON s.id = r.session_id WHERE s.kind = 'background'`).Scan(&run); err != nil {
			t.Fatal(err)
		}
		return run == conversation.RunCancelled
	})
	close(release)
	time.Sleep(300 * time.Millisecond) // time enough for somebody to continue it
	if d := c.card(n); d.Status != board.Triage || calls.Load() != 1 {
		t.Errorf("card %s after %d calls of the worker", d.Status, calls.Load())
	}
}

func TestBoardRules(t *testing.T) {
	t.Parallel()
	a, base, _ := withModel(t, map[string]string{"JARVIS_BOARD_WORKERS": "1"}, func(testllm.Request) testllm.Reply { return testllm.Say("x") })
	c, ana := login(t, a, base, "Ana")
	other, _ := login(t, a, base, "Bia")

	one := c.newCard(map[string]any{"title": "one", "idempotency_key": "k", "priority": -1})
	if again := c.newCard(map[string]any{"title": "uno", "idempotency_key": "k"}); again.Number != one.Number || again.Title != "one" {
		t.Errorf("the key created another card: %+v", again)
	}
	c.newCard(map[string]any{"title": "two", "waits_for": []int{1}})
	c.newCard(map[string]any{"title": "three", "waits_for": []int{2}})
	c.do("PUT", "/v1/cards/1/waits-for/3", nil, 409, nil)
	c.do("PUT", "/v1/cards/1/waits-for/1", nil, 409, nil)
	c.do("DELETE", "/v1/cards/1/waits-for/3", nil, 404, nil)
	c.do("POST", "/v1/cards", map[string]any{"title": "x", "waits_for": []int{99}}, 404, nil)
	c.do("POST", "/v1/cards", map[string]any{"title": " "}, 400, nil)
	c.do("POST", "/v1/cards/2", map[string]any{"action": "request_changes", "text": "x"}, 409, nil)
	c.do("POST", "/v1/cards/2", map[string]any{"action": "explode"}, 400, nil)
	later := c.newCard(map[string]any{"title": "later", "start_at": time.Now().Add(time.Hour)})
	if later.Status != board.Scheduled || later.Number != 4 {
		t.Errorf("a failed creation took a number, or the time was ignored: %+v", later)
	}
	if mine := c.newCard(map[string]any{"title": "mine", "assignee": "user", "priority": 5}); mine.Status != board.Ready {
		t.Errorf("my card %+v", mine)
	}
	if idea := c.newCard(map[string]any{"title": "idea", "triage": true}); idea.Status != board.Triage {
		t.Errorf("idea %+v", idea)
	}

	// Nobody else sees them, and numbers start again.
	other.do("GET", "/v1/cards/1", nil, 404, nil)
	if n := other.newCard(map[string]any{"title": "hers", "triage": true}).Number; n != 1 {
		t.Errorf("the first card of somebody else has number %d", n)
	}
	other.do("POST", "/v1/cards", map[string]any{"title": "x", "waits_for": []int{5}}, 404, nil)

	var f board.File
	content := make([]byte, 2<<20)
	c.do("POST", "/v1/cards/1/files", map[string]any{"name": "../a\x00b/photo.bin", "content": content}, 201, &f)
	var back api.CardFile
	c.do("GET", fmt.Sprintf("/v1/cards/1/files/%d", f.ID), nil, 200, &back)
	if len(back.Content) != len(content) || strings.ContainsAny(back.Name, "/\x00") {
		t.Errorf("file %q with %d bytes", back.Name, len(back.Content))
	}
	other.do("GET", fmt.Sprintf("/v1/cards/1/files/%d", f.ID), nil, 404, nil)

	// The emergency stop holds the board, one worker takes one card, and the most important goes first.
	urgent := c.newCard(map[string]any{"title": "urgent", "priority": 9})
	if _, err := a.Store.Pool().Exec(t.Context(), `UPDATE cards SET wake_at = now() - interval '1 second' WHERE number = 4`); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SetEmergencyStop(t.Context(), ana.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if n, err := a.Board.Dispatch(t.Context()); n != 0 || err != nil {
		t.Errorf("%d cards started during the emergency stop: %v", n, err)
	}
	if err := a.Store.SetEmergencyStop(t.Context(), ana.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	if n, err := a.Board.Dispatch(t.Context()); n != 1 || err != nil {
		t.Errorf("%d cards started: %v", n, err)
	}
	if u, l := c.card(urgent.Number), c.card(4); u.Status != board.Running || l.Status != board.Ready {
		t.Errorf("urgent is %s and the scheduled one is %s", u.Status, l.Status)
	}
	var all api.List[board.Card]
	c.do("GET", "/v1/cards", nil, 200, &all)
	var numbers []int
	for _, card := range all.Data {
		numbers = append(numbers, card.Number)
	}
	if !slices.Equal(numbers, []int{7, 5, 2, 3, 4, 6, 1}) {
		t.Errorf("order %v", numbers)
	}
	// Archiving frees who waits.
	c.do("POST", "/v1/cards/1", map[string]any{"action": "archive"}, 200, nil)
	if d := c.card(2); d.Status != board.Ready {
		t.Errorf("card 2 is %s", d.Status)
	}
}
