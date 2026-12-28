package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	appanalytics "github.com/kanbanos/platform/internal/application/analytics"
	danalytics "github.com/kanbanos/platform/internal/domain/analytics"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
)

// TestAnalyticsEqualsReplay compares the report with a replay of every event in
// Go. That is how release 1.4 calculated it; since then the flow also follows
// cards that are cancelled, restored, reopened or reverted. The times of all
// other cards must be those of release 1.4.
func TestAnalyticsEqualsReplay(t *testing.T) {
	ctx, store := requireDatabase(t)
	tenant, cards := analyticsCards(ctx, t, store, 150)
	random := rand.New(rand.NewPCG(486, 1))
	states := []string{"backlog", "ready", "doing", "review", "done", "cancelled"}
	zones := []*time.Location{time.UTC, time.FixedZone("", 14*3600), time.FixedZone("", -11*3600), time.FixedZone("", 5*3600+1800)}
	first := time.Date(2026, 2, 20, 0, 0, 0, 0, time.UTC)

	type event struct {
		card, kind, payload string
		at                  time.Time
	}
	var events []event
	kinds := map[string]int{}
	for i, card := range cards {
		at := first.Add(time.Duration(random.IntN(40*24*60)) * time.Minute)
		strange := i%2 == 0 // may be cancelled and so on
		add := func(kind, payload string) {
			kinds[kind]++
			events = append(events, event{card, kind, payload, at.In(zones[random.IntN(len(zones))])})
		}
		if random.IntN(12) == 0 { // before its creation, as with clocks that differ
			add("task.transitioned", `{"to_state":"review"}`)
			at = at.Add(time.Second)
		}
		add("task.created", []string{`{"state_key":"backlog"}`, `{"state_key":"ready"}`, `{}`}[random.IntN(3)])
		for range random.IntN(14) {
			switch random.IntN(5) {
			case 0: // the same moment as the event before it
			case 1: // the last and the first moment of a day
				at = at.Truncate(24 * time.Hour).Add(24*time.Hour - time.Microsecond*time.Duration(random.IntN(2)))
			default:
				at = at.Add(time.Duration(random.IntN(6*24*3600)) * time.Second)
			}
			state := states[random.IntN(len(states))]
			switch random.IntN(12) {
			case 0:
				add("task.claimed", `{}`)
			case 1, 2: // as the task service writes it
				add("task.transitioned", `{"from_state":"doing","to_state":"done"}`)
				add("task.completed", `{"state_key":"done"}`)
			case 3:
				add("task.completed", []string{`{}`, `{"state_key":"` + state + `"}`}[random.IntN(2)])
			case 4, 5:
				if strange {
					add("task.reopened", `{"from_state":"cancelled","to_state":"`+state+`"}`)
				}
			case 6: // the workflow has a cancelled state, or none
				if strange {
					add("task.cancelled", []string{`{"to_state":"cancelled","archived":false}`, `{"to_state":"` + state + `","archived":true}`}[random.IntN(2)])
				}
			case 7:
				if strange {
					add([]string{"task.restored", "task.reverted"}[random.IntN(2)], `{"to_state":"`+state+`"}`)
				}
			case 8:
				add("task.transitioned", `{}`)
			case 9:
				if random.IntN(6) == 0 {
					add("task.created", `{"state_key":"`+state+`"}`)
				}
			default:
				add("task.transitioned", `{"to_state":"`+state+`"}`)
			}
		}
	}
	for _, kind := range []string{"created", "transitioned", "claimed", "completed", "reopened", "cancelled", "restored", "reverted"} {
		if kinds["task."+kind] < 10 {
			t.Fatalf("only %d events task.%s", kinds["task."+kind], kind)
		}
	}
	// Mostly in the order of time, some late; one by one and many at once.
	slices.SortStableFunc(events, func(a, b event) int { return a.at.Compare(b.at) })
	for range len(events) / 20 {
		i, j := random.IntN(len(events)), random.IntN(len(events))
		events[i], events[j] = events[j], events[i]
	}
	for len(events) > 0 {
		n := min(len(events), []int{1, 1, 1, 60}[random.IntN(4)])
		var values []string
		args := []any{tenant}
		for _, e := range events[:n] {
			values = append(values, fmt.Sprintf("($%d::uuid,$1::uuid,$%d,'task',$%d,$%d::jsonb,$%d::timestamptz)", len(args)+1, len(args)+2, len(args)+3, len(args)+4, len(args)+5))
			args = append(args, id.NewID(), e.kind, e.card, e.payload, e.at)
		}
		mustExec(ctx, t, store, `INSERT INTO domain_events (id, tenant_id, type, aggregate_type, aggregate_id, payload, occurred_at) VALUES `+strings.Join(values, ","), args...)
		events = events[n:]
	}

	completed, unchanged := 0, 0
	compare := func(ctx context.Context, when string, followAll bool) {
		t.Helper()
		for _, days := range [][2]int{{0, 120}, {0, 0}, {10, 10}, {10, 25}, {30, 60}, {59, 90}, {-30, -10}, {200, 230}} {
			from, to := first.AddDate(0, 0, days[0]), first.AddDate(0, 0, days[1]+1).Add(-time.Nanosecond)
			events := replayEvents(ctx, t, store, tenant, to)
			want := replayReport(events, from, to, followAll)
			got, err := appanalytics.NewService(postgres.NewAnalyticsRepo(store), analyticsAllow{}).Report(ctx, tenant, from, to)
			if err != nil {
				t.Fatal(err)
			}
			completed += len(want.Cards)
			if got, want := reportJSON(t, got), reportJSON(t, want); got != want {
				t.Fatalf("%s, days %v:\n got %s\nwant %s", when, days, got, want)
			}
			ordinary := func(report *danalytics.Report) string {
				timings := slices.DeleteFunc(slices.Clone(report.Cards), func(c danalytics.CardTiming) bool { return slices.Index(cards, c.TaskID)%2 == 0 })
				unchanged += len(timings)
				return reportJSON(t, &danalytics.Report{Cards: timings})
			}
			if got, want := ordinary(got), ordinary(replayReport(events, from, to, false)); got != want {
				t.Fatalf("%s, days %v, times of release 1.4:\n got %s\nwant %s", when, days, got, want)
			}
		}
	}
	compare(ctx, "after the events", true)
	if completed < 100 || unchanged < 100 {
		t.Fatalf("only %d completed cards compared, %d with release 1.4", completed, unchanged)
	}
	// As the migration fills the past, and over rows that are wrong.
	mustExec(ctx, t, store, `DELETE FROM card_state_changes WHERE tenant_id = $1::uuid AND event_seq % 3 = 0`, tenant)
	mustExec(ctx, t, store, `UPDATE card_state_changes SET to_state = 'wrong' WHERE tenant_id = $1::uuid AND event_seq % 3 = 1`, tenant)
	mustExec(ctx, t, store, `DELETE FROM card_completions WHERE tenant_id = $1::uuid AND event_seq % 2 = 0`, tenant)
	mustExec(ctx, t, store, `INSERT INTO card_state_changes (task_id, event_seq, tenant_id, changed_at, to_state) VALUES ($1::uuid, 0, $2::uuid, $3, 'wrong')`, cards[0], tenant, first)
	mustExec(ctx, t, store, `SELECT refresh_card_flow($1::uuid[])`, cards)
	compare(ctx, "after refresh_card_flow", true)
	// Migration 000066 corrects the past, and its way back restores the old figures.
	if err := store.InTx(ctx, func(tx context.Context) error {
		for _, direction := range []string{"down", "up"} {
			raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000066_card_flow_cancelled."+direction+".sql"))
			if err != nil {
				return err
			}
			if _, err := store.Exec(tx, string(raw)); err != nil {
				return err
			}
			compare(tx, "after 000066 "+direction, direction == "up")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	mustExec(ctx, t, store, `DELETE FROM tasks WHERE id = ANY($1::uuid[])`, cards[:40])
	compare(ctx, "after deleting cards", true)
}

// TestAnalyticsConcurrentEvents writes two events of one card in overlapping
// transactions. The later one must replay both.
func TestAnalyticsConcurrentEvents(t *testing.T) {
	ctx, store := requireDatabase(t)
	tenant, cards := analyticsCards(ctx, t, store, 1)
	at := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	write := func(ctx context.Context, kind, payload string, at time.Time) error {
		_, err := store.Exec(ctx, `INSERT INTO domain_events (id, tenant_id, type, aggregate_type, aggregate_id, payload, occurred_at)
			VALUES ($1::uuid,$2::uuid,$3,'task',$4,$5::jsonb,$6)`, id.NewID(), tenant, kind, cards[0], payload, at)
		return err
	}
	if err := write(ctx, "task.created", `{}`, at); err != nil {
		t.Fatal(err)
	}
	second := make(chan error, 1)
	if err := store.InTx(ctx, func(tx context.Context) error {
		if err := write(tx, "task.transitioned", `{"to_state":"doing"}`, at.Add(time.Minute)); err != nil {
			return err
		}
		go func() { second <- write(ctx, "task.completed", `{"state_key":"done"}`, at.Add(2*time.Minute)) }()
		select {
		case err := <-second:
			return fmt.Errorf("the second event did not wait: %v", err)
		case <-time.After(300 * time.Millisecond):
			return nil
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	rows, err := store.Query(ctx, `SELECT COALESCE(from_state, '') || '>' || to_state
		FROM card_state_changes WHERE task_id = $1::uuid ORDER BY changed_at`, cards[0])
	if err != nil {
		t.Fatal(err)
	}
	steps, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{">backlog", "backlog>doing", "doing>done"}; !slices.Equal(steps, want) {
		t.Errorf("steps = %q, want %q", steps, want)
	}
}

// analyticsCards adds a tenant with n cards on one board.
func analyticsCards(ctx context.Context, t *testing.T, store *postgres.Store, n int) (tenant string, cards []string) {
	t.Helper()
	tenant = id.NewID()
	workspace, board := id.NewID(), id.NewID()
	mustExec(ctx, t, store, `INSERT INTO tenants (id, name, slug) VALUES ($1::uuid, 'Analytics', $2)`, tenant, "analytics-"+tenant)
	mustExec(ctx, t, store, `INSERT INTO workspaces (id, tenant_id, slug, name) VALUES ($1::uuid, $2::uuid, 'analytics', 'Analytics')`, workspace, tenant)
	mustExec(ctx, t, store, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by)
		VALUES ($1::uuid,$2::uuid,$3::uuid,'analytics','Analytics','software_dev','test')`, board, tenant, workspace)
	for range n {
		cards = append(cards, id.NewID())
	}
	mustExec(ctx, t, store, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id)
		SELECT c.id, $2::uuid, $3::uuid, n, 'task', 'Card ' || n, 'software_dev', 1, 'backlog', 'test', $4::uuid
		FROM unnest($1::uuid[]) WITH ORDINALITY c(id, n)`, cards, tenant, workspace, board)
	t.Cleanup(func() {
		clean := context.Background()
		_, _ = store.Exec(clean, `DELETE FROM domain_events WHERE tenant_id = $1::uuid`, tenant)
		_, _ = store.Exec(clean, `DELETE FROM tasks WHERE tenant_id = $1::uuid`, tenant)
		_, _ = store.Exec(clean, `DELETE FROM tenants WHERE id = $1::uuid`, tenant)
	})
	return tenant, cards
}

func reportJSON(t *testing.T, report *danalytics.Report) string {
	t.Helper()
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

type replayEvent struct {
	TaskID     string
	Type       string
	OccurredAt time.Time
	State      string
	Archived   bool // cancelled in a workflow without a cancelled state
	Number     int64
	Title      string
}

func replayEvents(ctx context.Context, t *testing.T, store *postgres.Store, tenantID string, until time.Time) []replayEvent {
	t.Helper()
	rows, err := store.Query(ctx, `
		SELECT de.aggregate_id, de.type, de.occurred_at,
		       COALESCE(de.payload->>(CASE WHEN de.type IN ('task.created', 'task.completed') THEN 'state_key' ELSE 'to_state' END), ''),
		       COALESCE((de.payload->>'archived')::boolean, false),
		       CASE WHEN de.type = 'task.completed' THEN t.number ELSE 0 END,
		       CASE WHEN de.type = 'task.completed' THEN t.title ELSE '' END
		FROM domain_events de
		JOIN tasks t ON t.id::text = de.aggregate_id
		WHERE de.tenant_id = $1
		  AND de.aggregate_type = 'task'
		  AND de.occurred_at <= $2
		  AND de.type IN ('task.created','task.transitioned','task.claimed','task.completed','task.reopened',
		                  'task.cancelled','task.restored','task.reverted')
		ORDER BY de.occurred_at ASC, de.seq ASC`, tenantID, until)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	events := []replayEvent{}
	for rows.Next() {
		var event replayEvent
		if err := rows.Scan(&event.TaskID, &event.Type, &event.OccurredAt, &event.State, &event.Archived, &event.Number, &event.Title); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return events
}

type replayCard struct {
	number    int64
	title     string
	state     string
	created   time.Time
	started   *time.Time
	completed *time.Time
}

// replayReport replays the task event stream and produces per-card timings and
// a daily cumulative-flow snapshot. Events before `from` are still needed to
// know the state at the start of the range, so callers pass everything up to
// `to`. Without followAll the flow is that of release 1.4.
func replayReport(events []replayEvent, from, to time.Time, followAll bool) *danalytics.Report {
	ordered := events
	byTime := func(a, b replayEvent) int { return a.OccurredAt.Compare(b.OccurredAt) }
	if !slices.IsSortedFunc(ordered, byTime) {
		ordered = slices.Clone(events)
		slices.SortStableFunc(ordered, byTime)
	}

	cards := map[string]*replayCard{}
	counts := map[string]int{}
	states := map[string]bool{}

	apply := func(event replayEvent) {
		card := cards[event.TaskID]
		switch event.Type {
		case "task.created":
			state := event.State
			if state == "" {
				state = "backlog"
			}
			if card == nil {
				card = &replayCard{state: state, created: event.OccurredAt}
				cards[event.TaskID] = card
			}
			counts[state]++
			states[state] = true
		case "task.transitioned":
			if card == nil {
				return
			}
			next := event.State
			if next == "" || next == card.state {
				return
			}
			if card.started == nil {
				at := event.OccurredAt
				card.started = &at
			}
			counts[card.state]--
			counts[next]++
			card.state = next
			states[next] = true
		case "task.claimed":
			if card != nil && card.started == nil {
				at := event.OccurredAt
				card.started = &at
			}
		case "task.completed":
			if card == nil {
				return
			}
			at := event.OccurredAt
			card.completed = &at
			card.number, card.title = event.Number, event.Title
			if next := event.State; next != "" && next != card.state {
				counts[card.state]--
				counts[next]++
				card.state = next
				states[next] = true
			}
		case "task.reopened":
			if card != nil {
				card.completed = nil
			}
		}
		switch event.Type {
		case "task.cancelled", "task.restored", "task.reopened", "task.reverted":
			if card == nil || !followAll || event.State == "" && !event.Archived {
				return
			}
			counts[card.state]--
			card.state = event.State
			if event.Archived {
				card.state = "" // the counts of "" are left out below
			}
			counts[card.state]++
			states[card.state] = true
		}
	}

	flow := []danalytics.FlowPoint{}
	fromDay := from.Truncate(24 * time.Hour)
	toDay := to.Truncate(24 * time.Hour)
	index := 0
	for day := fromDay; !day.After(toDay); day = day.AddDate(0, 0, 1) {
		dayEnd := day.AddDate(0, 0, 1)
		for index < len(ordered) && ordered[index].OccurredAt.Before(dayEnd) {
			apply(ordered[index])
			index++
		}
		point := danalytics.FlowPoint{Date: day.Format("2006-01-02"), Counts: map[string]int{}}
		for state, count := range counts {
			if count == 0 || state == "" {
				continue
			}
			point.Counts[state] = count
			point.Total += count
		}
		flow = append(flow, point)
	}

	timings := []danalytics.CardTiming{}
	leadSamples := []int64{}
	cycleSamples := []int64{}
	for taskID, card := range cards {
		if card.completed == nil || card.completed.Before(from) || card.completed.After(to) {
			continue
		}
		timing := danalytics.CardTiming{
			TaskID: taskID, Number: card.number, Title: card.title,
			CreatedAt: card.created, StartedAt: card.started, CompletedAt: card.completed,
		}
		if !card.created.IsZero() {
			lead := int64(card.completed.Sub(card.created).Seconds())
			if lead < 0 {
				lead = 0
			}
			timing.LeadSeconds = &lead
			leadSamples = append(leadSamples, lead)
		}
		if card.started != nil {
			cycle := int64(card.completed.Sub(*card.started).Seconds())
			if cycle < 0 {
				cycle = 0
			}
			timing.CycleSeconds = &cycle
			cycleSamples = append(cycleSamples, cycle)
		}
		timings = append(timings, timing)
	}
	sort.Slice(timings, func(i, j int) bool {
		if timings[i].CompletedAt.Equal(*timings[j].CompletedAt) {
			return timings[i].Number > timings[j].Number
		}
		return timings[i].CompletedAt.After(*timings[j].CompletedAt)
	})

	stateList := make([]string, 0, len(states))
	delete(states, "")
	for state := range states {
		stateList = append(stateList, state)
	}
	sort.Strings(stateList)

	return &danalytics.Report{
		From: from, To: to, States: stateList, Flow: flow, Cards: timings,
		Summary: danalytics.Summary{
			Completed:           len(timings),
			AverageLeadSeconds:  replayAverage(leadSamples),
			AverageCycleSeconds: replayAverage(cycleSamples),
			MedianLeadSeconds:   replayMedian(leadSamples),
			MedianCycleSeconds:  replayMedian(cycleSamples),
		},
	}
}

func replayAverage(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	var total int64
	for _, value := range values {
		total += value
	}
	return total / int64(len(values))
}

func replayMedian(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}
