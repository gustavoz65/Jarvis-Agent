package board

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/agent"
	"github.com/gustavoz65/jarvis-agent/internal/apperr"
	"github.com/gustavoz65/jarvis-agent/internal/conversation"
	"github.com/gustavoz65/jarvis-agent/internal/identity"
	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/tasks"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// KindCard is the task of working on a card, or of reviewing it.
const KindCard = "board.card"

type cardPayload struct {
	Card int `json:"card"`
}

// Dispatch moves the boards forward: it settles the cards whose worker ended without a verdict, wakes
// the ones whose time came, and gives ready cards to workers. It returns how many it started.
func (s *Service) Dispatch(ctx context.Context) (started int, err error) {
	users, err := s.Store.BoardsToTend(ctx)
	if err != nil {
		return 0, err
	}
	for _, user := range users {
		n, failed := s.tend(ctx, user)
		started, err = started+n, errors.Join(err, failed)
	}
	return started, err
}

func (s *Service) tend(ctx context.Context, user uuid.UUID) (started int, err error) {
	err = s.Store.Board(ctx, user, func(tx Tx) error {
		cards, err := tx.Attention(ctx)
		if err != nil {
			return err
		}
		running := 0
		for _, c := range cards {
			switch {
			case c.TaskID != nil:
				t, err := tx.Task(ctx, *c.TaskID)
				if err != nil {
					return err
				}
				if !t.Status.Final() {
					running++
				} else if err := settle(ctx, tx, &c, t); err != nil {
					return err
				}
			case c.Status == Scheduled && c.WakeAt != nil && !c.WakeAt.After(tx.Now()):
				c.Reason, c.Block = "", ""
				if err := settleIn(ctx, tx, &c); err != nil {
					return err
				}
			}
		}
		if cards, err = tx.Attention(ctx); err != nil {
			return err
		}
		for _, c := range cards {
			forAgent := c.Status == Ready && c.Assignee == Agent || c.Status == Review && c.Reviewer == Agent
			if c.TaskID != nil || !forAgent || running >= s.MaxRunning {
				continue
			}
			if err := start(ctx, tx, &c); err != nil {
				return err
			}
			running++
			started++
		}
		return nil
	})
	return started, err
}

func start(ctx context.Context, tx Tx, c *Card) error {
	t, err := tx.Enqueue(ctx, tasks.New{ID: uuid.Must(uuid.NewV7()), UserID: c.UserID, Kind: KindCard, Title: fmt.Sprintf("Card %d: %s", c.Number, c.Title),
		Payload: cardPayload{c.Number}, MaxAttempts: 3})
	if err != nil {
		return err
	}
	kind := "review started"
	if c.TaskID = &t.ID; c.Status == Ready {
		c.Status, kind = Running, "started"
	}
	return move(ctx, tx, c, System, kind, "")
}

// settle closes an attempt whose worker did not say how the card ends.
func settle(ctx context.Context, tx Tx, c *Card, t tasks.Task) error {
	c.TaskID, c.SessionID = nil, nil
	switch {
	case t.Status == tasks.Cancelled:
		c.Status, c.Reason, c.Block = Blocked, "the work was cancelled", NeedsInput
		return move(ctx, tx, c, System, "cancelled", "")
	case t.Status == tasks.Succeeded && c.Status == Review:
		c.Reviewer = User
		return move(ctx, tx, c, System, "sent to review", "The agent gave no verdict, so the review is yours. It said:\n\n"+clip(t.Result, maxText))
	case t.Status == tasks.Succeeded:
		c.Status, c.Reviewer, c.Summary = Review, User, clip(t.Result, maxText)
		return move(ctx, tx, c, System, "sent to review", "The worker ended without saying whether the card is done. Its last message is the summary.")
	}
	if c.Failures++; c.Failures >= maxFailures {
		c.Status, c.Reason, c.Block, c.Failures = Blocked, "it failed "+itoa(maxFailures)+" times: "+t.Error, Transient, 0
	} else if c.Status == Running {
		c.Status = Ready
	}
	return move(ctx, tx, c, System, "failed", t.Error)
}

// Worker executes KindCard tasks.
type Worker struct {
	Board *Service
	Users interface {
		User(ctx context.Context, id uuid.UUID) (identity.User, error)
	}
	Prompter *tasks.Prompter
}

// Handle implements tasks.Handler.
func (w *Worker) Handle(ctx context.Context, t tasks.Task) (string, error) {
	var in cardPayload
	if err := json.Unmarshal(t.Payload, &in); err != nil {
		return "", tasks.Permanent(err)
	}
	user, err := w.Users.User(ctx, t.UserID)
	if err != nil {
		return "", err
	}
	var d Details
	err = w.Board.held(ctx, t, in.Card, func(tx Tx, c Card) error { d, err = details(ctx, tx, c); return err })
	if err != nil {
		return "", err
	}
	verdict, other := "board.request_review", "board.request_changes"
	if d.Status == Review {
		verdict, other = other, verdict
	}
	o := agent.SessionOptions{Kind: conversation.Background, Title: t.Title, Permissions: d.Permissions, Extra: []string{"board.heartbeat", verdict},
		Keep: func(def tools.Definition) bool {
			return !slices.Contains([]string{"schedule.manage", "board.list", "board.unblock", other}, def.ID) &&
				(d.Tools == nil || slices.Contains(d.Tools, def.ID))
		}}
	if d.Permissions == nil {
		o.Permissions = user.Permissions
	}
	return w.Prompter.Perform(ctx, t, user, o, d.brief(), func(session uuid.UUID) error {
		return w.Board.held(ctx, t, in.Card, func(tx Tx, c Card) error {
			c.SessionID = &session
			return tx.SaveCard(ctx, c)
		})
	})
}

// held gives the card of a task, as long as it still belongs to that task.
func (s *Service) held(ctx context.Context, t tasks.Task, number int, f func(Tx, Card) error) error {
	return s.Store.Board(ctx, t.UserID, func(tx Tx) error {
		c, err := tx.Card(ctx, number)
		if errors.Is(err, apperr.ErrNotFound) || err == nil && (c.TaskID == nil || *c.TaskID != t.ID) {
			return tasks.Permanent(fmt.Errorf("card %d was taken from this worker", number))
		}
		if err != nil {
			return err
		}
		return f(tx, c)
	})
}

// brief is the message that a worker starts with.
func (d Details) brief() string {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	if d.Status == Review {
		p("You review card %d of the board. Somebody else did the work below. Check it with your tools: do not trust the summary. "+
			"Then call board_complete if it is right, or board_request_changes with exactly what must change.\n", d.Number)
	} else {
		p("You are the worker of card %d of the board. Do what it asks, check the result, and end with exactly one of:\n"+
			"- board_complete, when it is done and checked\n"+
			"- board_request_review, when somebody should look at it before it counts as done\n"+
			"- board_block, when you cannot go on. Say what is missing\n"+
			"Do not leave without one of them. Work that others can do later goes in new cards.\n", d.Number)
	}
	p("\n# %s\n", d.Title)
	if d.Project != "" {
		p("Project: %s\n", d.Project)
	}
	if d.Body != "" {
		p("\n%s\n", d.Body)
	}
	if len(d.Skills) > 0 {
		p("\nOpen these skills first: %s\n", strings.Join(d.Skills, ", "))
	}
	for _, c := range d.Parents {
		text := c.Summary
		if c.Facts != nil {
			text += "\nFacts: " + string(c.Facts)
		}
		if text = strings.TrimSpace(text); text == "" {
			text = "It ended without a summary."
		}
		p("\n# What card %d (%s) delivered\n%s\n", c.Number, c.Title, security.WrapUntrusted(fmt.Sprintf("card %d", c.Number), clip(text, 6000)))
	}
	if d.Summary != "" {
		p("\n# Summary of the work done so far\n%s\n", clip(d.Summary, 6000))
	}
	d.past(&b)
	if len(d.Files) > 0 {
		p("\n# Files\nRead them with board_attachments.\n")
		for _, f := range d.Files {
			p("- %d: %s (%d bytes)\n", f.ID, f.Name, f.Size)
		}
	}
	return b.String()
}

// past tells what earlier workers, reviewers and the user said.
func (d Details) past(b *strings.Builder) {
	section := func(title string, events []Event, last int) {
		if len(events) == 0 {
			return
		}
		fmt.Fprintf(b, "\n# %s\n", title)
		for _, e := range events[max(0, len(events)-last):] {
			fmt.Fprintf(b, "- %s, %s", e.At.UTC().Format(time.RFC3339), e.Actor)
			if e.Kind != commented {
				fmt.Fprintf(b, ", %s", e.Kind)
			}
			if e.Text != "" {
				fmt.Fprintf(b, ": %s", strings.ReplaceAll(clip(e.Text, 3000), "\n", "\n  "))
			}
			b.WriteByte('\n')
		}
	}
	section("Comments", d.Comments, 20)
	worth := []string{"failed", "blocked", "waiting", "changes requested", "back to work", "cancelled"}
	section("What happened before", slices.DeleteFunc(slices.Clone(d.History), func(e Event) bool { return !slices.Contains(worth, e.Kind) }), 10)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}
