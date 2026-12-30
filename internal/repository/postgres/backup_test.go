package postgres_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"

	"github.com/gustavoz65/jarvis-agent/internal/backup"
	"github.com/gustavoz65/jarvis-agent/internal/repository/postgres"
	"github.com/gustavoz65/jarvis-agent/internal/testdb"
	"github.com/gustavoz65/jarvis-agent/migrations"
)

const (
	owner   = "11111111-1111-1111-1111-111111111111"
	content = `-- One row or more in the tables whose data is hard to copy.
		INSERT INTO users (id, name, preferences) VALUES ('` + owner + `', E'Ana \\ "Lú"\nde Tal', '{"place":"São Paulo \\\\ SP"}');
		INSERT INTO sessions (id, user_id, kind, title, system_prompt, tools, permissions, attended) VALUES
			('22222222-2222-2222-2222-222222222222', '` + owner + `', 'interactive', E'\\.', E'\\.\n\\.', '{"fs.read","a, \"b\""}', '{}', true);
		INSERT INTO runs (id, session_id, user_id, parent_run_id, status, max_iterations, token_budget)
			SELECT id::uuid, '22222222-2222-2222-2222-222222222222', '` + owner + `', parent::uuid, 'succeeded', 5, 100 FROM (VALUES
			('44444444-4444-4444-4444-444444444442', '44444444-4444-4444-4444-444444444441'), ('44444444-4444-4444-4444-444444444441', NULL)) v (id, parent);
		INSERT INTO memories (id, user_id, kind, content, origin) VALUES ('33333333-3333-3333-3333-333333333333', '` + owner + `', 'fact', E'Prefere café\tsem açúcar\\N', 'user_stated');
		INSERT INTO schedules (id, user_id, name, prompt, spec, timezone) VALUES ('55555555-5555-5555-5555-555555555555', '` + owner + `', 'news', 'Read the news', '0 8 * * *', 'America/Cuiaba');
		INSERT INTO tasks (id, user_id, kind, title, payload, max_attempts, schedule_id, run_id) VALUES
			('66666666-6666-6666-6666-666666666666', '` + owner + `', 'prompt', 'news', '{"a":1.50}', 3, '55555555-5555-5555-5555-555555555555', '44444444-4444-4444-4444-444444444442');
		INSERT INTO cards (user_id, number, title, status, assignee, task_id) VALUES ('` + owner + `', 1, 'one', 'done', 'agent', '66666666-6666-6666-6666-666666666666'), ('` + owner + `', 2, 'two', 'todo', 'user', NULL);
		INSERT INTO card_links VALUES ('` + owner + `', 1, 2);
		INSERT INTO logins (user_id, name, origin, username, has_code, secret) VALUES ('` + owner + `', 'bank', 'https://x', 'ana', false, '\x00ff5c2e0a');
		INSERT INTO audit_log (user_id, actor, action) SELECT '` + owner + `', 'agent', 'tried ' || n FROM generate_series(1, 300) n;`
)

// fingerprint sums up every table, so that two databases can be compared.
func fingerprint(t *testing.T, s *postgres.Store) string {
	t.Helper()
	rows, err := s.Pool().Query(t.Context(), `SELECT c.relname::text FROM pg_class c WHERE c.relnamespace = current_schema()::regnamespace AND c.relkind = 'r'
		AND c.relname NOT IN ('schema_migrations', 'memory_embeddings') ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, name := range names {
		var n int
		var sum string
		if err := s.Pool().QueryRow(t.Context(), fmt.Sprintf(`SELECT count(*), coalesce(md5(string_agg(t::text, '' ORDER BY t::text)), '') FROM %s t`, name)).Scan(&n, &sum); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s %d %s\n", name, n, sum)
	}
	return b.String()
}

func fill(t *testing.T, s *postgres.Store, sql string) {
	t.Helper()
	if _, err := s.Pool().Exec(t.Context(), sql, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatal(err)
	}
}

func TestBackup(t *testing.T) {
	ctx := t.Context()
	from := testdb.New(t)
	fill(t, from, content)
	want := fingerprint(t, from)
	var file bytes.Buffer
	if err := from.Dump(ctx, &file); err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(file.String(), "\n")
	for line := range strings.Lines(want) { // a table that a migration adds must be in the backup too
		if name, _, _ := strings.Cut(line, " "); !strings.Contains(head, `"name":"`+name+`"`) {
			t.Errorf("the backup leaves %s out", name)
		}
	}

	to := testdb.New(t)
	fill(t, to, `INSERT INTO users (id, name) VALUES ('99999999-9999-9999-9999-999999999999', 'Rui');
		INSERT INTO memories (id, user_id, kind, content, origin) VALUES ('99999999-9999-9999-9999-999999999998', '99999999-9999-9999-9999-999999999999', 'fact', 'chá', 'user_stated')`)
	before := fingerprint(t, to)

	// What cannot be restored whole changes nothing.
	for name, c := range map[string]struct {
		text string
		want error
	}{
		"cut":     {file.String()[:file.Len()-9], backup.ErrNotOne},
		"longer":  {file.String() + "more", backup.ErrNotOne},
		"another": {"hello\n", backup.ErrNotOne},
		"newer":   {strings.Replace(file.String(), `"0010_connections.sql"`, `"0010_connections.sql","9999_future.sql"`, 1), backup.ErrNewer},
		"format":  {strings.Replace(file.String(), `"jarvis_backup":1`, `"jarvis_backup":2`, 1), backup.ErrNewer},
	} {
		if err := to.Restore(ctx, strings.NewReader(c.text), migrations.FS); err == nil || !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if got := fingerprint(t, to); got != before {
			t.Errorf("%s changed the data:\n%s", name, got)
		}
	}

	for range 2 { // once more over itself
		if err := to.Restore(ctx, bytes.NewReader(file.Bytes()), migrations.FS); err != nil {
			t.Fatal(err)
		}
		if got := fingerprint(t, to); got != want {
			t.Errorf("it came back different:\n%s\nnot\n%s", got, want)
		}
	}
	fill(t, to, `INSERT INTO audit_log (user_id, actor, action) VALUES ('`+owner+`', 'agent', 'after')`) // the numbers go on
	var id, scratches int
	var found string
	if err := to.Pool().QueryRow(ctx, `SELECT (SELECT max(id) FROM audit_log), (SELECT count(*) FROM pg_namespace WHERE nspname = 'jarvis_restore'),
		(SELECT content FROM memories WHERE search @@ to_tsquery('simple', 'cafe'))`).Scan(&id, &scratches, &found); err != nil || id != 301 || scratches != 0 || found != "Prefere café\tsem açúcar\\N" {
		t.Errorf("%d %d %q %v", id, scratches, found, err)
	}
	if has, err := to.Holds(ctx); err != nil || has != (backup.Contents{Memories: 1, Conversations: 1, Cards: 2}) {
		t.Errorf("%+v %v", has, err)
	}
}

// A backup of an older version goes through the migrations that came after it, with its rows.
func TestRestoreOfAnOlderVersion(t *testing.T) {
	ctx := t.Context()
	from := testdb.New(t)
	fill(t, from, content)
	var file bytes.Buffer
	if err := from.Dump(ctx, &file); err != nil {
		t.Fatal(err)
	}
	next := fstest.MapFS{"0999_later.sql": {Data: []byte("ALTER TABLE memories ADD COLUMN loud text;\nUPDATE memories SET loud = upper(content);")}}
	names, _ := fs.Glob(migrations.FS, "*.sql")
	for _, name := range names {
		body, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		next[name] = &fstest.MapFile{Data: body}
	}
	to := testdb.New(t)
	if _, err := postgres.Migrate(ctx, to.Pool(), next); err != nil {
		t.Fatal(err)
	}
	if err := to.Restore(ctx, &file, next); err != nil {
		t.Fatal(err)
	}
	var loud string
	if err := to.Pool().QueryRow(ctx, `SELECT loud FROM memories`).Scan(&loud); err != nil || !strings.HasPrefix(loud, "PREFERE CAFÉ") {
		t.Errorf("%q %v", loud, err)
	}
}
