package integration

import (
	"context"
	"fmt"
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
	policySvc := apppolicy.NewService(postgres.NewPolicyRepo(store))
	return httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{
		Logger: quietLogger(), Store: store,
		Boards:     appboard.NewService(postgres.NewBoardRepo(store), nil, nil, policySvc),
		Activity:   appactivity.NewService(postgres.NewActivityRepo(store)),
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

	counter.reset()
	rec := get(t, h, fmt.Sprintf("/api/v1/boards/%s/activity?limit=20", boardID), seededToken(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("activity status = %d: %s", rec.Code, rec.Body)
	}
	statements := counter.snapshot()

	const budget = 6 // board definition + memberships + rules + roles + activity COUNT + activity page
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
		{"activity COUNT", "COALESCE(sum(e.n + c.n + h.n)", 1},
		{"activity page", "WITH feed AS", 1},
	} {
		if got := countStatements(statements, want.marker); got != want.count {
			t.Errorf("%s statements = %d, want %d", want.name, got, want.count)
		}
	}
}

// BenchmarkBoardActivityFeed measures the repository hot path against a
// fixture board with its own tasks, not the demo seed. It needs the
// integration database, like the tests above.
func BenchmarkBoardActivityFeed(b *testing.B) {
	if os.Getenv("KANBANOS_INTEGRATION") != "1" {
		b.Skip("set KANBANOS_INTEGRATION=1 (plus a migrated Postgres) to run this benchmark")
	}
	ctx := context.Background()
	store, err := postgres.New(ctx, databaseURL())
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
		if _, _, err := repo.BoardFeed(ctx, seedTenantID, boardID, page); err != nil {
			b.Fatal(err)
		}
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
