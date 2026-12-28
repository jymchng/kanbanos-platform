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
	seedNodeID      = "d0000000-0000-4000-8000-000000000003"
	seedComponentID = "ffffffff-0000-4000-8000-000000000001" // created by seedDataset
)

const (
	// minCards keeps every state, filter and search term of the benchmark
	// populated.
	minCards = 2000
	// eventsPerCard is the length of each card's seeded history.
	eventsPerCard = 5
	// seedChunk bounds the cards whose events are written by one statement, so
	// PostgreSQL can recycle its write-ahead log while a large dataset loads.
	seedChunk = 20000
)

// shape is how the cards are spread: every step-th card is on the measured
// board, the others are dealt evenly to the remaining boards.
type shape struct {
	name   string
	cards  int // default; KANBANOS_PERF_CARDS overrides it
	boards int
	step   int
}

var shapes = []shape{
	{name: "default", cards: 10000, boards: 10, step: 10},
	{name: "large", cards: 200000, boards: 200, step: 4},
}

type dataset struct {
	boardID     string   // the board the read paths hit; holds cards/step cards
	cards       []string // some cards of that board
	movable     []string // its cards in "implementation", free to go to "blocked" and back
	fingerprint string   // md5 over the seeded card content
	size        string   // pg_size_pretty of the whole database
}

// numberedCards gives every card number g its board (0 is the measured one) and
// its position k on that board. $1 = step, $2 = boards.
const numberedCards = `(
	SELECT g, CASE WHEN g % $1::int = 0 THEN 0 ELSE 1 + (g - g / $1::int - 1) % ($2::int - 1) END AS board,
		CASE WHEN g % $1::int = 0 THEN g / $1::int ELSE (g - g / $1::int - 1) / ($2::int - 1) END AS k,
		timestamptz '2026-01-05 09:00:00+00' + g * interval '1 minute' AS ts
	FROM generate_series($3::int, $4::int) g)`

// seedDataset fills a freshly migrated database with n cards and their
// history. Every value, ids and timestamps included, is a function of the card
// number, so the same shape and n always give the same rows.
//
// Within a board the k-th card picks its state from k%20, priority from k%7,
// tag from k%3 and assignee from k%11. The moduli are pairwise coprime, so
// the attributes are independent of each other.
func seedDataset(ctx context.Context, tb testing.TB, conn *pgx.Conn, sh shape, n int) dataset {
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
		WHERE id = $1`, seedBoardID, sh.boards)
	exec(`
		INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, description, workflow_key, workflow_version,
			state_key, priority, assignee_ids, creator_id, board_id, attributes, tags, created_at, updated_at,
			due_date, node_id, resolution, resolved_at)
		SELECT md5('perf-card-' || g)::uuid, $5, $6, g,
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
			CASE WHEN k % 11 < 3 THEN jsonb_build_array($7::text) WHEN k % 11 < 6 THEN jsonb_build_array($8::text) ELSE '[]' END,
			$7, md5('perf-board-' || board)::uuid,
			jsonb_build_object('acceptance_criteria', 'Case ' || g || ' passes'),
			jsonb_build_array((ARRAY['backend','frontend','ops'])[1 + k % 3]),
			ts, ts,
			CASE WHEN k % 4 = 0 THEN ts + interval '30 days' END,
			CASE WHEN k % 13 = 0 THEN $9::uuid END,
			CASE WHEN k % 20 >= 17 THEN 'completed' END, CASE WHEN k % 20 >= 17 THEN ts + interval '1 day' END
		FROM `+numberedCards+` s`,
		sh.step, sh.boards, 1, n, seedTenantID, seedWorkspaceID, seedHumanID, seedHuman2ID, seedNodeID)
	exec(`UPDATE workspace_sequences SET next_number = $2::int + 1 WHERE workspace_id = $1`, seedWorkspaceID, n)
	exec(`
		INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state, entered_at)
		SELECT md5('perf-instance-' || number)::uuid, tenant_id, workflow_key, workflow_version, id, state_key, created_at FROM tasks`)
	// Without statistics, the foreign key checks of the next inserts read far
	// more than the one card they need.
	exec(`ANALYZE tasks`)
	// A fifth of the cards block the next card on their board. Both ends stay
	// in the backlog, so no card used for transitions is ever blocked.
	exec(`
		INSERT INTO task_relationships (id, tenant_id, from_task_id, to_task_id, type_key, created_by, created_at)
		SELECT md5('perf-rel-' || g)::uuid, $5, md5('perf-card-' || g)::uuid, md5('perf-card-' || next)::uuid, 'blocks', $6, ts
		FROM (SELECT *, lead(g) OVER (PARTITION BY board ORDER BY k) AS next FROM `+numberedCards+` c) s
		WHERE k % 20 < 4 AND next IS NOT NULL`, sh.step, sh.boards, 1, n, seedTenantID, seedHumanID)
	exec(`
		INSERT INTO components (id, tenant_id, workspace_id, key, name) VALUES ($1, $2, $3, 'perf', 'Perf')`,
		seedComponentID, seedTenantID, seedWorkspaceID)
	exec(`INSERT INTO task_components (task_id, component_id) SELECT id, $1 FROM tasks WHERE number % 19 = 0`, seedComponentID)
	exec(`
		INSERT INTO task_votes (tenant_id, task_id, identity_id, created_at)
		SELECT tenant_id, id, $1, created_at FROM tasks WHERE number % 23 = 0`, seedHumanID)
	exec(`
		INSERT INTO task_comments (id, tenant_id, task_id, author_id, body, created_at, updated_at)
		SELECT md5('perf-comment-' || number)::uuid, tenant_id, id, $1, 'Checked case ' || number || ', see the steps above.', created_at, created_at
		FROM tasks WHERE number % 2 = 0 ORDER BY number`, seedHumanID)
	exec(`
		INSERT INTO workflow_transition_history (id, tenant_id, task_id, workflow_key, workflow_version, from_state, to_state, actor_type, actor_id, at)
		SELECT md5('perf-history-' || number)::uuid, tenant_id, id, workflow_key, workflow_version, 'backlog', 'ready', 'human', $1, created_at + interval '12 hours'
		FROM tasks ORDER BY number`, seedHumanID)
	exec(`
		INSERT INTO audit_events (id, tenant_id, actor_type, actor_id, action, resource_type, resource_id, before, after, at)
		SELECT md5('perf-audit-' || number)::uuid, tenant_id, 'human', $1, 'create', 'task', id::text, '{}', '{}', created_at
		FROM tasks ORDER BY number`, seedHumanID)
	// One person's inbox: a tenth of the cards, a fifth of it unread.
	exec(`
		INSERT INTO notifications (id, tenant_id, recipient_id, type, title, body, resource_type, resource_id, read, created_at)
		SELECT md5('perf-notification-' || number)::uuid, tenant_id, $1,
			(ARRAY['task.assigned','comment.created','comment.mentioned','task.due_date_approaching'])[1 + number / 10 % 4],
			title, 'Notification about this card', 'task', id::text, number / 10 % 5 > 0, created_at
		FROM tasks WHERE number % 10 = 0 ORDER BY number`, seedHumanID)
	// The outbox keeps every event ever published. Rows lie on disk in the
	// order in which they happened, as they would after months of use.
	for from := 1; from <= n; from += seedChunk {
		exec(`
			INSERT INTO domain_events (id, tenant_id, type, aggregate_type, aggregate_id, actor_type, actor_id, payload, occurred_at, published_at)
			SELECT md5('perf-event-' || g || '-' || e)::uuid, $5,
				CASE e WHEN 0 THEN 'task.created' WHEN 1 THEN 'task.assigned' WHEN 2 THEN 'task.transitioned' WHEN 3 THEN 'task.updated'
					ELSE CASE WHEN k % 20 >= 17 THEN 'task.completed' ELSE 'comment.created' END END,
				'task', md5('perf-card-' || g)::uuid::text, 'human', $6,
				CASE e WHEN 0 THEN jsonb_build_object('title', 'Case ' || g, 'type_key', 'task', 'state_key', 'backlog', 'triage_state', 'accepted')
					WHEN 1 THEN jsonb_build_object('assignee_ids', jsonb_build_array($6::text))
					WHEN 2 THEN jsonb_build_object('from_state', 'backlog', 'to_state', 'ready', 'transition_key', 'ready')
					WHEN 3 THEN jsonb_build_object('version', 2, 'changed_fields', jsonb_build_array('description'))
					ELSE CASE WHEN k % 20 >= 17 THEN jsonb_build_object('state_key', 'completed') ELSE jsonb_build_object('comment_id', md5('perf-comment-' || g)::uuid) END END,
				ts + e * interval '6 hours', ts + e * interval '6 hours'
			FROM `+numberedCards+` s, generate_series(0, $7::int - 1) e
			ORDER BY ts + e * interval '6 hours', g`,
			sh.step, sh.boards, from, min(from+seedChunk-1, n), seedTenantID, seedHumanID, eventsPerCard)
	}
	// Settle GIN pending lists and planner statistics before measuring.
	// Autovacuum would add its own reads to buffers/op and change plans during
	// the run. This database is thrown away.
	exec(`DO $$ DECLARE t regclass; BEGIN
		FOR t IN SELECT c.oid FROM pg_class c WHERE c.relkind = 'r' AND c.relnamespace = 'public'::regnamespace LOOP
			EXECUTE format('ALTER TABLE %s SET (autovacuum_enabled = false)', t);
		END LOOP; END $$`)
	exec(`VACUUM ANALYZE`)

	var d dataset
	if err := conn.QueryRow(ctx, `
		SELECT md5('perf-board-0')::uuid::text,
			(array_agg(id::text ORDER BY number) FILTER (WHERE board_id = md5('perf-board-0')::uuid))[1:2000],
			array_agg(id::text ORDER BY number) FILTER (WHERE state_key = 'implementation' AND board_id = md5('perf-board-0')::uuid),
			md5(string_agg(concat_ws('|', id, number, type_key, title, description, state_key, priority, assignee_ids, board_id, attributes, tags), E'\n' ORDER BY number)),
			pg_size_pretty(pg_database_size(current_database()))
		FROM tasks`).Scan(&d.boardID, &d.cards, &d.movable, &d.fingerprint, &d.size); err != nil {
		tb.Fatalf("read back dataset: %v", err)
	}
	return d
}
