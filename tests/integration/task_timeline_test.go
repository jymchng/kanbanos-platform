package integration

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// tracedQuery is one statement a repository really sent, with its outcome.
type tracedQuery struct {
	sql  string
	args []any
	err  error
}

// sqlRecorder is a pgx tracer that keeps the statements of the store it is
// installed on, so a test can EXPLAIN the production SQL instead of a copy.
type sqlRecorder struct {
	mu      sync.Mutex
	queries []tracedQuery
}

type sqlRecorderKey struct{}

func (r *sqlRecorder) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, sqlRecorderKey{}, tracedQuery{sql: data.SQL, args: data.Args})
}

func (r *sqlRecorder) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	q, _ := ctx.Value(sqlRecorderKey{}).(tracedQuery)
	q.err = data.Err
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queries = append(r.queries, q)
}

// take returns the recorded statements and forgets them.
func (r *sqlRecorder) take() []tracedQuery {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.queries
	r.queries = nil
	return out
}

var _ pgx.QueryTracer = (*sqlRecorder)(nil)

// TestTaskTimelineOnRealDatabase covers every branch of the timeline UNION,
// its filters and its pagination. The query mixes uuid and text task ids
// (domain_events.aggregate_id is text), which only a real server type-checks.
func TestTaskTimelineOnRealDatabase(t *testing.T) {
	recorder := &sqlRecorder{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(recorder))
	repo := postgres.NewTaskRepo(store)
	_, tasks := fixtureBoard(t, ctx, store, 2)
	task, other := tasks[0], tasks[1]

	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	at := func(minute int) time.Time { return base.Add(time.Duration(minute) * time.Minute) }
	event := func(taskID, aggregateType, eventType, payload string, minute int) string {
		eventID := id.NewID()
		mustExec(ctx, t, store, `
			INSERT INTO domain_events (id, tenant_id, type, aggregate_type, aggregate_id, actor_type, actor_id, payload, occurred_at, published_at)
			VALUES ($1,$2,$3,$4,$5,'human','u1',$6::jsonb,$7,$7)`,
			eventID, seedTenantID, eventType, aggregateType, taskID, payload, at(minute))
		return eventID
	}

	ids := map[string]string{}
	for _, name := range []string{"state", "comment", "reply", "link", "attachment", "decided", "pending"} {
		ids[name] = id.NewID()
	}
	mustExec(ctx, t, store, `
		INSERT INTO workflow_transition_history (id, tenant_id, task_id, workflow_key, workflow_version, from_state, to_state, transition_key, actor_type, actor_id, note, at)
		VALUES ($1,$2,$3,'software_dev',1,'backlog','ready','prepare','human','u1','go',$4)`,
		ids["state"], seedTenantID, task, at(1))
	mustExec(ctx, t, store, `
		INSERT INTO task_comments (id, tenant_id, task_id, author_id, body, created_at) VALUES ($1,$2,$3,'u1','hello',$4)`,
		ids["comment"], seedTenantID, task, at(2))
	mustExec(ctx, t, store, `
		INSERT INTO task_comments (id, tenant_id, task_id, parent_id, author_id, body, created_at) VALUES ($1,$2,$3,$4,'u2','hi',$5)`,
		ids["reply"], seedTenantID, task, ids["comment"], at(3))
	mustExec(ctx, t, store, `
		INSERT INTO task_relationships (id, tenant_id, from_task_id, to_task_id, type_key, created_by, created_at) VALUES ($1,$2,$3,$4,'blocks','u1',$5)`,
		ids["link"], seedTenantID, task, other, at(4))
	mustExec(ctx, t, store, `
		INSERT INTO task_attachments (id, tenant_id, task_id, file_name, content_type, size_bytes, storage_key, uploaded_by, created_at)
		VALUES ($1,$2,$3,'a.png','image/png',7,'','u1',$4)`,
		ids["attachment"], seedTenantID, task, at(5))
	// A decided review sits at its decision time, a pending one at its request.
	mustExec(ctx, t, store, `
		INSERT INTO task_reviews (id, tenant_id, task_id, reviewer_id, status, verdict, summary, note, requested_at, decided_at)
		VALUES ($1,$2,$3,'r1','decided','approve','looks good','',$4,$5)`,
		ids["decided"], seedTenantID, task, at(0), at(6))
	mustExec(ctx, t, store, `
		INSERT INTO task_reviews (id, tenant_id, task_id, reviewer_id, status, note, requested_at) VALUES ($1,$2,$3,'r2','pending','please',$4)`,
		ids["pending"], seedTenantID, task, at(7))
	ids["automation"] = event(task, "task", "automation.executed", `{"action":"assign"}`, 8)
	ids["assigned"] = event(task, "task", "task.assigned", `{"assignee_ids":["u1"]}`, 9)
	ids["updated"] = event(task, "task", "task.updated", `{"changed_fields":["title","assignee_ids"]}`, 10)
	// None of these belong on the timeline: another field, another aggregate
	// type, another card.
	event(task, "task", "task.updated", `{"changed_fields":["title"]}`, 11)
	event(task, "board", "task.assigned", `{}`, 12)
	event(other, "task", "task.assigned", `{}`, 13)

	newestFirst := []struct{ name, kind, title, detail string }{
		{"updated", dtask.TimelineAssignee, "Assignee changed", ""},
		{"assigned", dtask.TimelineAssignee, "Assignee changed", ""},
		{"automation", dtask.TimelineAutomation, "Automation event", "automation.executed"},
		{"pending", dtask.TimelineReview, "Review pending", "please"},
		{"decided", dtask.TimelineReview, "Review decided", "looks good"},
		{"attachment", dtask.TimelineAttachment, "Attachment a.png", "image/png"},
		{"link", dtask.TimelineLink, "blocks link", other},
		{"reply", dtask.TimelineComment, "Reply", "hi"},
		{"comment", dtask.TimelineComment, "Comment", "hello"},
		{"state", dtask.TimelineState, "backlog → ready", "go"},
	}
	names := map[string]string{}
	for name, entryID := range ids {
		names[entryID] = name
	}
	list := func(t *testing.T, tenantID string, f dtask.TimelineFilter, page pagination.PageRequest) ([]string, int64, []dtask.TimelineEntry) {
		t.Helper()
		entries, total, err := repo.Timeline(ctx, tenantID, task, f, page)
		if err != nil {
			t.Fatalf("timeline: %v", err)
		}
		got := []string{}
		for _, e := range entries {
			got = append(got, names[e.ID])
		}
		return got, total, entries
	}

	t.Run("every branch newest first", func(t *testing.T) {
		_, total, entries := list(t, seedTenantID, dtask.TimelineFilter{}, pagination.PageRequest{Limit: 50})
		if total != int64(len(newestFirst)) || len(entries) != len(newestFirst) {
			t.Fatalf("got %d entries, total %d, want %d: %+v", len(entries), total, len(newestFirst), entries)
		}
		for i, want := range newestFirst {
			e := entries[i]
			if names[e.ID] != want.name || e.Kind != want.kind || e.Title != want.title || e.Detail != want.detail {
				t.Errorf("entry %d = %s %s %q %q, want %+v", i, names[e.ID], e.Kind, e.Title, e.Detail, want)
			}
			if len(e.Meta) == 0 || e.At.IsZero() {
				t.Errorf("entry %s has no meta or time: %+v", want.name, e)
			}
		}
	})

	since, until := at(4), at(8)
	for _, tc := range []struct {
		name   string
		filter dtask.TimelineFilter
		want   []string
	}{
		{"state", dtask.TimelineFilter{Kinds: []string{dtask.TimelineState}}, []string{"state"}},
		{"assignee", dtask.TimelineFilter{Kinds: []string{dtask.TimelineAssignee}}, []string{"updated", "assigned"}},
		{"comment", dtask.TimelineFilter{Kinds: []string{dtask.TimelineComment}}, []string{"reply", "comment"}},
		{"link", dtask.TimelineFilter{Kinds: []string{dtask.TimelineLink}}, []string{"link"}},
		{"attachment", dtask.TimelineFilter{Kinds: []string{dtask.TimelineAttachment}}, []string{"attachment"}},
		{"review", dtask.TimelineFilter{Kinds: []string{dtask.TimelineReview}}, []string{"pending", "decided"}},
		{"automation", dtask.TimelineFilter{Kinds: []string{dtask.TimelineAutomation}}, []string{"automation"}},
		{"two kinds", dtask.TimelineFilter{Kinds: []string{dtask.TimelineState, dtask.TimelineLink}}, []string{"link", "state"}},
		{"since is inclusive", dtask.TimelineFilter{Since: &until}, []string{"updated", "assigned", "automation"}},
		{"until is inclusive", dtask.TimelineFilter{Until: &since}, []string{"link", "reply", "comment", "state"}},
		{"window and kind", dtask.TimelineFilter{Since: &since, Until: &until, Kinds: []string{dtask.TimelineReview}}, []string{"pending", "decided"}},
	} {
		t.Run("filter "+tc.name, func(t *testing.T) {
			got, total, _ := list(t, seedTenantID, tc.filter, pagination.PageRequest{Limit: 50})
			if !slices.Equal(got, tc.want) || total != int64(len(tc.want)) {
				t.Errorf("got %v (total %d), want %v", got, total, tc.want)
			}
		})
	}

	t.Run("pagination", func(t *testing.T) {
		var got []string
		for offset := 0; offset < len(newestFirst); offset += 4 {
			page, total, _ := list(t, seedTenantID, dtask.TimelineFilter{}, pagination.PageRequest{Limit: 4, Offset: offset})
			if total != int64(len(newestFirst)) {
				t.Errorf("offset %d: total = %d, want %d", offset, total, len(newestFirst))
			}
			got = append(got, page...)
		}
		for i, want := range newestFirst {
			if i >= len(got) || got[i] != want.name {
				t.Fatalf("pages = %v, want the unpaged order", got)
			}
		}
	})

	t.Run("other tenant sees nothing", func(t *testing.T) {
		if got, total, _ := list(t, id.NewID(), dtask.TimelineFilter{}, pagination.PageRequest{Limit: 50}); len(got) != 0 || total != 0 {
			t.Errorf("got %v (total %d), want nothing", got, total)
		}
	})

	t.Run("events come from the aggregate index", func(t *testing.T) {
		crowdEvents(ctx, t, store)
		recorder.take()
		list(t, seedTenantID, dtask.TimelineFilter{}, pagination.PageRequest{Limit: 50})
		queries := recorder.take()
		if len(queries) != 1 {
			t.Fatalf("timeline ran %d statements, want 1", len(queries))
		}
		plan := explainWithoutSeqScan(ctx, t, queries[0])
		if n := strings.Count(plan, "domain_events_aggregate_idx"); n != 2 {
			t.Errorf("%d of the 2 event branches use domain_events_aggregate_idx; plan:\n%s", n, plan)
		}
	})
}

// explainWithoutSeqScan plans a recorded statement with its own arguments.
// Sequential scans are priced out because a test table is small enough for one
// to win; an index that cannot serve the predicate still does not appear.
func explainWithoutSeqScan(ctx context.Context, t *testing.T, q tracedQuery) string {
	t.Helper()
	conn, err := pgx.Connect(ctx, databaseURL(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(ctx, `SET enable_seqscan = off`); err != nil {
		t.Fatalf("disable sequential scans: %v", err)
	}
	rows, err := conn.Query(ctx, `EXPLAIN `+q.sql, q.args...)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	return strings.Join(lines, "\n")
}

// crowdEvents adds events of other cards and refreshes the statistics. With a
// handful of events the planner may read all of the tenant's instead of using
// the aggregate index, depending on when autovacuum last ran.
func crowdEvents(ctx context.Context, t *testing.T, store *postgres.Store) {
	t.Helper()
	const marker = "event-crowd"
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM domain_events WHERE actor_id=$1`, marker)
	})
	mustExec(ctx, t, store, `
		INSERT INTO domain_events (id, tenant_id, type, aggregate_type, aggregate_id, actor_type, actor_id, payload, occurred_at, published_at)
		SELECT gen_random_uuid(), $1::uuid, 'task.updated', 'task', gen_random_uuid()::text, 'human', $2, '{}'::jsonb, now(), now()
		FROM generate_series(1, 5000)`, seedTenantID, marker)
	mustExec(ctx, t, store, `VACUUM ANALYZE domain_events`)
}
