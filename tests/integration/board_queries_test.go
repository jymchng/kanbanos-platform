package integration

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// feedFixture fills a board with entries of every feed source at the given
// minutes before `newest`, one card per call, and returns the expected feed
// ids. Several entries share a timestamp, so the id tiebreak matters.
func feedFixture(ctx context.Context, t *testing.T, store *postgres.Store, boardID, taskID string, newest time.Time, events bool) []feedRow {
	t.Helper()
	var want []feedRow
	at := func(minute int) time.Time { return newest.Add(-time.Duration(minute) * time.Minute) }
	for i := range 6 {
		comment, transition := id.NewID(), id.NewID()
		mustExec(ctx, t, store, `
			INSERT INTO task_comments (id, tenant_id, task_id, author_id, body, created_at, resolved_at) VALUES ($1,$2,$3,'u1','c',$4,$5)`,
			comment, seedTenantID, taskID, at(i*3+2), at(i*3))
		mustExec(ctx, t, store, `
			INSERT INTO workflow_transition_history (id, tenant_id, task_id, workflow_key, workflow_version, from_state, to_state, actor_type, actor_id, at)
			VALUES ($1,$2,$3,'software_dev',1,'a','b','human','u1',$4)`, transition, seedTenantID, taskID, at(i*2))
		want = append(want, feedRow{at(i*3 + 2), comment + ":created"}, feedRow{at(i * 3), comment + ":resolved"}, feedRow{at(i * 2), transition})
		if events {
			event := feedEvent(ctx, t, store, taskID, "task.updated", at(i))
			// The comment row is the feed's entry; its event is not repeated.
			feedEvent(ctx, t, store, taskID, "comment.created", at(i))
			want = append(want, feedRow{at(i), event})
		}
	}
	presence := id.NewID()
	mustExec(ctx, t, store, `
		INSERT INTO agent_presence_events (id, tenant_id, agent_id, status, board_ids, at) VALUES ($1,$2,$3,'busy',jsonb_build_array($4::text),$5)`,
		presence, seedTenantID, seedAgentID, boardID, at(1))
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM agent_presence_events WHERE id=$1::uuid`, presence)
	})
	return append(want, feedRow{at(1), presence})
}

type feedRow struct {
	at time.Time
	id string
}

func feedEvent(ctx context.Context, t *testing.T, store *postgres.Store, taskID, eventType string, at time.Time) string {
	t.Helper()
	eventID := id.NewID()
	mustExec(ctx, t, store, `
		INSERT INTO domain_events (id, tenant_id, type, aggregate_type, aggregate_id, occurred_at, published_at) VALUES ($1,$2,$3,'task',$4,$5,$5)`,
		eventID, seedTenantID, eventType, taskID, at)
	return eventID
}

// TestBoardFeedPagesAreSlicesOfTheWholeFeed checks that reading only the rows
// above the page's time floor never changes a page. It covers the three ways
// the floor is found: from the tenant's newest events, from the board's own
// cards when other boards fill that window, and not at all.
func TestBoardFeedPagesAreSlicesOfTheWholeFeed(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewActivityRepo(store)
	now := time.Now().UTC().Truncate(time.Second)

	check := func(t *testing.T, boardID string, want []feedRow) {
		t.Helper()
		// Newest first, ties by id descending (the feed's own order).
		slices.SortFunc(want, func(a, b feedRow) int {
			if c := b.at.Compare(a.at); c != 0 {
				return c
			}
			return strings.Compare(b.id, a.id)
		})
		for _, page := range []pagination.PageRequest{
			{Limit: 1}, {Limit: 3}, {Limit: 7, Offset: 3}, {Limit: 10, Offset: 10}, {Limit: 20, Offset: len(want) - 5}, {Limit: 200}, {Limit: 5, Offset: len(want)},
		} {
			entries, _, err := repo.BoardFeed(ctx, seedTenantID, boardID, dpolicy.ReadScope{All: true}, page, true)
			if err != nil {
				t.Fatalf("feed: %v", err)
			}
			got := []string{}
			for _, e := range entries {
				got = append(got, e.ID)
			}
			expected := []string{}
			for _, row := range want[min(page.Offset, len(want)):min(page.Offset+page.Limit, len(want))] {
				expected = append(expected, row.id)
			}
			if !slices.Equal(got, expected) {
				t.Errorf("limit %d offset %d:\n got %v\nwant %v", page.Limit, page.Offset, got, expected)
			}
		}
	}

	for _, tc := range []struct {
		name   string
		newest time.Time
		events bool
		crowd  bool
	}{
		{"busy board", now, true, false},
		{"quiet board behind a busy one", now.AddDate(0, 0, -30), true, true},
		{"board without task events", now, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boardID, tasks := fixtureBoard(t, ctx, store, 4)
			// Rows of another board at the same times are on no page.
			otherBoard, neighbours := fixtureBoard(t, ctx, store, 1)
			feedFixture(ctx, t, store, otherBoard, neighbours[0], tc.newest, tc.events)
			var want []feedRow
			for i, taskID := range tasks[:3] {
				// The second card repeats the first one's timestamps.
				want = append(want, feedFixture(ctx, t, store, boardID, taskID, tc.newest.Add(-time.Duration(i/2)*time.Hour), tc.events)...)
			}
			if tc.crowd {
				_, other := fixtureBoard(t, ctx, store, 1)
				mustExec(ctx, t, store, `
					INSERT INTO domain_events (id, tenant_id, type, aggregate_type, aggregate_id, occurred_at, published_at)
					SELECT gen_random_uuid(), $1::uuid, 'task.updated', 'task', $2::text, now() - g * interval '1 second', now() FROM generate_series(1, 2500) g`,
					seedTenantID, other[0])
			}
			check(t, boardID, want)
		})
	}
}

// TestBoardFeedReadsThroughIndexes explains the page query the repository
// sends: every source is an index scan bounded by the floor.
func TestBoardFeedReadsThroughIndexes(t *testing.T) {
	recorder := &sqlRecorder{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(recorder))
	boardID, tasks := fixtureBoard(t, ctx, store, 3)
	feedFixture(ctx, t, store, boardID, tasks[0], time.Now(), true)
	crowdEvents(ctx, t, store)
	// Without rows of many other cards, looking up by card is no better than by time.
	_, others := fixtureBoard(t, ctx, store, 200)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM task_comments WHERE task_id = ANY($1::uuid[])`, others)
		_, _ = store.Exec(context.Background(), `DELETE FROM workflow_transition_history WHERE task_id = ANY($1::uuid[])`, others)
	})
	mustExec(ctx, t, store, `
		INSERT INTO task_comments (id, tenant_id, task_id, author_id, body, created_at, resolved_at)
		SELECT gen_random_uuid(), $1, card, 'u1', 'c', now(), now() FROM unnest($2::uuid[]) card, generate_series(1, 25)`, seedTenantID, others)
	mustExec(ctx, t, store, `
		INSERT INTO workflow_transition_history (id, tenant_id, task_id, workflow_key, workflow_version, from_state, to_state, actor_type, actor_id, at)
		SELECT gen_random_uuid(), $1, card, 'software_dev', 1, 'a', 'b', 'human', 'u1', now() FROM unnest($2::uuid[]) card, generate_series(1, 25)`, seedTenantID, others)
	mustExec(ctx, t, store, `ANALYZE tasks, task_comments, workflow_transition_history`)
	recorder.take()
	if _, _, err := postgres.NewActivityRepo(store).BoardFeed(ctx, seedTenantID, boardID, dpolicy.ReadScope{All: true}, pagination.PageRequest{Limit: 20}, true); err != nil {
		t.Fatal(err)
	}
	queries := recorder.take()
	if len(queries) != 1 {
		t.Fatalf("the feed page sent %d statements, want 1", len(queries))
	}
	plan := explainWithoutSeqScan(ctx, t, queries[0])
	for _, want := range []string{
		"domain_events_tenant_idx", "domain_events_aggregate_idx", "wf_history_task", "task_comments_task_idx",
		"wf_history_time_idx", "task_comments_created_idx", "task_comments_resolved_idx", "agent_presence_events_tenant_idx",
	} {
		if !strings.Contains(plan, want) {
			t.Errorf("the feed does not use %s", want)
		}
	}
	// Index conditions, not filters: a filter would still read every row.
	conditions := indexConditions(plan)
	for _, bound := range []string{"(occurred_at >= ", "(created_at >= ", "(at >= "} {
		if !strings.Contains(conditions, bound) {
			t.Errorf("no index condition has the floor %q", bound)
		}
	}
	if strings.Contains(plan, "Seq Scan") {
		t.Error("the feed scans a table")
	}
	if t.Failed() {
		t.Logf("plan:\n%s", plan)
	}
}

// TestBoardDependenciesStayOnTheBoard checks rows, order and plan of the
// snapshot's dependency query.
func TestBoardDependenciesStayOnTheBoard(t *testing.T) {
	recorder := &sqlRecorder{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(recorder))
	boardID, tasks := fixtureBoard(t, ctx, store, 4)
	_, other := fixtureBoard(t, ctx, store, 2)
	at := time.Now().UTC().Truncate(time.Second)
	var want []string
	link := func(from, to, kind string, age int) string {
		relID := id.NewID()
		mustExec(ctx, t, store, `
			INSERT INTO task_relationships (id, tenant_id, from_task_id, to_task_id, type_key, created_by, created_at) VALUES ($1,$2,$3,$4,$5,'u1',$6)`,
			relID, seedTenantID, from, to, kind, at.Add(-time.Duration(age)*time.Minute))
		return relID
	}
	oldest := link(tasks[2], tasks[0], "relates_to", 3)
	tied := []string{link(tasks[0], tasks[1], "blocks", 1), link(tasks[1], tasks[0], "depends_on", 1), link(tasks[0], tasks[1], "relates_to", 1)}
	slices.Sort(tied)
	want = append(append(want, oldest), tied...)
	link(tasks[0], other[0], "blocks", 2)
	link(other[0], tasks[0], "blocks", 2)
	link(other[0], other[1], "blocks", 2)
	mustExec(ctx, t, store, `UPDATE tasks SET archived_at=now() WHERE id=$1::uuid`, tasks[2])

	recorder.take()
	rels, err := postgres.NewTaskRepo(store).ListBoardDependencies(ctx, seedTenantID, boardID, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, rel := range rels {
		got = append(got, rel.ID)
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if rels, err := postgres.NewTaskRepo(store).ListBoardDependencies(ctx, id.NewID(), boardID, nil); err != nil || len(rels) != 0 {
		t.Errorf("another tenant reads %d edges, %v", len(rels), err)
	}

	queries := recorder.take()

	// A truncated snapshot asks for the edges among its own cards alone.
	rels, err = postgres.NewTaskRepo(store).ListBoardDependencies(ctx, seedTenantID, boardID, tasks[:2])
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	for _, rel := range rels {
		got = append(got, rel.ID)
	}
	if !slices.Equal(got, tied) {
		t.Errorf("among two cards: got %v, want %v", got, tied)
	}

	plan := explainWithoutSeqScan(ctx, t, queries[0])
	if !strings.Contains(indexConditions(plan), "(from_task_id = ANY ") || strings.Contains(plan, "Seq Scan") {
		t.Errorf("the edges are not looked up by the board's cards; plan:\n%s", plan)
	}
}

func indexConditions(plan string) string {
	var out []string
	for line := range strings.Lines(plan) {
		if strings.Contains(line, "Index Cond:") {
			out = append(out, line)
		}
	}
	return strings.Join(out, "")
}
