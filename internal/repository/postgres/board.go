package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
	"github.com/gustavoz65/jarvis-agent/internal/board"
	"github.com/gustavoz65/jarvis-agent/internal/tasks"
)

const cardCols = `c.user_id, c.number, c.title, c.body, c.project, c.priority, c.status, c.assignee, c.reviewer, c.skills, c.reason, c.block_kind, c.wake_at,
	c.summary, c.facts, c.failures, c.blocks, c.rounds, c.task_id, c.session_id, c.permissions, c.tools, c.parent, c.depth, c.created_at, c.updated_at, c.finished_at`

func scanCard(row pgx.CollectableRow) (board.Card, error) {
	var c board.Card
	err := row.Scan(&c.UserID, &c.Number, &c.Title, &c.Body, &c.Project, &c.Priority, &c.Status, &c.Assignee, &c.Reviewer, &c.Skills, &c.Reason, &c.Block, &c.WakeAt,
		&c.Summary, &c.Facts, &c.Failures, &c.Blocks, &c.Rounds, &c.TaskID, &c.SessionID, &c.Permissions, &c.Tools, &c.Parent, &c.Depth, &c.CreatedAt, &c.UpdatedAt, &c.FinishedAt)
	return c, err
}

// boardLock is the first half of the advisory lock key of boards; the second identifies the user.
const boardLock = 0x626f6172 // "boar"

// Board implements board.Store.
func (s *Store) Board(ctx context.Context, user uuid.UUID, change func(board.Tx) error) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		b := &boardTx{tx: tx, user: user}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, boardLock, user.String()); err != nil {
			return err
		}
		// Not now(), which is when the transaction started, before it waited for the lock.
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&b.now); err != nil {
			return err
		}
		return change(b)
	})
}

// BoardsToTend implements board.Store.
func (s *Store) BoardsToTend(ctx context.Context) ([]uuid.UUID, error) {
	return many(ctx, s.pool, "boards", pgx.RowTo[uuid.UUID], `SELECT DISTINCT c.user_id FROM cards c LEFT JOIN tasks t ON t.id = c.task_id
		WHERE (c.task_id IS NOT NULL OR c.status IN ('ready', 'scheduled', 'review')) AND NOT `+stopped+` AND CASE
			WHEN c.task_id IS NOT NULL THEN t.status IN ('succeeded', 'failed', 'cancelled')
			WHEN c.status = 'scheduled' THEN c.wake_at <= now()
			WHEN c.status = 'ready' THEN c.assignee = 'agent'
			ELSE c.reviewer = 'agent' END`)
}

// CardFile implements board.Store.
func (s *Store) CardFile(ctx context.Context, user uuid.UUID, card int, file int64) (board.File, error) {
	return one(ctx, s.pool, "file", func(row pgx.CollectableRow) (f board.File, err error) {
		err = row.Scan(&f.ID, &f.Card, &f.Actor, &f.Name, &f.Source, &f.Size, &f.At, &f.Content)
		return f, err
	}, `SELECT id, card, actor, name, source, size, created_at, content FROM card_files WHERE user_id = $1 AND card = $2 AND id = $3`, user, card, file)
}

// boardTx implements board.Tx.
type boardTx struct {
	tx   pgx.Tx
	user uuid.UUID
	now  time.Time
}

func (b *boardTx) Now() time.Time { return b.now }

func (b *boardTx) card(ctx context.Context, where string, args ...any) (board.Card, error) {
	return one(ctx, b.tx, "card", scanCard, `SELECT `+cardCols+` FROM cards c WHERE c.user_id = $1 AND `+where, append([]any{b.user}, args...)...)
}

func (b *boardTx) cards(ctx context.Context, rest string, args ...any) ([]board.Card, error) {
	return many(ctx, b.tx, "cards", scanCard, `SELECT `+cardCols+` FROM cards c `+rest, append([]any{b.user}, args...)...)
}

func (b *boardTx) Card(ctx context.Context, number int) (board.Card, error) {
	c, err := b.card(ctx, `c.number = $2`, number)
	if errors.Is(err, apperr.ErrNotFound) {
		return c, apperr.NotFoundf("there is no card %d", number)
	}
	return c, err
}

func (b *boardTx) CardOf(ctx context.Context, session uuid.UUID) (board.Card, error) {
	return b.card(ctx, `c.session_id = $2 AND c.task_id IS NOT NULL`, session)
}

func (b *boardTx) CardByKey(ctx context.Context, key string) (board.Card, error) {
	return b.card(ctx, `c.idempotency_key = $2`, key)
}

const byImportance = ` ORDER BY c.priority DESC, c.number`

func (b *boardTx) Cards(ctx context.Context, f board.Filter) ([]board.Card, error) {
	return b.cards(ctx, `WHERE c.user_id = $1 AND CASE WHEN $2 = '' THEN c.status <> 'archived' ELSE c.status = $2 END
		AND ($3 = '' OR c.assignee = $3) AND ($4 = '' OR c.project = $4) ORDER BY c.finished_at DESC NULLS FIRST, c.priority DESC, c.number LIMIT $5`,
		f.Status, f.Assignee, f.Project, f.Limit)
}

func (b *boardTx) Attention(ctx context.Context) ([]board.Card, error) {
	return b.cards(ctx, `WHERE c.user_id = $1 AND (c.task_id IS NOT NULL OR c.status IN ('ready', 'scheduled', 'review'))`+byImportance)
}

func (b *boardTx) InsertCard(ctx context.Context, c board.Card) (board.Card, error) {
	var key *string
	if c.Key != "" {
		key = &c.Key
	}
	if c.Skills == nil {
		c.Skills = []string{}
	}
	return one(ctx, b.tx, "card", scanCard, `INSERT INTO cards AS c (user_id, number, title, body, project, priority, status, assignee, reviewer, skills, wake_at,
			permissions, tools, parent, depth, idempotency_key)
		VALUES ($1, (SELECT coalesce(max(number), 0) + 1 FROM cards WHERE user_id = $1), $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15) RETURNING `+cardCols,
		b.user, clean(c.Title), clean(c.Body), clean(c.Project), c.Priority, c.Status, c.Assignee, c.Reviewer, c.Skills, c.WakeAt, c.Permissions, c.Tools, c.Parent, c.Depth, key)
}

func (b *boardTx) SaveCard(ctx context.Context, c board.Card) error {
	var facts *string
	if c.Facts != nil {
		text := replaceNUL(string(c.Facts))
		facts = &text
	}
	_, err := b.tx.Exec(ctx, `UPDATE cards SET title = $3, body = $4, project = $5, priority = $6, status = $7, assignee = $8, reviewer = $9, reason = $10, block_kind = $11,
			wake_at = $12, summary = $13, facts = $14::jsonb, failures = $15, blocks = $16, rounds = $17, task_id = $18, session_id = $19, finished_at = $20, updated_at = now()
		WHERE user_id = $1 AND number = $2`, b.user, c.Number, clean(c.Title), clean(c.Body), clean(c.Project), c.Priority, c.Status, c.Assignee, c.Reviewer,
		clean(c.Reason), c.Block, c.WakeAt, clean(c.Summary), facts, c.Failures, c.Blocks, c.Rounds, c.TaskID, c.SessionID, c.FinishedAt)
	return translate(err)
}

func (b *boardTx) CountCards(ctx context.Context, parent *int) (n int, err error) {
	err = b.tx.QueryRow(ctx, `SELECT count(*) FROM cards WHERE user_id = $1 AND CASE WHEN $2::int IS NULL THEN status NOT IN ('done', 'archived') ELSE parent = $2 END`,
		b.user, parent).Scan(&n)
	return n, err
}

func (b *boardTx) Parents(ctx context.Context, number int) ([]board.Card, error) {
	return b.cards(ctx, `JOIN card_links l ON l.user_id = c.user_id AND l.parent = c.number WHERE c.user_id = $1 AND l.child = $2 ORDER BY c.number`, number)
}

func (b *boardTx) Children(ctx context.Context, number int) ([]board.Card, error) {
	return b.cards(ctx, `JOIN card_links l ON l.user_id = c.user_id AND l.child = c.number WHERE c.user_id = $1 AND l.parent = $2 ORDER BY c.number`, number)
}

func (b *boardTx) Links(ctx context.Context) ([]board.Link, error) {
	return many(ctx, b.tx, "links", pgx.RowToStructByPos[board.Link], `SELECT parent, child FROM card_links WHERE user_id = $1`, b.user)
}

func (b *boardTx) Link(ctx context.Context, l board.Link) error {
	_, err := b.tx.Exec(ctx, `INSERT INTO card_links (user_id, parent, child) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, b.user, l.Parent, l.Child)
	return translate(err)
}

func (b *boardTx) Unlink(ctx context.Context, l board.Link) error {
	tag, err := b.tx.Exec(ctx, `DELETE FROM card_links WHERE user_id = $1 AND parent = $2 AND child = $3`, b.user, l.Parent, l.Child)
	return mustAffect(tag, err, apperr.NotFoundf("card %d does not wait for card %d", l.Child, l.Parent))
}

func (b *boardTx) AddEvent(ctx context.Context, e board.Event) error {
	_, err := b.tx.Exec(ctx, `INSERT INTO card_events (user_id, card, actor, kind, text) VALUES ($1, $2, $3, $4, $5)`, b.user, e.Card, e.Actor, e.Kind, clean(e.Text))
	return translate(err)
}

func (b *boardTx) Events(ctx context.Context, card int) ([]board.Event, error) {
	return many(ctx, b.tx, "events", func(row pgx.CollectableRow) (e board.Event, err error) {
		err = row.Scan(&e.Card, &e.Actor, &e.Kind, &e.Text, &e.At)
		return e, err
	}, `SELECT card, actor, kind, text, created_at FROM card_events WHERE user_id = $1 AND card = $2 ORDER BY id`, b.user, card)
}

func (b *boardTx) AddFile(ctx context.Context, f board.File) (board.File, error) {
	err := b.tx.QueryRow(ctx, `INSERT INTO card_files (user_id, card, actor, name, source, size, content) VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id, created_at`,
		b.user, f.Card, f.Actor, clean(f.Name), clean(f.Source), f.Size, f.Content).Scan(&f.ID, &f.At)
	return f, translate(err)
}

func (b *boardTx) Files(ctx context.Context, card int) ([]board.File, error) {
	return many(ctx, b.tx, "files", func(row pgx.CollectableRow) (f board.File, err error) {
		err = row.Scan(&f.ID, &f.Card, &f.Actor, &f.Name, &f.Source, &f.Size, &f.At)
		return f, err
	}, `SELECT id, card, actor, name, source, size, created_at FROM card_files WHERE user_id = $1 AND card = $2 ORDER BY id`, b.user, card)
}

func (b *boardTx) Task(ctx context.Context, id uuid.UUID) (tasks.Task, error) {
	return one(ctx, b.tx, "task", scanTask, `SELECT `+taskCols+` FROM tasks t WHERE t.id = $1`, id)
}

func (b *boardTx) Enqueue(ctx context.Context, n tasks.New) (tasks.Task, error) {
	t, _, err := enqueueTask(ctx, b.tx, n)
	return t, err
}

func (b *boardTx) CancelTask(ctx context.Context, id uuid.UUID) error {
	_, err := cancelTask(ctx, b.tx, b.user, id)
	if errors.Is(err, apperr.ErrNotFound) { // it ended first
		return nil
	}
	return err
}
