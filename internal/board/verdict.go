package board

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
)

func itoa(n int) string { return strconv.Itoa(n) }

// Verb is something that happens to a card as a whole.
type Verb string

// Verbs.
const (
	Complete       Verb = "complete"
	Block          Verb = "block"
	RequestReview  Verb = "request_review"
	RequestChanges Verb = "request_changes"
	Reopen         Verb = "reopen" // back to work: unblock, start now, or do again
	Hold           Verb = "hold"   // back to triage
	Archive        Verb = "archive"
	Heartbeat      Verb = "heartbeat"
)

// Action changes the state of a card.
type Action struct {
	Verb   Verb            `json:"action"`
	Card   int             `json:"-"` // zero for the card that the session of the author works on
	Text   string          `json:"text"`
	Facts  json.RawMessage `json:"facts"`
	Kind   string          `json:"kind"`     // of a block
	Until  *time.Time      `json:"until"`    // when a block ends by itself
	Review Actor           `json:"reviewer"` // of RequestReview; the user when empty
}

// Act applies an action.
func (s *Service) Act(ctx context.Context, user uuid.UUID, by Author, a Action) (c Card, err error) {
	if a.Text, err = by.text("text", a.Text, maxText); err != nil {
		return c, err
	}
	if len(a.Facts) > maxFacts {
		return c, apperr.Invalidf("the facts have at most %d bytes", maxFacts)
	}
	apply, ok := verbs[a.Verb]
	if !ok {
		return c, apperr.Invalidf("there is no action %q", a.Verb)
	}
	err = s.Store.Board(ctx, user, func(tx Tx) error {
		if c, err = target(ctx, tx, by, a.Card); err != nil {
			return err
		}
		return apply(ctx, tx, &c, by, a)
	})
	return c, err
}

// target finds the card of an action. The agent may act on the card its session works on, and on
// others that no worker holds.
func target(ctx context.Context, tx Tx, by Author, number int) (Card, error) {
	if by.actor() == User {
		return tx.Card(ctx, number)
	}
	own, err := tx.CardOf(ctx, by.Session)
	if number == 0 {
		if err != nil {
			return own, apperr.Conflictf("this session has no card in progress; say which card you mean")
		}
		return own, nil
	}
	c, err := tx.Card(ctx, number)
	if err == nil && c.TaskID != nil && c.Number != own.Number {
		return c, apperr.Conflictf("card %d is in the hands of a worker", number)
	}
	return c, err
}

var verbs = map[Verb]func(ctx context.Context, tx Tx, c *Card, by Author, a Action) error{
	Complete: complete, Block: block, RequestReview: requestReview, RequestChanges: requestChanges,
	Reopen: reopen, Hold: hold, Archive: archive, Heartbeat: heartbeat,
}

// move stores the new state of a card and says why in its history.
func move(ctx context.Context, tx Tx, c *Card, by Actor, kind, text string) error {
	c.FinishedAt = nil
	if now := tx.Now(); c.Status.Over() {
		c.FinishedAt = &now
	}
	if err := tx.SaveCard(ctx, *c); err != nil {
		return err
	}
	if err := tx.AddEvent(ctx, Event{Card: c.Number, Actor: by, Kind: kind, Text: text}); err != nil {
		return err
	}
	if !c.Status.Over() {
		return nil
	}
	children, err := tx.Children(ctx, c.Number)
	if err != nil {
		return err
	}
	for _, child := range children {
		if child.Status == Todo {
			if err := settleIn(ctx, tx, &child); err != nil {
				return err
			}
		}
	}
	return nil
}

// release takes the card from its worker. A worker that is not the author is told to stop.
func release(ctx context.Context, tx Tx, c *Card, by Author) error {
	if c.TaskID != nil && (c.SessionID == nil || *c.SessionID != by.Session) {
		if err := tx.CancelTask(ctx, *c.TaskID); err != nil {
			return err
		}
	}
	c.TaskID, c.SessionID = nil, nil
	return nil
}

func complete(ctx context.Context, tx Tx, c *Card, by Author, a Action) error {
	if c.Status.Over() {
		return apperr.Conflictf("card %d is already %s", c.Number, c.Status)
	}
	if by.actor() == Agent && a.Text == "" {
		return apperr.Invalidf("say in the summary what was done and how it was checked")
	}
	if err := release(ctx, tx, c, by); err != nil {
		return err
	}
	// A reviewer who approves keeps the summary of who did the work.
	if a.Text != "" && c.Status != Review {
		c.Summary = a.Text
	}
	if a.Facts != nil {
		c.Facts = a.Facts
	}
	c.Status, c.Reason, c.Block, c.WakeAt = Done, "", "", nil
	c.Failures, c.Blocks, c.Rounds = 0, 0, 0
	return move(ctx, tx, c, by.actor(), "completed", a.Text)
}

func block(ctx context.Context, tx Tx, c *Card, by Author, a Action) error {
	if a.Text == "" {
		return apperr.Invalidf("say what stopped the card")
	}
	if c.Status.Over() {
		return apperr.Conflictf("card %d is %s", c.Number, c.Status)
	}
	if a.Kind != "" && !slices.Contains([]string{Dependency, NeedsInput, Capability, Transient}, a.Kind) {
		return apperr.Invalidf("the kind of a block is dependency, needs_input, capability or transient")
	}
	if a.Until != nil && (a.Until.Before(tx.Now()) || a.Until.Sub(tx.Now()) > maxLateness) {
		return apperr.Invalidf("the time to continue is in the past or more than a year away")
	}
	if err := release(ctx, tx, c, by); err != nil {
		return err
	}
	c.Reason, c.Block, c.WakeAt = a.Text, a.Kind, a.Until
	if a.Kind == Dependency || a.Until != nil {
		if err := settleIn(ctx, tx, c); err != nil {
			return err
		}
		if c.Status != Ready {
			return move(ctx, tx, c, by.actor(), "waiting", a.Text)
		}
		c.Block = NeedsInput // nothing on the board would ever unlock it
	}
	c.Status = Blocked
	if by.actor() == Agent {
		if c.Blocks++; c.Blocks >= maxBlocks {
			c.Status, c.Blocks = Triage, 0
			return move(ctx, tx, c, System, "blocked", a.Text+"\n\nIt keeps getting blocked, so it needs a decision about what to do.")
		}
	}
	return move(ctx, tx, c, by.actor(), "blocked", a.Text)
}

func requestReview(ctx context.Context, tx Tx, c *Card, by Author, a Action) error {
	if c.Status != Running {
		return apperr.Conflictf("only a card in progress goes to review; card %d is %s", c.Number, c.Status)
	}
	if a.Text == "" {
		return apperr.Invalidf("say what was done and how it was checked")
	}
	if a.Review != "" && a.Review != User && a.Review != Agent {
		return apperr.Invalidf("the reviewer is user or agent")
	}
	if err := release(ctx, tx, c, by); err != nil {
		return err
	}
	c.Status, c.Summary, c.Reviewer = Review, a.Text, a.Review
	if c.Reviewer == "" {
		c.Reviewer = User
	}
	if a.Facts != nil {
		c.Facts = a.Facts
	}
	return move(ctx, tx, c, by.actor(), "sent to review", a.Text)
}

func requestChanges(ctx context.Context, tx Tx, c *Card, by Author, a Action) error {
	if c.Status != Review {
		return apperr.Conflictf("card %d is not in review", c.Number)
	}
	if a.Text == "" {
		return apperr.Invalidf("say what must change")
	}
	if err := release(ctx, tx, c, by); err != nil {
		return err
	}
	if c.Rounds++; c.Rounds >= maxRounds {
		c.Status, c.Reason, c.Block, c.Rounds = Blocked, "the review sent it back too many times", NeedsInput, 0
		return move(ctx, tx, c, by.actor(), "changes requested", a.Text)
	}
	if err := settleIn(ctx, tx, c); err != nil {
		return err
	}
	return move(ctx, tx, c, by.actor(), "changes requested", a.Text)
}

func reopen(ctx context.Context, tx Tx, c *Card, by Author, a Action) error {
	if c.Status == Running || c.Status == Ready {
		return apperr.Conflictf("card %d is already %s", c.Number, c.Status)
	}
	if err := release(ctx, tx, c, by); err != nil {
		return err
	}
	c.Reason, c.Block, c.WakeAt, c.Failures = "", "", nil, 0
	if by.actor() == User {
		c.Blocks = 0
	}
	if err := settleIn(ctx, tx, c); err != nil {
		return err
	}
	return move(ctx, tx, c, by.actor(), "back to work", a.Text)
}

func hold(ctx context.Context, tx Tx, c *Card, by Author, a Action) error {
	if err := release(ctx, tx, c, by); err != nil {
		return err
	}
	c.Status, c.Reason, c.WakeAt = Triage, a.Text, nil
	return move(ctx, tx, c, by.actor(), "held", a.Text)
}

func archive(ctx context.Context, tx Tx, c *Card, by Author, a Action) error {
	if c.Status == Archived {
		return apperr.Conflictf("card %d is already archived", c.Number)
	}
	if err := release(ctx, tx, c, by); err != nil {
		return err
	}
	c.Status, c.WakeAt = Archived, nil
	return move(ctx, tx, c, by.actor(), "archived", a.Text)
}

func heartbeat(ctx context.Context, tx Tx, c *Card, by Author, a Action) error {
	if c.SessionID == nil || *c.SessionID != by.Session {
		return apperr.Conflictf("only the worker of a card reports its progress")
	}
	if len(a.Text) > maxHeartbeat {
		return apperr.Invalidf("a progress note has at most %d bytes", maxHeartbeat)
	}
	return tx.AddEvent(ctx, Event{Card: c.Number, Actor: Agent, Kind: "progress", Text: a.Text})
}
