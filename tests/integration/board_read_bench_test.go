package integration

import (
	"context"
	"os"
	"testing"
	"time"

	appboard "github.com/kanbanos/platform/internal/application/board"
	apptask "github.com/kanbanos/platform/internal/application/task"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

const (
	boardReadSeedTasks = 500
	boardReadPage      = 50
	boardReadComments  = 50
	boardReadEdges     = 250
)

// boardReadBaseline is the allowed query count per read path. It is the
// measured count (documented in docs/development/board-read-benchmarks.md)
// with no headroom on purpose: an extra statement per request is a regression.
var boardReadBaseline = map[string]int{
	"snapshot":     6,
	"list":         2,
	"cursor":       2,
	"activity":     2,
	"dependencies": 1,
	"comments":     1,
	"identities":   2,
}

type allowBoardEnforcer struct{}

func (allowBoardEnforcer) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: true}
}

type boardReadFixture struct {
	boardID      string
	taskIDs      []string
	commentTask  string
	tasks        *postgres.TaskRepo
	activity     *postgres.ActivityRepo
	identities   *postgres.IdentityRepo
	boardService *appboard.Service
	paths        []boardReadPath
}

type boardReadPath struct {
	name string
	run  func(context.Context) error
}

func boardExec(tb testing.TB, ctx context.Context, store *postgres.Store, sql string, args ...any) {
	tb.Helper()
	if _, err := store.Exec(ctx, sql, args...); err != nil {
		tb.Fatalf("seed board read fixture: %v", err)
	}
}

type boardReadMeasurement struct {
	name    string
	queries int
	elapsed time.Duration
}

// seedBoardReadFixture creates one large board with cards, comments,
// dependencies, workflow instances and activity events. It returns the
// repositories and read operations exercised by both the benchmark and the
// query-budget guard.
func seedBoardReadFixture(tb testing.TB, ctx context.Context, store *postgres.Store) *boardReadFixture {
	tb.Helper()
	boardID, taskIDs := fixtureBoard(tb, ctx, store, boardReadSeedTasks)
	commentTask := taskIDs[0]

	boardExec(tb, ctx, store, `
		INSERT INTO task_comments (id, tenant_id, task_id, author_id, author_type, body)
		SELECT gen_random_uuid(), $1, $2, $3, 'human', 'comment ' || g
		FROM generate_series(1, $4) g`,
		seedTenantID, commentTask, seedHumanID, boardReadComments)
	boardExec(tb, ctx, store, `
		INSERT INTO task_relationships (id, tenant_id, from_task_id, to_task_id, type_key, created_by, created_at)
		SELECT gen_random_uuid(), $1, a, b, 'blocks', $2, now()
		FROM unnest($3::uuid[], $4::uuid[]) AS x(a, b)`,
		seedTenantID, seedHumanID, taskIDs[:boardReadEdges], taskIDs[1:boardReadEdges+1])
	boardExec(tb, ctx, store, `
		INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state, entered_at)
		SELECT gen_random_uuid(), $1, 'software_dev', 1, t, 'backlog', now()
		FROM unnest($2::uuid[]) t
		ON CONFLICT (task_id) DO NOTHING`,
		seedTenantID, taskIDs)
	boardExec(tb, ctx, store, `
		INSERT INTO domain_events (id, tenant_id, type, aggregate_type, aggregate_id, occurred_at, published_at)
		SELECT gen_random_uuid(), $1, 'task.updated', 'task', t, now() - (g || ' seconds')::interval, now()
		FROM unnest($2::uuid[]) WITH ORDINALITY AS u(t, g)`,
		seedTenantID, taskIDs)
	boardExec(tb, ctx, store, `UPDATE tasks SET assignee_ids = jsonb_build_array($2::text) WHERE id = ANY($1::uuid[])`,
		taskIDs, seedHumanID)
	boardExec(tb, ctx, store, `ANALYZE tasks; ANALYZE task_relationships; ANALYZE task_comments; ANALYZE domain_events`)

	taskRepo := postgres.NewTaskRepo(store)
	taskService := apptask.NewService(taskRepo, nil, nil, allowBoardEnforcer{}, nil, nil, nil)
	fixture := &boardReadFixture{
		boardID:     boardID,
		taskIDs:     taskIDs,
		commentTask: commentTask,
		tasks:       taskRepo,
		activity:    postgres.NewActivityRepo(store),
		identities:  postgres.NewIdentityRepo(store),
		boardService: appboard.NewService(
			postgres.NewBoardRepo(store), taskService, nil, allowBoardEnforcer{},
		),
	}
	board := &boardID
	fixture.paths = []boardReadPath{
		{"snapshot", func(ctx context.Context) error {
			_, err := fixture.boardService.Snapshot(ctx, seedTenantID, appboard.SnapshotOptions{BoardID: boardID, Limit: 1000})
			return err
		}},
		{"list", func(ctx context.Context) error {
			_, _, err := fixture.tasks.List(ctx, seedTenantID, dtask.Filter{BoardID: board}, pagination.PageRequest{Limit: boardReadPage})
			return err
		}},
		{"cursor", func(ctx context.Context) error {
			_, _, err := fixture.tasks.ListCursor(ctx, seedTenantID, dtask.Filter{
				BoardID: board,
				Sort:    dtask.ListSort{Field: dtask.SortNumber, Order: dtask.SortDescending},
			}, pagination.NumberCursorRequest{Limit: boardReadPage})
			return err
		}},
		{"activity", func(ctx context.Context) error {
			_, _, err := fixture.activity.BoardFeed(ctx, seedTenantID, boardID, dpolicy.ReadScope{All: true}, pagination.PageRequest{Limit: 20}, false)
			return err
		}},
		{"dependencies", func(ctx context.Context) error {
			_, err := fixture.tasks.ListBoardDependencies(ctx, seedTenantID, boardID, nil)
			return err
		}},
		{"comments", func(ctx context.Context) error {
			_, err := fixture.tasks.ListComments(ctx, seedTenantID, commentTask)
			return err
		}},
		{"identities", func(ctx context.Context) error {
			_, _, err := fixture.identities.ListIdentities(ctx, seedTenantID, nil, "", pagination.PageRequest{Limit: 50})
			return err
		}},
	}
	return fixture
}

func measureBoardRead(tb testing.TB, counter *statementCounter, path boardReadPath, ctx context.Context) boardReadMeasurement {
	tb.Helper()
	counter.reset()
	start := time.Now()
	if err := path.run(ctx); err != nil {
		tb.Fatalf("%s: %v", path.name, err)
	}
	elapsed := time.Since(start)
	queries := len(counter.snapshot())
	tb.Logf("%s: %d queries in %s", path.name, queries, elapsed.Round(time.Microsecond))
	return boardReadMeasurement{name: path.name, queries: queries, elapsed: elapsed}
}

// TestBoardReadPathQueryBudget fails when a board read path issues more
// statements than its recorded baseline.
func TestBoardReadPathQueryBudget(t *testing.T) {
	counter := &statementCounter{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(counter))
	fixture := seedBoardReadFixture(t, ctx, store)
	for _, path := range fixture.paths {
		measurement := measureBoardRead(t, counter, path, ctx)
		if limit := boardReadBaseline[measurement.name]; measurement.queries > limit {
			t.Errorf("%s used %d queries, baseline is %d", measurement.name, measurement.queries, limit)
		}
	}
}

// BenchmarkBoardReadPaths times every board read path on the same large board
// and reports the statement count alongside ns/op.
func BenchmarkBoardReadPaths(b *testing.B) {
	if os.Getenv("KANBANOS_INTEGRATION") != "1" {
		b.Skip("set KANBANOS_INTEGRATION=1 (plus a migrated Postgres) to run this benchmark")
	}
	ctx := context.Background()
	counter := &statementCounter{}
	store, err := postgres.New(ctx, databaseURL(b), postgres.WithQueryTracer(counter))
	if err != nil {
		b.Fatalf("connect: %v", err)
	}
	b.Cleanup(store.Close)
	fixture := seedBoardReadFixture(b, ctx, store)
	for _, path := range fixture.paths {
		path := path
		b.Run(path.name, func(b *testing.B) {
			for b.Loop() {
				measurement := measureBoardRead(b, counter, path, ctx)
				b.ReportMetric(float64(measurement.queries), "queries/op")
			}
		})
	}
}

func (allowBoardEnforcer) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}
