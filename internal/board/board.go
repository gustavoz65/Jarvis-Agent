// Package board is the work the user and the agent share: cards that wait for each other, go through
// review, and are done by the user or by a background worker of the agent.
//
// Every change happens in one transaction that holds the lock of the user's board, so the rules below
// always see a consistent board. The worker of a card is a session; only that session may give the
// verdict about it.
package board

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/tasks"
)

// Status is the column of a card.
type Status string

// Columns.
const (
	Triage    Status = "triage"    // somebody must decide what to do with it
	Todo      Status = "todo"      // waits for other cards
	Scheduled Status = "scheduled" // waits for a time
	Ready     Status = "ready"
	Running   Status = "running"
	Blocked   Status = "blocked" // waits for the user
	Review    Status = "review"
	Done      Status = "done"
	Archived  Status = "archived"
)

// Statuses lists the columns in the order of the board.
func Statuses() []Status {
	return []Status{Triage, Todo, Scheduled, Ready, Running, Blocked, Review, Done, Archived}
}

// Over reports whether nothing is left to do.
func (s Status) Over() bool { return s == Done || s == Archived }

// Actor is who does something.
type Actor string

// Actors.
const (
	User   Actor = "user"
	Agent  Actor = "agent"
	System Actor = "system"
)

// Kinds of block.
const (
	Dependency = "dependency"
	NeedsInput = "needs_input"
	Capability = "capability"
	Transient  = "transient"
)

// Limits.
const (
	maxTitle     = 200
	maxText      = 20_000
	maxFacts     = 20_000
	maxFiles     = 20
	maxComments  = 200
	maxLinks     = 20
	maxOpen      = 500
	maxCreated   = 20 // cards that the worker of one card may create
	maxDepth     = 3
	maxFailures  = 3
	maxBlocks    = 3
	maxRounds    = 10
	maxLateness  = 366 * 24 * time.Hour
	maxHeartbeat = 500
)

// MaxFile is the size limit of an attachment.
const MaxFile = 10 << 20

// Card is a piece of work.
type Card struct {
	Number   int             `json:"card"`
	Title    string          `json:"title"`
	Body     string          `json:"body,omitempty"`
	Project  string          `json:"project,omitempty"`
	Priority int             `json:"priority"`
	Status   Status          `json:"status"`
	Assignee Actor           `json:"assignee"`
	Reviewer Actor           `json:"reviewer,omitempty"`
	Skills   []string        `json:"skills,omitempty"`
	Reason   string          `json:"reason,omitempty"`
	Block    string          `json:"block_kind,omitempty"`
	WakeAt   *time.Time      `json:"wake_at,omitempty"`
	Summary  string          `json:"summary,omitempty"`
	Facts    json.RawMessage `json:"facts,omitempty"`
	Failures int             `json:"failures,omitempty"`
	Rounds   int             `json:"review_rounds,omitempty"`

	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`

	UserID      uuid.UUID  `json:"-"`
	Blocks      int        `json:"-"` // blocks since a verdict; too many send the card to triage
	TaskID      *uuid.UUID `json:"-"`
	SessionID   *uuid.UUID `json:"-"`
	Permissions []string   `json:"-"` // nil for what the user may do
	Tools       []string   `json:"-"` // nil for all
	Parent      *int       `json:"-"`
	Depth       int        `json:"-"`
	Key         string     `json:"-"`
}

// Event is something that happened to a card. A comment is one too.
type Event struct {
	Card  int       `json:"-"`
	Actor Actor     `json:"actor"`
	Kind  string    `json:"kind"`
	Text  string    `json:"text,omitempty"`
	At    time.Time `json:"at"`
}

const commented = "comment"

// File is an attachment. Content is only read when it is asked for.
type File struct {
	ID      int64     `json:"file"`
	Card    int       `json:"-"`
	Actor   Actor     `json:"actor"`
	Name    string    `json:"name"`
	Source  string    `json:"source,omitempty"`
	Size    int       `json:"size"`
	At      time.Time `json:"at"`
	Content []byte    `json:"-"`
}

// Link says that the child waits for the parent.
type Link struct{ Parent, Child int }

// Filter selects cards. Zero values select everything but what is archived.
type Filter struct {
	Status   Status
	Assignee Actor
	Project  string
	Limit    int
}

// Tx is a board under its lock.
type Tx interface {
	Now() time.Time
	Card(ctx context.Context, number int) (Card, error)
	// CardOf is the card that a session works on.
	CardOf(ctx context.Context, session uuid.UUID) (Card, error)
	Cards(ctx context.Context, f Filter) ([]Card, error)
	// Attention lists the cards that Dispatch may have to act on, the most important first.
	Attention(ctx context.Context) ([]Card, error)
	InsertCard(ctx context.Context, c Card) (Card, error)
	SaveCard(ctx context.Context, c Card) error
	CardByKey(ctx context.Context, key string) (Card, error)
	// CountCards counts the ones not over, or the ones that the worker of a card created.
	CountCards(ctx context.Context, parent *int) (int, error)
	Parents(ctx context.Context, number int) ([]Card, error)
	Children(ctx context.Context, number int) ([]Card, error)
	Links(ctx context.Context) ([]Link, error)
	Link(ctx context.Context, l Link) error
	Unlink(ctx context.Context, l Link) error
	AddEvent(ctx context.Context, e Event) error
	Events(ctx context.Context, card int) ([]Event, error)
	AddFile(ctx context.Context, f File) (File, error)
	Files(ctx context.Context, card int) ([]File, error)
	Task(ctx context.Context, id uuid.UUID) (tasks.Task, error)
	Enqueue(ctx context.Context, n tasks.New) (tasks.Task, error)
	CancelTask(ctx context.Context, id uuid.UUID) error
}

// Store persists boards.
type Store interface {
	Board(ctx context.Context, user uuid.UUID, change func(Tx) error) error
	// BoardsToTend lists the users with something for Dispatch to do; none during an emergency stop.
	BoardsToTend(ctx context.Context) ([]uuid.UUID, error)
	CardFile(ctx context.Context, user uuid.UUID, card int, file int64) (File, error)
}

// Service applies the rules of the board.
type Service struct {
	Store      Store
	Log        *slog.Logger
	MaxRunning int // cards of a user in progress at once
}

// Details is a card with everything around it.
type Details struct {
	Card
	Parents  []Card  `json:"waits_for,omitempty"`
	Children []Card  `json:"unlocks,omitempty"`
	Comments []Event `json:"comments,omitempty"`
	History  []Event `json:"history,omitempty"`
	Files    []File  `json:"files,omitempty"`
}

// List returns cards.
func (s *Service) List(ctx context.Context, user uuid.UUID, f Filter) (out []Card, err error) {
	if f.Status != "" && !slices.Contains(Statuses(), f.Status) {
		return nil, apperr.Invalidf("there is no status %q", f.Status)
	}
	err = s.Store.Board(ctx, user, func(tx Tx) error { out, err = tx.Cards(ctx, f); return err })
	return out, err
}

// Show returns a card with its surroundings.
func (s *Service) Show(ctx context.Context, user uuid.UUID, number int) (d Details, err error) {
	err = s.Store.Board(ctx, user, func(tx Tx) error {
		c, err := tx.Card(ctx, number)
		if err != nil {
			return err
		}
		d, err = details(ctx, tx, c)
		return err
	})
	return d, err
}

func details(ctx context.Context, tx Tx, c Card) (d Details, err error) {
	d.Card = c
	if d.Parents, err = tx.Parents(ctx, c.Number); err != nil {
		return d, err
	}
	if d.Children, err = tx.Children(ctx, c.Number); err != nil {
		return d, err
	}
	for _, list := range [][]Card{d.Parents, d.Children} {
		for i := range list {
			list[i].Body = ""
		}
	}
	events, err := tx.Events(ctx, c.Number)
	if err != nil {
		return d, err
	}
	for _, e := range events {
		if e.Kind == commented {
			d.Comments = append(d.Comments, e)
		} else {
			d.History = append(d.History, e)
		}
	}
	d.Files, err = tx.Files(ctx, c.Number)
	return d, err
}

// Request describes a card to create.
type Request struct {
	Title    string     `json:"title"`
	Body     string     `json:"body"`
	Project  string     `json:"project"`
	Priority int        `json:"priority"`
	Assignee Actor      `json:"assignee"`
	WaitsFor []int      `json:"waits_for"`
	Skills   []string   `json:"skills"`
	StartAt  *time.Time `json:"start_at"`
	Triage   bool       `json:"triage"`
	Key      string     `json:"idempotency_key"`
}

// Author is who changes the board and what they may do. The zero value is the user.
type Author struct {
	Session     uuid.UUID // of the agent
	Permissions []string
	Tools       []string
}

func (a Author) actor() Actor {
	if a.Session == uuid.Nil {
		return User
	}
	return Agent
}

// text checks what will later be read by another session as part of its work.
func (a Author) text(what, s string, limit int) (string, error) {
	s = strings.TrimSpace(s)
	if n := utf8.RuneCountInString(s); n > limit {
		return "", apperr.Invalidf("the %s has %d characters; the limit is %d", what, n, limit)
	}
	if a.actor() == Agent {
		if reason, ok := security.CheckPersistent(s); !ok {
			return "", apperr.Invalidf("the %s cannot go to the board: %s", what, reason)
		}
	}
	return s, nil
}

// Create adds a card. The same idempotency key returns the card of the first time.
func (s *Service) Create(ctx context.Context, user uuid.UUID, by Author, r Request) (out Card, err error) {
	c := Card{UserID: user, Project: strings.TrimSpace(r.Project), Priority: r.Priority, Assignee: r.Assignee, Reviewer: User, Skills: r.Skills,
		WakeAt: r.StartAt, Permissions: by.Permissions, Tools: by.Tools, Key: r.Key, Status: Todo}
	if c.Title, err = by.text("title", r.Title, maxTitle); err != nil {
		return c, err
	}
	if c.Body, err = by.text("body", r.Body, maxText); err != nil {
		return c, err
	}
	if c.Assignee == "" {
		c.Assignee = Agent
	}
	switch {
	case c.Title == "":
		return c, apperr.Invalidf("a card needs a title")
	case c.Assignee != Agent && c.Assignee != User:
		return c, apperr.Invalidf("the assignee is agent or user")
	case utf8.RuneCountInString(c.Project) > 100 || len(c.Key) > 200 || len(c.Skills) > 20 || len(r.WaitsFor) > maxLinks:
		return c, apperr.Invalidf("the project has at most 100 characters, the key 200, and a card at most 20 skills and 20 cards to wait for")
	case c.Priority < -10 || c.Priority > 10:
		return c, apperr.Invalidf("the priority goes from -10 to 10")
	}
	err = s.Store.Board(ctx, user, func(tx Tx) error {
		if c.Key != "" {
			if out, err = tx.CardByKey(ctx, c.Key); err == nil {
				return nil
			}
		}
		if err := s.admit(ctx, tx, by, &c); err != nil {
			return err
		}
		if out, err = tx.InsertCard(ctx, c); err != nil {
			return err
		}
		for _, p := range r.WaitsFor {
			if err := link(ctx, tx, Link{p, out.Number}); err != nil {
				return err
			}
		}
		if err := tx.AddEvent(ctx, Event{Card: out.Number, Actor: by.actor(), Kind: "created"}); err != nil {
			return err
		}
		if r.Triage {
			out.Status = Triage
			return tx.SaveCard(ctx, out)
		}
		return settleIn(ctx, tx, &out)
	})
	return out, err
}

// admit applies the limits that keep an agent from flooding the board.
func (s *Service) admit(ctx context.Context, tx Tx, by Author, c *Card) error {
	if c.WakeAt != nil && c.WakeAt.Sub(tx.Now()) > maxLateness {
		return apperr.Invalidf("a card starts at most a year from now")
	}
	open, err := tx.CountCards(ctx, nil)
	if err != nil {
		return err
	}
	if open >= maxOpen {
		return apperr.Conflictf("the board has %d open cards, which is the limit", maxOpen)
	}
	if by.actor() == User {
		return nil
	}
	own, err := tx.CardOf(ctx, by.Session)
	if err != nil {
		return nil //nolint:nilerr // the agent is talking to the user, not working on a card
	}
	created, err := tx.CountCards(ctx, &own.Number)
	if err != nil {
		return err
	}
	if own.Depth >= maxDepth || created >= maxCreated {
		return apperr.Conflictf("the worker of a card may create %d cards, down to %d levels; do the rest yourself or describe it in your summary", maxCreated, maxDepth)
	}
	c.Parent, c.Depth = &own.Number, own.Depth+1
	return nil
}

// settleIn moves a card that has nothing left to do before it starts to the column where it waits.
func settleIn(ctx context.Context, tx Tx, c *Card) error {
	parents, err := tx.Parents(ctx, c.Number)
	if err != nil {
		return err
	}
	switch {
	case slices.ContainsFunc(parents, func(p Card) bool { return !p.Status.Over() }):
		c.Status = Todo
	case c.WakeAt != nil && c.WakeAt.After(tx.Now()):
		c.Status = Scheduled
	default:
		c.Status, c.WakeAt = Ready, nil
	}
	return tx.SaveCard(ctx, *c)
}

func link(ctx context.Context, tx Tx, l Link) error {
	if _, err := tx.Card(ctx, l.Parent); err != nil {
		return err
	}
	all, err := tx.Links(ctx)
	if err != nil {
		return err
	}
	if n := len(slices.DeleteFunc(slices.Clone(all), func(o Link) bool { return o.Child != l.Child })); n >= maxLinks {
		return apperr.Invalidf("a card waits for at most %d others", maxLinks)
	}
	if l.Parent == l.Child || reaches(all, l.Child, l.Parent) {
		return apperr.Conflictf("card %d already waits for card %d, so they would wait for each other forever", l.Parent, l.Child)
	}
	return tx.Link(ctx, l)
}

// reaches reports whether finishing from would, step by step, unlock to.
func reaches(all []Link, from, to int) bool {
	seen, next := map[int]bool{}, []int{from}
	for len(next) > 0 {
		n := next[0]
		next = next[1:]
		if n == to {
			return true
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		for _, l := range all {
			if l.Parent == n {
				next = append(next, l.Child)
			}
		}
	}
	return false
}

// Relate makes a card wait for another, or stops it from waiting.
func (s *Service) Relate(ctx context.Context, user uuid.UUID, by Author, l Link, wait bool) (c Card, err error) {
	err = s.Store.Board(ctx, user, func(tx Tx) error {
		if c, err = tx.Card(ctx, l.Child); err != nil {
			return err
		}
		kind := "waits for"
		if wait {
			if c.Status == Running || c.Status == Review || c.Status.Over() {
				return apperr.Conflictf("card %d is %s; it cannot start to wait now", c.Number, c.Status)
			}
			err = link(ctx, tx, l)
		} else {
			kind = "no longer waits for"
			err = tx.Unlink(ctx, l)
		}
		if err != nil {
			return err
		}
		if err := tx.AddEvent(ctx, Event{Card: c.Number, Actor: by.actor(), Kind: kind, Text: "card " + itoa(l.Parent)}); err != nil {
			return err
		}
		if c.Status == Todo || c.Status == Ready || c.Status == Scheduled {
			return settleIn(ctx, tx, &c)
		}
		return nil
	})
	return c, err
}

// Comment adds a note that later workers and the user read.
func (s *Service) Comment(ctx context.Context, user uuid.UUID, by Author, number int, text string) error {
	text, err := by.text("comment", text, maxText)
	if err != nil {
		return err
	}
	if text == "" {
		return apperr.Invalidf("the comment is empty")
	}
	return s.Store.Board(ctx, user, func(tx Tx) error {
		c, err := tx.Card(ctx, number)
		if err != nil {
			return err
		}
		events, err := tx.Events(ctx, number)
		if err != nil {
			return err
		}
		if n := len(slices.DeleteFunc(events, func(e Event) bool { return e.Kind != commented })); n >= maxComments {
			return apperr.Conflictf("card %d has %d comments, which is the limit", number, n)
		}
		return tx.AddEvent(ctx, Event{Card: c.Number, Actor: by.actor(), Kind: commented, Text: text})
	})
}

// Attach stores a file with a card.
func (s *Service) Attach(ctx context.Context, user uuid.UUID, by Author, f File) (out File, err error) {
	f.Name = strings.TrimSpace(f.Name[strings.LastIndexAny(f.Name, `/\`)+1:])
	if f.Name == "" || utf8.RuneCountInString(f.Name) > 200 || strings.ContainsFunc(f.Name, func(r rune) bool { return r < ' ' }) {
		return f, apperr.Invalidf("the file needs a name of at most 200 characters")
	}
	if len(f.Content) == 0 || len(f.Content) > MaxFile {
		return f, apperr.Invalidf("a file has 1 byte to %d MB", MaxFile>>20)
	}
	f.Actor, f.Size = by.actor(), len(f.Content)
	err = s.Store.Board(ctx, user, func(tx Tx) error {
		if _, err := tx.Card(ctx, f.Card); err != nil {
			return err
		}
		files, err := tx.Files(ctx, f.Card)
		if err != nil {
			return err
		}
		if len(files) >= maxFiles {
			return apperr.Conflictf("card %d has %d files, which is the limit", f.Card, maxFiles)
		}
		if out, err = tx.AddFile(ctx, f); err != nil {
			return err
		}
		return tx.AddEvent(ctx, Event{Card: f.Card, Actor: f.Actor, Kind: "attached", Text: f.Name})
	})
	return out, err
}
