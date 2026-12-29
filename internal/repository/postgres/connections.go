package postgres

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
	"github.com/gustavoz65/jarvis-agent/internal/connections"
)

const connectionCols = `name, target, trust_reads, tools, updated_at`

func scanConnection(row pgx.CollectableRow) (connections.Connection, error) {
	var c connections.Connection
	err := row.Scan(&c.Name, &c.Target, &c.TrustReads, &c.Tools, &c.UpdatedAt)
	return c, err
}

// SaveConnection implements connections.Store.
func (s *Store) SaveConnection(ctx context.Context, user uuid.UUID, n connections.Connection, sealed []byte) (connections.Connection, error) {
	offered, err := json.Marshal(n.Tools)
	if err != nil {
		return connections.Connection{}, err
	}
	var c connections.Connection
	err = s.tx(ctx, func(tx pgx.Tx) (err error) {
		if c, err = one(ctx, tx, "connection", scanConnection, `INSERT INTO connections (user_id, name, target, trust_reads, tools, access) VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (user_id, name) DO UPDATE SET target = $3, trust_reads = $4, tools = $5, access = $6, updated_at = now() RETURNING `+connectionCols,
			user, n.Name, n.Target, n.TrustReads, jsonText(offered), sealed); err != nil {
			return err
		}
		return audit(ctx, tx, user, "user", "connection_saved", c.Name, map[string]any{"target": c.Target, "tools": len(c.Tools), "trust_reads": c.TrustReads})
	})
	return c, err
}

// Connections implements connections.Store.
func (s *Store) Connections(ctx context.Context, user uuid.UUID) ([]connections.Connection, error) {
	return many(ctx, s.pool, "connections", scanConnection, `SELECT `+connectionCols+` FROM connections WHERE user_id = $1 ORDER BY name`, user)
}

// Connection implements connections.Store.
func (s *Store) Connection(ctx context.Context, user uuid.UUID, name string) (connections.Connection, []byte, error) {
	var sealed []byte
	c, err := one(ctx, s.pool, "connection", func(row pgx.CollectableRow) (connections.Connection, error) {
		var c connections.Connection
		err := row.Scan(&c.Name, &c.Target, &c.TrustReads, &c.Tools, &c.UpdatedAt, &sealed)
		return c, err
	}, `SELECT `+connectionCols+`, access FROM connections WHERE user_id = $1 AND name = $2`, user, name)
	return c, sealed, err
}

// ChangeAccess implements connections.Store.
func (s *Store) ChangeAccess(ctx context.Context, user uuid.UUID, name string, change func([]byte) ([]byte, error)) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		sealed, err := one(ctx, tx, "connection", pgx.RowTo[[]byte], `SELECT access FROM connections WHERE user_id = $1 AND name = $2 FOR UPDATE`, user, name)
		if err != nil {
			return err
		}
		if sealed, err = change(sealed); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE connections SET access = $3 WHERE user_id = $1 AND name = $2`, user, name, sealed)
		return err
	})
}

// DeleteConnection implements connections.Store.
func (s *Store) DeleteConnection(ctx context.Context, user uuid.UUID, name string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM connections WHERE user_id = $1 AND name = $2`, user, name)
		if err := mustAffect(tag, err, apperr.NotFoundf("there is no connection named %q", name)); err != nil {
			return err
		}
		return audit(ctx, tx, user, "user", "connection_deleted", name, nil)
	})
}
