package integration

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	appboard "github.com/kanbanos/platform/internal/application/board"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

// TestBoardListingReportsHiddenPendingCards drives the REST listing and the
// board snapshot over PostgreSQL.
func TestBoardListingReportsHiddenPendingCards(t *testing.T) {
	ctx, store := requireDatabase(t)
	boardID, ids := fixtureBoard(t, ctx, store, 6)
	// 0..3 pending (0 high priority, 3 cancelled and archived), 4 accepted,
	// 5 declined.
	mustExec(ctx, t, store, `UPDATE tasks SET triage_state='pending', priority='low' WHERE id = ANY($1::uuid[])`, ids[:4])
	mustExec(ctx, t, store, `UPDATE tasks SET priority='high' WHERE id=$1`, ids[0])
	mustExec(ctx, t, store, `UPDATE tasks SET archived_at=now(), cancelled_at=now() WHERE id=$1`, ids[3])
	mustExec(ctx, t, store, `UPDATE tasks SET triage_state='declined' WHERE id=$1`, ids[5])

	// A pending card of another tenant that carries the same board id must
	// never be counted.
	otherTenant, otherWorkspace, foreign := id.NewID(), id.NewID(), id.NewID()
	t.Cleanup(func() {
		mustExec(ctx, t, store, `DELETE FROM tasks WHERE id=$1`, foreign)
		mustExec(ctx, t, store, `DELETE FROM workspaces WHERE id=$1`, otherWorkspace)
		mustExec(ctx, t, store, `DELETE FROM tenants WHERE id=$1`, otherTenant)
	})
	mustExec(ctx, t, store, `INSERT INTO tenants (id, name, slug) VALUES ($1, 'hidden triage', $2)`, otherTenant, "hidden-"+otherTenant)
	mustExec(ctx, t, store, `INSERT INTO workspaces (id, tenant_id, slug, name) VALUES ($1, $2, 'hidden', 'Hidden')`, otherWorkspace, otherTenant)
	mustExec(ctx, t, store, `INSERT INTO tasks
		(id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id, triage_state)
		VALUES ($1,$2,$3,1,'task','Foreign','software_dev',1,'backlog','test',$4,'pending')`,
		foreign, otherTenant, otherWorkspace, boardID)

	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	tasks := apptask.NewService(postgres.NewTaskRepo(store), nil, nil, policies, postgres.NewOutboxPublisher(store), store, nil)
	h := httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{
		Logger: quietLogger(), Tasks: tasks,
		Boards: appboard.NewService(postgres.NewBoardRepo(store), tasks, nil, policies),
	}).Handler()
	tok := seededToken(t)

	for _, tc := range []struct {
		name, query string
		wantItems   int
		wantHidden  int64
	}{
		{"default", "", 1, 3},
		{"narrowed by a filter", "&priority=high", 0, 1},
		{"narrowed by a query", "&q=" + url.QueryEscape("priority = low"), 0, 2},
		{"cancelled archived cards are not counted", "&include_cancelled_archived=true", 1, 3},
		{"beyond the last page", "&offset=50", 0, 3},
		{"explicit pending", "&triage_state=pending", 3, 0},
		{"explicit board states plus pending", "&triage_state=accepted&triage_state=assigned&triage_state=pending", 4, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := get(t, h, "/api/v1/tasks?board_id="+boardID+tc.query, tok)
			var out struct {
				Data []json.RawMessage `json:"data"`
				Meta struct {
					Hidden int64 `json:"hidden_pending_triage"`
				} `json:"meta"`
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body)
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if len(out.Data) != tc.wantItems || out.Meta.Hidden != tc.wantHidden {
				t.Errorf("items = %d hidden = %d, want %d and %d", len(out.Data), out.Meta.Hidden, tc.wantItems, tc.wantHidden)
			}
		})
	}

	rec := get(t, h, "/api/v1/boards/"+boardID+"/snapshot?include_cancelled=true", tok)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"hidden_pending_triage":3`) {
		t.Errorf("snapshot = %d %s, want hidden_pending_triage 3", rec.Code, rec.Body)
	}
}

// TestHiddenPendingCountUsesBoardTriageIndex sizes a tenant with 20 boards of
// 2,500 cards, 10% pending, and checks the plans
// of the count as the plain listing and the board snapshot (which also names
// the workspace) issue it.
func TestHiddenPendingCountUsesBoardTriageIndex(t *testing.T) {
	ctx, store := requireDatabase(t)
	boardID, _ := fixtureBoard(t, ctx, store, 0)
	const count = 50000
	// tasks.board_id is a foreign key, so the 19 neighbour boards are real rows.
	const marker = "hidden-triage-explain"
	mustExec(ctx, t, store, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by)
		SELECT b.id, $1::uuid, $2::uuid, $3 || '-' || b.id, 'Neighbour', 'software_dev', $3
		FROM (SELECT gen_random_uuid() AS id FROM generate_series(1, 19)) b`,
		seedTenantID, seedWorkspaceID, marker)
	t.Cleanup(func() {
		mustExec(ctx, t, store, `DELETE FROM tasks WHERE creator_id=$1`, marker)
		mustExec(ctx, t, store, `DELETE FROM board_definitions WHERE created_by=$1`, marker)
	})
	mustExec(ctx, t, store, `
		WITH bumped AS (
			INSERT INTO workspace_sequences (workspace_id, next_number) VALUES ($1::uuid, $2 + 1)
			ON CONFLICT (workspace_id) DO UPDATE SET next_number = workspace_sequences.next_number + $2
			RETURNING next_number - $2 AS start
		), boards AS (
			SELECT array_agg(id) AS ids FROM board_definitions WHERE id = $4::uuid OR created_by = $5
		)
		INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id, triage_state)
		SELECT gen_random_uuid(), $3::uuid, $1::uuid, bumped.start + g - 1, 'task', 'Hidden triage ' || g,
		       'software_dev', 1, 'backlog', $5, boards.ids[1 + g % 20],
		       CASE WHEN (g / 20) % 10 = 0 THEN 'pending' ELSE 'accepted' END
		FROM bumped, boards, generate_series(1, $2::int) g`,
		seedWorkspaceID, count, seedTenantID, boardID, marker)
	mustExec(ctx, t, store, `VACUUM ANALYZE tasks`)

	conn, err := pgx.Connect(ctx, databaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	for _, tc := range []struct {
		name, where string
		args        []any
	}{
		{"listing", `tenant_id=$1 AND archived_at IS NULL AND board_id=$2 AND triage_state = ANY($3)`,
			[]any{seedTenantID, boardID, []string{"pending"}}},
		{"snapshot", `tenant_id=$1 AND archived_at IS NULL AND workspace_id=$2 AND board_id=$3 AND triage_state = ANY($4)`,
			[]any{seedTenantID, seedWorkspaceID, boardID, []string{"pending"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := conn.Query(ctx, `EXPLAIN (ANALYZE, BUFFERS) SELECT count(*) FROM tasks WHERE `+tc.where, tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				t.Fatal(err)
			}
			plan := strings.Join(lines, "\n")
			t.Logf("plan:\n%s", plan)
			if !strings.Contains(plan, "tasks_board_triage_idx") {
				t.Errorf("plan does not use tasks_board_triage_idx:\n%s", plan)
			}
		})
	}
}
