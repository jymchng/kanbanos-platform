// Command migrate applies SQL migrations in order, tracking versions in
// schema_migrations. It embeds no external migration library: migrations
// are plain SQL files, applied transactionally.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

// migration is one version's SQL pair.
type migration struct {
	version int64
	up      string
	down    string
}

// addMigration records one migration file. A second file for the same version
// and direction is an error: silently overwriting would skip one forever
// because schema_migrations tracks only the number.
func addMigration(byVersion map[int64]*migration, version int64, kind, content string) error {
	m, ok := byVersion[version]
	if !ok {
		m = &migration{version: version}
		byVersion[version] = m
	}
	if kind == "down" {
		if m.down != "" {
			return fmt.Errorf("duplicate down migration for version %d", version)
		}
		m.down = content
		return nil
	}
	if m.up != "" {
		return fmt.Errorf("duplicate up migration for version %d", version)
	}
	m.up = content
	return nil
}

// resolveDirection lets a positional up/down override the -dir flag.
func resolveDirection(flagValue string, args []string) (string, error) {
	direction := flagValue
	if len(args) > 1 {
		return "", fmt.Errorf("expected at most one direction argument, got %d", len(args))
	}
	if len(args) == 1 {
		direction = args[0]
	}
	// The flag default is "up"; anything else must be a real direction or the
	// loop would silently treat it as up.
	switch direction {
	case "up", "down", "status":
		return direction, nil
	default:
		return "", fmt.Errorf("unknown direction %q (want up, down or status)", direction)
	}
}

// checkNamed refuses to revert a migration in a database that nobody named:
// the default address may be a database in use.
func checkNamed(direction string, named bool) error {
	if direction == "down" && !named {
		return errors.New("down can lose data: name the database with -database or DATABASE_URL")
	}
	return nil
}

func main() {
	database := flag.String("database", envOr("DATABASE_URL", "postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable"), "database URL")
	dir := flag.String("migrations", envOr("MIGRATIONS_DIR", "./migrations"), "migrations directory")
	dirFlag := flag.String("dir", "up", "up|down|status; also accepted as the only argument")
	dryRun := flag.Bool("dry-run", false, "report what would change without applying it")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	ctx := context.Background()

	// Before anything touches the database.
	named := os.Getenv("DATABASE_URL") != ""
	flag.Visit(func(f *flag.Flag) { named = named || f.Name == "database" })
	direction, err := resolveDirection(*dirFlag, flag.Args())
	if err == nil {
		err = checkNamed(direction, named)
	}
	if err != nil {
		logger.Error("nothing was changed", "error", err)
		os.Exit(2)
	}

	conn, err := pgx.Connect(ctx, *database)
	if err != nil {
		logger.Error("connect failed", "error", err)
		os.Exit(1)
	}
	defer conn.Close(ctx)

	if _, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    BIGINT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`); err != nil {
		logger.Error("init schema_migrations failed", "error", err)
		os.Exit(1)
	}

	files, err := os.ReadDir(*dir)
	if err != nil {
		logger.Error("read migrations dir failed", "error", err)
		os.Exit(1)
	}
	byVersion := map[int64]*migration{}
	for _, f := range files {
		name := f.Name()
		if !strings.HasSuffix(name, ".sql") || strings.Contains(name, ".down.") && !strings.Contains(name, ".up.") {
			if !strings.HasSuffix(name, ".sql") {
				continue
			}
		}
		var version int64
		var kind string
		if n, err := fmt.Sscanf(name, "%d", &version); err != nil || n != 1 {
			continue
		}
		if strings.Contains(name, ".down.") {
			kind = "down"
		} else {
			kind = "up"
		}
		content, err := os.ReadFile(*dir + "/" + name)
		if err != nil {
			logger.Error("read migration failed", "file", name, "error", err)
			os.Exit(1)
		}
		if err := addMigration(byVersion, version, kind, string(content)); err != nil {
			logger.Error("duplicate migration", "file", name, "error", err)
			os.Exit(1)
		}
	}

	var versions []int64
	for v := range byVersion {
		versions = append(versions, v)
	}
	sort.Slice(versions, func(i, j int) bool { return versions[i] < versions[j] })

	applied := map[int64]bool{}
	rows, err := conn.Query(ctx, `SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		logger.Error("list applied failed", "error", err)
		os.Exit(1)
	}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			logger.Error("scan applied failed", "error", err)
			os.Exit(1)
		}
		applied[v] = true
	}
	rows.Close()

	report := func(message string) {
		logger.Info(message, "applied", len(applied), "last", lastApplied(applied))
	}
	switch direction {
	case "up":
		todo := pendingVersions(versions, applied)
		if len(todo) == 0 {
			report("migrations up to date")
			return
		}
		for _, v := range todo {
			m := byVersion[v]
			if m.up == "" {
				continue
			}
			if *dryRun {
				logger.Info("would apply migration", "version", v)
				continue
			}
			logger.Info("applying migration", "version", v)
			tx, err := conn.Begin(ctx)
			if err != nil {
				logger.Error("begin failed", "error", err)
				os.Exit(1)
			}
			if _, err := tx.Exec(ctx, m.up); err != nil {
				_ = tx.Rollback(ctx)
				logger.Error("migration failed", "version", v, "error", err)
				os.Exit(1)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, v); err != nil {
				_ = tx.Rollback(ctx)
				logger.Error("record version failed", "error", err)
				os.Exit(1)
			}
			if err := tx.Commit(ctx); err != nil {
				logger.Error("commit failed", "error", err)
				os.Exit(1)
			}
			applied[v] = true
		}
		if *dryRun {
			logger.Info("dry run complete", "pending", len(todo))
			return
		}
		report("migrations up to date")
	case "down":
		// Revert the most recent applied migration, and no older one instead.
		last := lastApplied(applied)
		if last == 0 {
			logger.Info("nothing to revert")
			return
		}
		m := byVersion[last]
		if m == nil {
			logger.Error("the last applied migration is not in this directory, use the release that has it", "version", last)
			os.Exit(1)
		}
		if m.down == "" {
			logger.Error("no down migration", "version", last)
			os.Exit(1)
		}
		if *dryRun {
			logger.Info("would revert migration", "version", last)
			return
		}
		logger.Info("reverting migration", "version", last)
		tx, err := conn.Begin(ctx)
		if err != nil {
			logger.Error("begin failed", "error", err)
			os.Exit(1)
		}
		if _, err := tx.Exec(ctx, m.down); err != nil {
			_ = tx.Rollback(ctx)
			logger.Error("revert failed", "error", err)
			os.Exit(1)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM schema_migrations WHERE version=$1`, last); err != nil {
			_ = tx.Rollback(ctx)
			logger.Error("delete version failed", "error", err)
			os.Exit(1)
		}
		if err := tx.Commit(ctx); err != nil {
			logger.Error("commit failed", "error", err)
			os.Exit(1)
		}
		delete(applied, last)
		report("migration reverted")
	case "status":
		for _, v := range versions {
			state := "pending"
			if applied[v] {
				state = "applied"
			}
			logger.Info("migration", "version", v, "state", state)
		}
		logger.Info("migration status", "applied", len(applied), "pending", len(pendingVersions(versions, applied)))
	default:
		logger.Error("dir must be up, down or status")
		os.Exit(1)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// pendingVersions returns the migration versions not yet applied, in order.
func pendingVersions(versions []int64, applied map[int64]bool) []int64 {
	out := []int64{}
	for _, version := range versions {
		if !applied[version] {
			out = append(out, version)
		}
	}
	return out
}

// lastApplied returns the highest applied version, 0 if there is none.
func lastApplied(applied map[int64]bool) int64 {
	var last int64
	for version := range applied {
		last = max(last, version)
	}
	return last
}
