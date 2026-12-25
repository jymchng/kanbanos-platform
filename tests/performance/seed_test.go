package performance

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Rows created by migrations/000002_seed_demo.up.sql that the dataset hangs off.
const (
	seedTenantID    = "a0000000-0000-4000-8000-000000000001"
	seedWorkspaceID = "b0000000-0000-4000-8000-000000000001"
	seedHumanID     = "a1000000-0000-4000-8000-000000000001" // alice, tenant admin
	seedHuman2ID    = "a1000000-0000-4000-8000-000000000002" // bob
	seedBoardID     = "e0000000-0000-4000-8000-000000000001" // template for the seeded boards
)

const (
	seedBoards = 10
	// minCards gives each board 200 cards, a full board snapshot, and keeps
	// every state, filter and search term of the benchmark populated.
	minCards = 2000
)

type dataset struct {
	boardID     string   // the board the read paths hit; holds cards/seedBoards cards
	movable     []string // cards in "implementation", free to go to "blocked" and back
	fingerprint string   // md5 over the seeded card content
	size        string   // pg_size_pretty of the whole database
}

// seedDataset fills a freshly migrated database with n cards spread over
// seedBoards boards. Every value, ids and timestamps included, is a function
// of the card number, so the same n always gives the same rows.
//
// Within a board the k-th card picks its state from k%20, priority from k%7,
// tag from k%3 and assignee from k%11. The moduli are pairwise coprime, so
// the attributes are independent of each other.
func seedDataset(ctx context.Context, tb testing.TB, conn *pgx.Conn, n int) dataset {
	tb.Helper()
	exec := func(sql string, args ...any) {
		tb.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			tb.Fatalf("seed: %v\n%s", err, sql)
		}
	}
	exec(`
		INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, description, icon, color, type_key,
			workflow_key, task_types, columns, swimlanes, wip, default_view, allowed_views, card_fields, created_by, created_at, updated_at)
		SELECT md5('perf-board-' || g)::uuid, tenant_id, workspace_id, 'perf-' || g, 'Perf board ' || g, description, icon, color, type_key,
			workflow_key, task_types, columns, swimlanes, wip, default_view, allowed_views, card_fields, created_by, created_at, updated_at
		FROM board_definitions, generate_series(0, $2::int - 1) g
		WHERE id = $1`, seedBoardID, seedBoards)
	exec(`
		INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, description, workflow_key, workflow_version,
			state_key, priority, assignee_ids, creator_id, board_id, attributes, tags, created_at, updated_at)
		SELECT md5('perf-card-' || g)::uuid, $1, $2, g,
			(ARRAY['task','bug','feature'])[1 + k % 3],
			(ARRAY['Add','Fix','Refactor','Document','Investigate','Remove','Speed up'])[1 + k % 7] || ' ' ||
			(ARRAY['login','billing','webhook','calendar','export','importer','dashboard','scheduler','notification','permission','attachment'])[1 + k % 11] ||
			' handling, case ' || g,
			repeat('Steps, expected result and context for this card. ', 1 + k % 8),
			'software_dev', 1,
			(ARRAY['backlog','backlog','backlog','backlog','backlog','backlog','backlog','backlog',
				'ready','ready','ready','implementation','implementation','implementation',
				'review','review','testing','completed','completed','completed'])[1 + k % 20],
			(ARRAY['critical','high','high','medium','medium','low','low'])[1 + k % 7],
			CASE WHEN k % 11 < 3 THEN jsonb_build_array($3::text) WHEN k % 11 < 6 THEN jsonb_build_array($4::text) ELSE '[]' END,
			$3, md5('perf-board-' || g % $5::int)::uuid,
			jsonb_build_object('acceptance_criteria', 'Case ' || g || ' passes'),
			jsonb_build_array((ARRAY['backend','frontend','ops'])[1 + k % 3]),
			ts, ts
		FROM (SELECT g, g / $5::int AS k, timestamptz '2026-01-05 09:00:00+00' + g * interval '1 minute' AS ts
			FROM generate_series(1, $6::int) g) s`,
		seedTenantID, seedWorkspaceID, seedHumanID, seedHuman2ID, seedBoards, n)
	exec(`UPDATE workspace_sequences SET next_number = $2::int + 1 WHERE workspace_id = $1`, seedWorkspaceID, n)
	exec(`
		INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state, entered_at)
		SELECT md5('perf-instance-' || number)::uuid, tenant_id, workflow_key, workflow_version, id, state_key, created_at FROM tasks`)
	// A fifth of the cards block the next card on their board. Both ends stay
	// in the backlog, so no card used for transitions is ever blocked.
	exec(`
		INSERT INTO task_relationships (id, tenant_id, from_task_id, to_task_id, type_key, created_by, created_at)
		SELECT md5('perf-rel-' || a.number)::uuid, a.tenant_id, a.id, b.id, 'blocks', $2, a.created_at
		FROM tasks a JOIN tasks b ON b.number = a.number + $1::int
		WHERE a.number / $1::int % 20 < 4`, seedBoards, seedHumanID)
	// Settle GIN pending lists and planner statistics before measuring.
	exec(`VACUUM ANALYZE`)

	var d dataset
	if err := conn.QueryRow(ctx, `
		SELECT md5('perf-board-0')::uuid::text,
			array_agg(id::text ORDER BY number) FILTER (WHERE state_key = 'implementation'),
			md5(string_agg(concat_ws('|', id, number, type_key, title, description, state_key, priority, assignee_ids, board_id, attributes, tags), E'\n' ORDER BY number)),
			pg_size_pretty(pg_database_size(current_database()))
		FROM tasks`).Scan(&d.boardID, &d.movable, &d.fingerprint, &d.size); err != nil {
		tb.Fatalf("read back dataset: %v", err)
	}
	return d
}
