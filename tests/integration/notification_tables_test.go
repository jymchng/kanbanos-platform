package integration

import (
	"os"
	"strings"
	"testing"

	"github.com/kanbanos/platform/internal/shared/id"
)

// TestMigrationRestoresNotificationTables runs migration 64 where the tables are
// missing, in a schema of its own, and again where they exist. The result has to
// equal what migration 7 creates.
func TestMigrationRestoresNotificationTables(t *testing.T) {
	ctx, store := requireDatabase(t)
	migration, err := os.ReadFile("../../migrations/000064_restore_notification_tables.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	schema := "restore_" + strings.ReplaceAll(id.NewID(), "-", "")
	t.Cleanup(func() { mustExec(ctx, t, store, `DROP SCHEMA IF EXISTS `+schema+` CASCADE`) })
	mustExec(ctx, t, store, `CREATE SCHEMA `+schema+`; SET LOCAL search_path=`+schema+`;`+string(migration)+string(migration))

	const shape = `SELECT string_agg(line, E'\n' ORDER BY line) FROM (
		SELECT table_name || '.' || column_name || ' ' || data_type || ' ' || is_nullable || ' ' || COALESCE(column_default, '') AS line
		FROM information_schema.columns WHERE table_schema=$1 AND table_name IN ('notification_preferences','notification_mutes')
		UNION ALL SELECT replace(indexdef, $1 || '.', '') FROM pg_indexes
		WHERE schemaname=$1 AND tablename IN ('notification_preferences','notification_mutes')) lines`
	got, want := scalar[string](ctx, t, store, shape, schema), scalar[string](ctx, t, store, shape, "public")
	if got != want {
		t.Errorf("restored tables:\n%s\nwant:\n%s", got, want)
	}
}
