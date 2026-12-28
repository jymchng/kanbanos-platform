package integration

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/kanbanos/platform/internal/shared/id"
)

// TestMigrateDirections runs the make targets and the binary on a database and
// three migrations of its own.
func TestMigrateDirections(t *testing.T) {
	ctx, store := requireDatabase(t)
	name := "migrate_" + strings.ReplaceAll(id.NewID(), "-", "")
	mustExec(ctx, t, store, `CREATE DATABASE `+name)
	t.Cleanup(func() { mustExec(context.Background(), t, store, `DROP DATABASE `+name+` WITH (FORCE)`) })
	target, err := url.Parse(databaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	target.Path = "/" + name
	dir := t.TempDir()
	for file, sql := range map[string]string{
		"000001_a.up.sql": "CREATE TABLE a ()", "000001_a.down.sql": "DROP TABLE a",
		"000002_b.up.sql": "CREATE TABLE b ()", "000002_b.down.sql": "DROP TABLE b",
		"000003_c.up.sql": "CREATE TABLE c ()", "000003_c.down.sql": "DROP TABLE c",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(sql), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	conn, err := pgx.Connect(ctx, target.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	run := func(command string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, command, args...)
		cmd.Dir = filepath.Join("..", "..")
		cmd.Env = append(withGoPath(os.Environ()), "DATABASE_URL="+target.String(), "MIGRATIONS_DIR="+dir)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	expect := func(when, want string) {
		t.Helper()
		var got string
		if err := conn.QueryRow(ctx, `SELECT concat_ws(' ', (SELECT string_agg(relname, '' ORDER BY relname) FROM pg_class
			WHERE relnamespace = 'public'::regnamespace AND relname IN ('a', 'b', 'c')),
			(SELECT string_agg(version::text, '' ORDER BY version) FROM schema_migrations))`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: tables and versions = %q, want %q", when, got, want)
		}
	}
	makeArgs := func(goal string) []string { return []string{goal, "DATABASE_URL=" + target.String()} }

	// A wrong direction does not even create the bookkeeping table.
	if out, err := run("go", "run", "./cmd/migrate", "sideways"); err == nil || !strings.Contains(out, `unknown direction \"sideways\"`) {
		t.Errorf("unknown direction: %v\n%s", err, out)
	}
	var tables int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_class WHERE relnamespace = 'public'::regnamespace`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("an unknown direction left %d relations, %v", tables, err)
	}
	for _, step := range []struct{ target, want, says string }{
		{"migrate", "abc 123", "applied=3 last=3"},
		{"migrate-down", "ab 12", "applied=2 last=2"},
		{"migrate-down", "a 1", "applied=1 last=1"},
		{"migrate", "abc 123", "applied=3 last=3"},
	} {
		out, err := run("make", makeArgs(step.target)...)
		if err != nil || !strings.Contains(out, step.says) {
			t.Errorf("make %s: %v, want %q in\n%s", step.target, err, step.says, out)
		}
		expect("make "+step.target, step.want)
	}
	// An older release must not revert its own last migration instead.
	for _, file := range []string{"000003_c.up.sql", "000003_c.down.sql"} {
		if err := os.Remove(filepath.Join(dir, file)); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := run("make", makeArgs("migrate-down")...); err == nil || !strings.Contains(out, "version=3") {
		t.Errorf("a migration without a file: %v\n%s", err, out)
	}
	expect("a migration without a file", "abc 123")
}
