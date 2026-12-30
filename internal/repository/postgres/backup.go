package postgres

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/gustavoz65/jarvis-agent/internal/backup"
)

// copied are the tables of a backup, each one after those it refers to. The vectors of the memories are
// left out: the worker computes them again.
var copied = []string{
	"users", "api_tokens", "audit_log", "control_flags", "sessions", "runs", "messages", "run_events", "run_inputs",
	"tool_executions", "approvals", "tool_policies", "memories", "session_plans", "schedules", "tasks", "skills", "skill_versions",
	"gateways", "devices", "device_commands", "cards", "card_links", "card_events", "card_files", "logins", "connections",
}

// scratch is the schema where a backup is rebuilt before it replaces the data.
const scratch = "jarvis_restore"

// heading is the first line of a backup. After it comes each table, as COPY writes it, ended by `\.`.
type heading struct {
	Format     int           `json:"jarvis_backup"`
	At         time.Time     `json:"at"`
	Migrations []string      `json:"migrations"`
	Tables     []copiedTable `json:"tables"`
}

type copiedTable struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
}

// fields are the columns as they go in a statement.
func (t copiedTable) fields() string {
	quoted := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		quoted[i] = pgx.Identifier{c}.Sanitize()
	}
	return strings.Join(quoted, ", ")
}

func (t copiedTable) in(schema string) string { return pgx.Identifier{schema, t.Name}.Sanitize() }

const (
	backupFormat = 1
	endOfTable   = `\.` + "\n"
)

// columns are those that hold data: the generated ones follow from them.
func columns(ctx context.Context, q querier, schema, table string) ([]string, error) {
	return many(ctx, q, "columns of "+table, pgx.RowTo[string], `SELECT attname::text FROM pg_attribute
		WHERE attrelid = to_regclass($1) AND attnum > 0 AND NOT attisdropped AND attgenerated = '' ORDER BY attnum`, pgx.Identifier{schema, table}.Sanitize())
}

// Dump implements backup.Data. Everything is of the same instant, even while the agent works.
func (s *Store) Dump(ctx context.Context, w io.Writer) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		h, home := heading{Format: backupFormat}, ""
		err := tx.QueryRow(ctx, `SELECT now(), current_schema()::text, array(SELECT name FROM schema_migrations ORDER BY name)`).Scan(&h.At, &home, &h.Migrations)
		if err != nil {
			return err
		}
		for _, name := range copied {
			t := copiedTable{Name: name}
			if t.Columns, err = columns(ctx, tx, home, name); err != nil {
				return err
			}
			h.Tables = append(h.Tables, t)
		}
		line, err := json.Marshal(h)
		if err != nil {
			return err
		}
		if _, err := w.Write(append(line, '\n')); err != nil {
			return err
		}
		for _, t := range h.Tables {
			if _, err := tx.Conn().PgConn().CopyTo(ctx, w, "COPY "+t.in(home)+" ("+t.fields()+") TO STDOUT"); err != nil {
				return fmt.Errorf("copy %s: %w", t.Name, err)
			}
			if _, err := io.WriteString(w, endOfTable); err != nil {
				return err
			}
		}
		return nil
	})
}

// Restore replaces everything with what a backup has. The backup is rebuilt apart with the tables of its time, which then go
// through the migrations that came later. Only at the end, and all at once, does it replace what there was.
func (s *Store) Restore(ctx context.Context, from io.Reader, files fs.FS) error {
	err := s.restore(ctx, from, files)
	var e *pgconn.PgError
	if errors.As(err, &e) && e.Code == "55P03" { // lock_not_available
		return fmt.Errorf("%w: %w", backup.ErrBusy, err)
	}
	return err
}

func (s *Store) restore(ctx context.Context, from io.Reader, files fs.FS) error {
	r := bufio.NewReaderSize(from, 1<<16)
	line, err := r.ReadBytes('\n')
	var h heading
	if err != nil || json.Unmarshal(line, &h) != nil || h.Format == 0 {
		return backup.ErrNotOne
	}
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return err
	}
	slices.Sort(names)
	if h.Format > backupFormat || slices.ContainsFunc(h.Migrations, func(n string) bool { return !slices.Contains(names, n) }) {
		return backup.ErrNewer
	}
	return s.tx(ctx, func(tx pgx.Tx) error {
		var home string
		if err := tx.QueryRow(ctx, `SELECT current_schema()::text`).Scan(&home); err != nil {
			return err
		}
		prepare := fmt.Sprintf(`SELECT pg_advisory_xact_lock(%d); SET LOCAL lock_timeout = '15s'; CREATE SCHEMA %s; SET LOCAL search_path = %[2]s, %[3]s`,
			migrationLock, scratch, pgx.Identifier{home}.Sanitize())
		if _, err := tx.Exec(ctx, prepare, pgx.QueryExecModeSimpleProtocol); err != nil {
			return err
		}
		migrate := func(old bool) error {
			for _, name := range names {
				if slices.Contains(h.Migrations, name) != old {
					continue
				}
				body, err := fs.ReadFile(files, name)
				if err == nil {
					_, err = tx.Exec(ctx, string(body), pgx.QueryExecModeSimpleProtocol)
				}
				if err != nil {
					return fmt.Errorf("migration %s: %w", name, err)
				}
			}
			return nil
		}
		if err := migrate(true); err != nil {
			return err
		}
		for _, t := range h.Tables {
			rows := &table{r: r}
			if _, err := tx.Conn().PgConn().CopyFrom(ctx, rows, "COPY "+t.in(scratch)+" ("+t.fields()+") FROM STDIN"); rows.cut {
				return backup.ErrNotOne
			} else if err != nil {
				return fmt.Errorf("table %s of the backup: %w", t.Name, err)
			}
		}
		if rest, err := io.Copy(io.Discard, r); err != nil || rest > 0 { // the end tells whether all of it is right
			return errors.Join(backup.ErrNotOne, err)
		}
		if err := migrate(false); err != nil {
			return err
		}
		return replace(ctx, tx, home)
	})
}

// replace puts what is in the scratch schema in the place of the data.
func replace(ctx context.Context, tx pgx.Tx, home string) error {
	var old []string
	for _, name := range append([]string{"memory_embeddings"}, copied...) {
		old = append(old, copiedTable{Name: name}.in(home))
	}
	var vectors bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, old[0]).Scan(&vectors); err != nil {
		return err
	}
	if !vectors {
		old = old[1:]
	}
	if _, err := tx.Exec(ctx, "TRUNCATE "+strings.Join(old, ", ")); err != nil {
		return err
	}
	for _, name := range copied {
		t := copiedTable{Name: name}
		var err error
		if t.Columns, err = columns(ctx, tx, scratch, name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf(`INSERT INTO %s (%s) OVERRIDING SYSTEM VALUE SELECT %[2]s FROM %[3]s`, t.in(home), t.fields(), t.in(scratch))); err != nil {
			return fmt.Errorf("replace %s: %w", name, err)
		}
	}
	// The next numbers go on from those of the backup.
	numbered, err := many(ctx, tx, "sequences", pgx.RowTo[string], `SELECT format('SELECT setval(%L, coalesce(max(%I), 0) + 1, false) FROM %s', pg_get_serial_sequence(a.attrelid::regclass::text, a.attname), a.attname, a.attrelid::regclass)
		FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid WHERE c.relnamespace = to_regnamespace($1) AND a.attidentity <> ''`, pgx.Identifier{home}.Sanitize())
	if err != nil {
		return err
	}
	for _, next := range append(numbered, "DROP SCHEMA "+scratch+" CASCADE") {
		if _, err := tx.Exec(ctx, next); err != nil {
			return err
		}
	}
	return nil
}

// table reads one table of a backup.
type table struct {
	r    *bufio.Reader
	rest []byte
	over bool
	cut  bool // the file ended before the table
}

func (t *table) Read(p []byte) (int, error) {
	if len(t.rest) == 0 && !t.over {
		line, err := t.r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			t.cut, err = true, io.ErrUnexpectedEOF
		}
		if err != nil {
			return 0, err
		}
		t.rest, t.over = line, string(line) == endOfTable
		if t.over {
			t.rest = nil
		}
	}
	if len(t.rest) == 0 {
		return 0, io.EOF
	}
	n := copy(p, t.rest)
	t.rest = t.rest[n:]
	return n, nil
}

// Holds implements backup.Data.
func (s *Store) Holds(ctx context.Context) (backup.Contents, error) {
	return one(ctx, s.pool, "contents", pgx.RowToStructByPos[backup.Contents], `SELECT (SELECT count(*) FROM memories),
		(SELECT count(*) FROM sessions WHERE kind = 'interactive'), (SELECT count(*) FROM cards)`)
}
