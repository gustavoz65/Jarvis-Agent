package postgres

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/gustavoz65/jarvis-agent/internal/apperr"
	"github.com/gustavoz65/jarvis-agent/internal/vault"
)

const loginCols = `name, origin, username, has_code, updated_at`

func scanLogin(row pgx.CollectableRow) (vault.Login, error) {
	var l vault.Login
	err := row.Scan(&l.Name, &l.Origin, &l.Username, &l.HasCode, &l.UpdatedAt)
	return l, err
}

// SaveLogin implements vault.Store.
func (s *Store) SaveLogin(ctx context.Context, user uuid.UUID, n vault.Login, sealed []byte) (vault.Login, error) {
	var l vault.Login
	err := s.tx(ctx, func(tx pgx.Tx) (err error) {
		if l, err = one(ctx, tx, "login", scanLogin, `INSERT INTO logins (user_id, name, origin, username, has_code, secret) VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (user_id, name) DO UPDATE SET origin = $3, username = $4, has_code = $5, secret = $6, updated_at = now() RETURNING `+loginCols,
			user, n.Name, n.Origin, n.Username, n.HasCode, sealed); err != nil {
			return err
		}
		return audit(ctx, tx, user, "user", "login_saved", l.Name, map[string]any{"origin": l.Origin})
	})
	return l, err
}

// Logins implements vault.Store.
func (s *Store) Logins(ctx context.Context, user uuid.UUID) ([]vault.Login, error) {
	return many(ctx, s.pool, "logins", scanLogin, `SELECT `+loginCols+` FROM logins WHERE user_id = $1 ORDER BY name`, user)
}

// LoginSecret implements vault.Store.
func (s *Store) LoginSecret(ctx context.Context, user uuid.UUID, name string) (vault.Login, []byte, error) {
	var sealed []byte
	l, err := one(ctx, s.pool, "login", func(row pgx.CollectableRow) (vault.Login, error) {
		var l vault.Login
		err := row.Scan(&l.Name, &l.Origin, &l.Username, &l.HasCode, &l.UpdatedAt, &sealed)
		return l, err
	}, `SELECT `+loginCols+`, secret FROM logins WHERE user_id = $1 AND name = $2`, user, name)
	return l, sealed, err
}

// DeleteLogin implements vault.Store.
func (s *Store) DeleteLogin(ctx context.Context, user uuid.UUID, name string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM logins WHERE user_id = $1 AND name = $2`, user, name)
		if err := mustAffect(tag, err, apperr.NotFoundf("there is no login named %q", name)); err != nil {
			return err
		}
		return audit(ctx, tx, user, "user", "login_deleted", name, nil)
	})
}
