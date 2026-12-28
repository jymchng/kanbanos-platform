package integration

import (
	"context"
	"fmt"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	appactivity "github.com/kanbanos/platform/internal/application/activity"
	appboard "github.com/kanbanos/platform/internal/application/board"
	appidentity "github.com/kanbanos/platform/internal/application/identity"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

// statementCounter is a pgx.QueryTracer that records every statement the
// process sends, so a request's query budget can be asserted.
type statementCounter struct {
	mu         sync.Mutex
	statements []string
}

func (c *statementCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.statements = append(c.statements, data.SQL)
	return ctx
}

func (c *statementCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (c *statementCounter) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.statements = nil
}

func (c *statementCounter) snapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.statements...)
}

func countStatements(statements []string, marker string) int {
	n := 0
	for _, sql := range statements {
		if strings.Contains(sql, marker) {
			n++
		}
	}
	return n
}

func budgetServer(t *testing.T, store *postgres.Store) http.Handler {
	t.Helper()
	policySvc := apppolicy.NewService(postgres.NewPolicyRepo(store), apppolicy.WithReadLimits(limitedTenants{})) // from memory, as in the server
	return httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{
		Logger: quietLogger(), Store: store,
		Boards:     appboard.NewService(postgres.NewBoardRepo(store), nil, nil, policySvc),
		Activity:   appactivity.NewService(postgres.NewActivityRepo(store), policytest.AllowAll{}),
		Identities: appidentity.NewService(postgres.NewIdentityRepo(store), policySvc),
	}).Handler()
}

func seededToken(t *testing.T) string {
	t.Helper()
	tok, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: seedHumanID, authx.ClaimTenant: seedTenantID, authx.ClaimType: "human",
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func get(t *testing.T, h http.Handler, path, tok string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestBoardActivityQueryBudget locks in the cost of the board activity feed:
// one board lookup, one load each of memberships/rules/roles (the request
// memo), and exactly one COUNT plus one page query. A second policy query or
// a duplicated activity COUNT pushes it over the budget.
func TestBoardActivityQueryBudget(t *testing.T) {
	counter := &statementCounter{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(counter))
	h := budgetServer(t, store)

	boardID, taskIDs := fixtureBoard(t, ctx, store, 3)
	for _, taskID := range taskIDs {
		mustExec(ctx, t, store, `INSERT INTO domain_events (id, tenant_id, type, aggregate_type, aggregate_id, occurred_at, published_at)
			VALUES ($1,$2,'task.updated','task',$3,now(),now())`, id.NewID(), seedTenantID, taskID)
	}

	run := func(path string, budget, wantCount int) {
		t.Helper()
		counter.reset()
		rec := get(t, h, path, seededToken(t))
		if rec.Code != http.StatusOK {
			t.Fatalf("activity status = %d: %s", rec.Code, rec.Body)
		}
		statements := counter.snapshot()
		if len(statements) > budget {
			t.Errorf("%d statements for one activity request, budget %d:\n%s",
				len(statements), budget, strings.Join(statements, "\n---\n"))
		}
		for _, want := range []struct {
			name   string
			marker string
			count  int
		}{
			{"policy memberships", "FROM memberships", 1},
			{"policy rules", "FROM policy_rules", 1},
			{"policy roles", "FROM roles", 1},
			{"activity COUNT", "COALESCE(sum(e.n + c.n + h.n)", wantCount},
			{"activity page", "feed AS (", 1},
		} {
			if got := countStatements(statements, want.marker); got != want.count {
				t.Errorf("%s statements = %d, want %d", want.name, got, want.count)
			}
		}
	}

	// Default: no COUNT over the merged feed (board definition + policy memo + page).
	run(fmt.Sprintf("/api/v1/boards/%s/activity?limit=20", boardID), 5, 0)
	// count=exact keeps the precise total, one COUNT plus one page.
	run(fmt.Sprintf("/api/v1/boards/%s/activity?limit=20&count=exact", boardID), 6, 1)
}

// BenchmarkBoardActivityFeed measures the repository hot path against a
// fixture board with its own tasks, not the demo seed. It needs the
// integration database, like the tests above.
func BenchmarkBoardActivityFeed(b *testing.B) {
	if os.Getenv("KANBANOS_INTEGRATION") != "1" {
		b.Skip("set KANBANOS_INTEGRATION=1 (plus a migrated Postgres) to run this benchmark")
	}
	ctx := context.Background()
	store, err := postgres.New(ctx, databaseURL(b))
	if err != nil {
		b.Fatalf("connect: %v", err)
	}
	b.Cleanup(store.Close)
	boardID, taskIDs := fixtureBoard(b, ctx, store, 50)
	for _, taskID := range taskIDs {
		if _, err := store.Exec(ctx, `INSERT INTO domain_events (id, tenant_id, type, aggregate_type, aggregate_id, occurred_at, published_at)
			VALUES ($1,$2,'task.updated','task',$3,now(),now())`, id.NewID(), seedTenantID, taskID); err != nil {
			b.Fatalf("seed activity: %v", err)
		}
	}
	repo := postgres.NewActivityRepo(store)
	page := pagination.PageRequest{Limit: 20}
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := repo.BoardFeed(ctx, seedTenantID, boardID, dpolicy.ReadScope{All: true}, page, true); err != nil {
			b.Fatal(err)
		}
	}
}

// createTaskListFixture creates an isolated board with n backlog tasks and
// removes both again when the test finishes. The approximate-count tests must
// not depend on the demo seed, which current main no longer ships cards for.
func createTaskListFixture(tb testing.TB, ctx context.Context, store *postgres.Store, n int) string {
	tb.Helper()
	board := id.NewID()
	if _, err := store.Exec(ctx, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by)
		VALUES ($1::uuid,$2::uuid,$3::uuid,$4,'Count fixture','software_dev','test')`,
		board, seedTenantID, seedWorkspaceID, "count-"+board); err != nil {
		tb.Fatalf("create fixture board: %v", err)
	}
	tb.Cleanup(func() {
		clean := context.Background()
		if _, err := store.Exec(clean, `DELETE FROM tasks WHERE board_id=$1::uuid`, board); err != nil {
			tb.Errorf("clean fixture tasks: %v", err)
		}
		if _, err := store.Exec(clean, `DELETE FROM board_definitions WHERE id=$1::uuid`, board); err != nil {
			tb.Errorf("clean fixture board: %v", err)
		}
	})
	for i := 0; i < n; i++ {
		if _, err := store.Exec(ctx, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id)
			SELECT $1::uuid,$2::uuid,$3::uuid, COALESCE(max(number),0)+1, 'task', 'Count fixture card', 'software_dev', 1, 'backlog', 'test', $4::uuid
			FROM tasks WHERE workspace_id=$3::uuid`,
			id.NewID(), seedTenantID, seedWorkspaceID, board); err != nil {
			tb.Fatalf("create fixture task: %v", err)
		}
	}
	return board
}

// TestTaskListApproximateCount checks the board listing optimization end to
// end: an unfiltered board page issues no COUNT(*), still reports a correct
// total, and a narrowing filter keeps the exact count.
func TestTaskListApproximateCount(t *testing.T) {
	counter := &statementCounter{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(counter))
	repo := postgres.NewTaskRepo(store)
	boardID := createTaskListFixture(t, ctx, store, 3)
	board := &boardID

	// Short page at the start: the whole result fits, so the total is exact.
	counter.reset()
	_, total, err := repo.List(ctx, seedTenantID, dtask.Filter{BoardID: board, ApproximateTotal: true}, pagination.PageRequest{Limit: 100})
	if err != nil {
		t.Fatalf("list short page: %v", err)
	}
	if total != 3 {
		t.Errorf("short page total = %d, want 3", total)
	}
	if n := countStatements(counter.snapshot(), "count(*) FROM tasks"); n != 0 {
		t.Errorf("short page issued %d COUNT(*) statements, want 0", n)
	}

	// Short page after a non-zero offset: still exact, offset + rows.
	counter.reset()
	_, total, err = repo.List(ctx, seedTenantID, dtask.Filter{BoardID: board, ApproximateTotal: true}, pagination.PageRequest{Limit: 100, Offset: 1})
	if err != nil {
		t.Fatalf("list offset page: %v", err)
	}
	if total != 3 {
		t.Errorf("offset page total = %d, want 3", total)
	}
	if n := countStatements(counter.snapshot(), "count(*) FROM tasks"); n != 0 {
		t.Errorf("offset page issued %d COUNT(*) statements, want 0", n)
	}

	// Offset past the end: an empty page only proves total <= offset, so it
	// must fall back to a real count instead of reporting the offset.
	counter.reset()
	_, total, err = repo.List(ctx, seedTenantID, dtask.Filter{BoardID: board, ApproximateTotal: true}, pagination.PageRequest{Limit: 50, Offset: 100})
	if err != nil {
		t.Fatalf("list page past the end: %v", err)
	}
	if total != 3 {
		t.Errorf("page past the end total = %d, want 3", total)
	}
	if n := countStatements(counter.snapshot(), "count(*) FROM tasks"); n != 1 {
		t.Errorf("page past the end issued %d COUNT(*) statements, want 1", n)
	}

	// Full page: falls back to the planner estimate, still no COUNT(*).
	counter.reset()
	_, total, err = repo.List(ctx, seedTenantID, dtask.Filter{BoardID: board, ApproximateTotal: true}, pagination.PageRequest{Limit: 1})
	if err != nil {
		t.Fatalf("list full page: %v", err)
	}
	statements := counter.snapshot()
	if n := countStatements(statements, "count(*)"); n != 0 {
		t.Errorf("full page issued %d COUNT(*) statements, want 0:\n%s", n, strings.Join(statements, "\n---\n"))
	}
	if n := countStatements(statements, "EXPLAIN"); n != 1 {
		t.Errorf("full page issued %d EXPLAIN statements, want 1", n)
	}
	if total < 1 {
		t.Errorf("total = %d, want at least the page", total)
	}

	// Narrowing filters keep the exact count.
	counter.reset()
	_, total, err = repo.List(ctx, seedTenantID, dtask.Filter{BoardID: board, StateKeys: []string{"backlog"}, ApproximateTotal: true}, pagination.PageRequest{Limit: 1})
	if err != nil {
		t.Fatalf("list filtered page: %v", err)
	}
	if total != 3 {
		t.Errorf("filtered page total = %d, want 3", total)
	}
	if n := countStatements(counter.snapshot(), "count(*) FROM tasks"); n != 1 {
		t.Errorf("filtered page issued %d COUNT(*) statements, want 1", n)
	}
}

// BenchmarkTaskListCountStrategies compares the exact COUNT(*) path with the
// approximate board path on an isolated board of 10000 cards:
//
//	KANBANOS_INTEGRATION=1 go test ./tests/integration -bench TaskList -run '^$'
func BenchmarkTaskListCountStrategies(b *testing.B) {
	if os.Getenv("KANBANOS_INTEGRATION") != "1" {
		b.Skip("set KANBANOS_INTEGRATION=1 (plus a migrated Postgres) to run this benchmark")
	}
	ctx := context.Background()
	store, err := postgres.New(ctx, databaseURL(b))
	if err != nil {
		b.Fatalf("connect: %v", err)
	}
	b.Cleanup(store.Close)
	repo := postgres.NewTaskRepo(store)
	boardID := createTaskListFixture(b, ctx, store, 10000)
	board := &boardID
	page := pagination.PageRequest{Limit: 50}
	for _, tc := range []struct {
		name string
		f    dtask.Filter
	}{
		{"exact", dtask.Filter{BoardID: board}},
		{"approximate", dtask.Filter{BoardID: board, ApproximateTotal: true}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := repo.List(ctx, seedTenantID, tc.f, page); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestAuthorizedRequestQueryBudget(t *testing.T) {
	// The auth middleware path: a request resolves the identity once and
	// lists its memberships once.
	counter := &statementCounter{}
	_, store := requireDatabase(t, postgres.WithQueryTracer(counter))
	h := budgetServer(t, store)

	counter.reset()
	rec := get(t, h, "/api/v1/me", seededToken(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("me status = %d: %s", rec.Code, rec.Body)
	}
	statements := counter.snapshot()
	const budget = 2 // memberships + identity
	if len(statements) > budget {
		t.Errorf("%d statements for one /me request, budget %d:\n%s",
			len(statements), budget, strings.Join(statements, "\n---\n"))
	}
}
