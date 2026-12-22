package integration

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/kanbanos/platform/internal/shared/id"
)

// These tests guard migration 000027_notification_inbox_unread_type_idx: the
// unread inbox is read newest first, and type-filtered views add an equality on
// type. They need the integration database, like the other tests in this
// package.

const notificationIndexTitlePrefix = "card35-index-test-"

// TestNotificationInboxIndexExists checks the migrated index definition,
// including the partial predicate and the created_at DESC ordering column.
func TestNotificationInboxIndexExists(t *testing.T) {
	ctx, store := requireDatabase(t)
	definition := scalar[string](ctx, t, store, `
		SELECT indexdef FROM pg_indexes
		WHERE schemaname = current_schema() AND indexname = 'notifications_recipient_unread_type_idx'`)
	for _, want := range []string{
		"(tenant_id, recipient_id, type, created_at DESC)",
		"WHERE (read = false)",
	} {
		if !strings.Contains(definition, want) {
			t.Errorf("notifications_recipient_unread_type_idx definition missing %q:\n%s", want, definition)
		}
	}
}

// TestNotificationInboxQueryUsesIndexWithoutSort runs the unread inbox reads
// under EXPLAIN ANALYZE and asserts the planner walks an index in created_at
// order instead of sorting:
//   - the type-filtered unread view uses the new partial composite index, and
//   - the plain unread view keeps using the 000003 unread index.
func TestNotificationInboxQueryUsesIndexWithoutSort(t *testing.T) {
	ctx, store := requireDatabase(t)
	recipientID := id.NewID()

	// Enough rows for the planner to prefer the index over a sequential scan;
	// read rows exercise the partial predicate.
	mustExec(ctx, t, store, `
		INSERT INTO notifications (id, tenant_id, recipient_id, type, title, read, created_at)
		SELECT gen_random_uuid(), $1, $2,
		       (ARRAY['task.assigned','approval.requested','comment.mentioned','task.updated'])[1 + (g % 4)],
		       $3 || g, (g % 3 = 0), now() - (g || ' seconds')::interval
		FROM generate_series(1, 3000) g`,
		seedTenantID, recipientID, notificationIndexTitlePrefix)
	t.Cleanup(func() {
		mustExec(ctx, t, store, `DELETE FROM notifications WHERE recipient_id = $1`, recipientID)
		mustExec(ctx, t, store, `ANALYZE notifications`)
	})
	mustExec(ctx, t, store, `ANALYZE notifications`)

	explain := func(name, query string, wantIndex string, args ...any) {
		t.Helper()
		rows, err := store.Query(ctx, `EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF, SUMMARY OFF) `+query, args...)
		if err != nil {
			t.Fatalf("%s: explain: %v", name, err)
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("%s: read plan: %v", name, err)
		}
		plan := strings.Join(lines, "\n")
		if !strings.Contains(plan, "Index Scan using "+wantIndex) {
			t.Errorf("%s does not use %s:\n%s", name, wantIndex, plan)
		}
		if strings.Contains(plan, "Sort") {
			t.Errorf("%s still sorts:\n%s", name, plan)
		}
	}

	explain("type-filtered unread inbox", `
		SELECT id FROM notifications
		WHERE tenant_id = $1 AND recipient_id = $2 AND type = $3 AND read = FALSE
		ORDER BY created_at DESC LIMIT 20`,
		"notifications_recipient_unread_type_idx",
		seedTenantID, recipientID, "task.assigned")

	explain("plain unread inbox", `
		SELECT id FROM notifications
		WHERE tenant_id = $1 AND recipient_id = $2 AND read = FALSE
		ORDER BY created_at DESC LIMIT 20`,
		"notifications_recipient_unread_idx",
		seedTenantID, recipientID)
}
