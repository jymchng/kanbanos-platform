package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
)

// dueExecutor counts the actions on each card and, like a real action,
// publishes an event with the context it was given.
type dueExecutor struct {
	mu     sync.Mutex
	acted  map[string]int
	outbox *postgres.OutboxPublisher
}

func (e *dueExecutor) Execute(ctx context.Context, _ *dautomation.Definition, _ dautomation.Action, evt devent.Event) error {
	e.mu.Lock()
	e.acted[evt.AggregateID]++
	e.mu.Unlock()
	return e.outbox.Publish(ctx, devent.New(evt.TenantID, devent.TypeTaskUpdated, "task", evt.AggregateID, "system", "system", json.RawMessage(`{}`)))
}

type dueRuleFixture struct {
	t     *testing.T
	ctx   context.Context
	store *postgres.Store
	exec  *dueExecutor
	tasks []string
}

func newDueRuleFixture(t *testing.T, cards int) *dueRuleFixture {
	ctx, store := requireDatabase(t)
	_, tasks := fixtureBoard(t, ctx, store, cards)
	return &dueRuleFixture{t: t, ctx: ctx, store: store, tasks: tasks,
		exec: &dueExecutor{acted: map[string]int{}, outbox: postgres.NewOutboxPublisher(store)}}
}

func (f *dueRuleFixture) rule(trigger, conditions, policy string) (ruleID string) {
	f.t.Helper()
	ruleID = id.NewID()
	mustExec(f.ctx, f.t, f.store, `
		INSERT INTO automation_definitions (id, tenant_id, key, name, trigger, conditions, actions, execution_policy, created_by)
		VALUES ($1,$2,$3,$3,jsonb_build_object('type',$4::text),$5::text::jsonb,'[{"type":"add_tag","config":{"tag_key":"late"}}]',$6::text::jsonb,$7)`,
		ruleID, seedTenantID, "due-"+ruleID, trigger, conditions, policy, seedHumanID)
	f.t.Cleanup(func() {
		_, _ = f.store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, ruleID)
	})
	return ruleID
}

func (f *dueRuleFixture) set(taskID, assignments string) {
	f.t.Helper()
	mustExec(f.ctx, f.t, f.store, `UPDATE tasks SET `+assignments+` WHERE id=$1`, taskID)
}

// scan runs one scan of a worker that has just started.
func (f *dueRuleFixture) scan(now time.Time) {
	f.t.Helper()
	svc := appautomation.NewService(postgres.NewAutomationRepo(f.store), policytest.AllowAll{}, f.exec)
	if err := svc.ScanDueDates(f.ctx, now); err != nil {
		f.t.Errorf("scan: %v", err)
	}
}

func (f *dueRuleFixture) scanConcurrently() {
	f.t.Helper()
	var scans sync.WaitGroup
	for range 8 {
		scans.Go(func() { f.scan(time.Now()) })
	}
	scans.Wait()
}

func (f *dueRuleFixture) want(taskID string, runs int) {
	f.t.Helper()
	recorded := scalar[int](f.ctx, f.t, f.store, `SELECT count(*)::int FROM automation_runs WHERE task_id=$1 AND status='completed'`, taskID)
	f.exec.mu.Lock()
	defer f.exec.mu.Unlock()
	if acted := f.exec.acted[taskID]; acted != runs || recorded != runs {
		f.t.Errorf("actions = %d, completed runs = %d, want %d of each", acted, recorded, runs)
	}
}

func TestDueRulesRunOncePerCardAndDueDate(t *testing.T) {
	for trigger, due := range map[string]string{
		"due_date_approaching": `now() + interval '2 hours'`,
		"due_date_exceeded":    `now() - interval '2 hours'`,
	} {
		t.Run(trigger, func(t *testing.T) {
			f := newDueRuleFixture(t, 1)
			task := f.tasks[0]
			f.set(task, `due_date = `+due)
			f.rule(trigger, `[]`, `{}`)
			f.scanConcurrently()
			f.want(task, 1)
			f.scan(time.Now()) // after a restart
			f.want(task, 1)

			f.set(task, `due_date = due_date + interval '1 hour'`)
			f.scanConcurrently()
			f.want(task, 2)

			// A second rule has its own runs.
			f.rule(trigger, `[]`, `{}`)
			f.scan(time.Now())
			f.want(task, 3)
		})
	}
}

func TestDueRulesOnlySeeOpenCardsInTheWindow(t *testing.T) {
	for name, tc := range map[string]struct {
		trigger, change string
		want            int
	}{
		"overdue for 23 hours": {"due_date_exceeded", `due_date = now() - interval '23 hours'`, 1},
		"overdue for 25 hours": {"due_date_exceeded", `due_date = now() - interval '25 hours'`, 0},
		"overdue for a year":   {"due_date_exceeded", `due_date = now() - interval '1 year'`, 0},
		"not yet overdue":      {"due_date_exceeded", `due_date = now() + interval '1 hour'`, 0},
		"due in 25 hours":      {"due_date_approaching", `due_date = now() + interval '25 hours'`, 0},
		"already overdue":      {"due_date_approaching", `due_date = now() - interval '1 hour'`, 0},
		"completed":            {"due_date_exceeded", `due_date = now() - interval '1 hour', state_key = 'completed'`, 0},
		"cancelled":            {"due_date_exceeded", `due_date = now() - interval '1 hour', cancelled_at = now()`, 0},
		"archived":             {"due_date_exceeded", `due_date = now() - interval '1 hour', archived_at = now()`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDueRuleFixture(t, 1)
			f.rule(tc.trigger, `[]`, `{}`)
			f.set(f.tasks[0], tc.change)
			f.scan(time.Now())
			f.want(f.tasks[0], tc.want)
		})
	}
}

func TestDueRuleStaysInItsTenantAndWorkspace(t *testing.T) {
	f := newDueRuleFixture(t, 1)
	other, workspace := id.NewID(), id.NewID()
	mustExec(f.ctx, t, f.store, `INSERT INTO tenants (id, name, slug) VALUES ($1::uuid, 'due', $1::text)`, other)
	mustExec(f.ctx, t, f.store, `INSERT INTO workspaces (id, tenant_id, name, slug) VALUES ($1::uuid,$2,'w',$1::text)`, workspace, seedTenantID)
	t.Cleanup(func() {
		_, _ = f.store.Exec(context.Background(), `DELETE FROM workspaces WHERE id=$1`, workspace)
		_, _ = f.store.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, other)
	})
	f.set(f.tasks[0], `due_date = now() - interval '1 hour'`)
	rule := f.rule("due_date_exceeded", `[]`, `{}`)

	mustExec(f.ctx, t, f.store, `UPDATE automation_definitions SET tenant_id=$2 WHERE id=$1`, rule, other)
	f.scan(time.Now())
	f.want(f.tasks[0], 0)

	mustExec(f.ctx, t, f.store, `UPDATE automation_definitions SET tenant_id=$2, workspace_id=$3 WHERE id=$1`, rule, seedTenantID, workspace)
	f.scan(time.Now())
	f.want(f.tasks[0], 0)

	mustExec(f.ctx, t, f.store, `UPDATE automation_definitions SET workspace_id=NULL WHERE id=$1`, rule)
	f.scan(time.Now())
	f.want(f.tasks[0], 1)
}

func TestDueRuleRespectsConditions(t *testing.T) {
	f := newDueRuleFixture(t, 2)
	for _, task := range f.tasks {
		f.set(task, `due_date = now() - interval '1 hour', priority = 'low'`)
	}
	f.set(f.tasks[0], `priority = 'high'`)
	f.rule("due_date_exceeded", `[{"type":"field","field":"priority","op":"equals","value":"high"},
		{"type":"field","field":"due_date","op":"not_empty"}]`, `{}`)
	f.scan(time.Now())
	f.want(f.tasks[0], 1)
	f.want(f.tasks[1], 0)

	// A card that matches later, while still in the window, is acted on then.
	f.set(f.tasks[1], `priority = 'high'`)
	f.scan(time.Now())
	f.want(f.tasks[1], 1)
}

func TestDueRuleRespectsMaxRunsPerHour(t *testing.T) {
	f := newDueRuleFixture(t, 5)
	for i, task := range f.tasks {
		f.set(task, fmt.Sprintf(`due_date = now() - interval '%d minutes'`, 60-i))
	}
	rule := f.rule("due_date_exceeded", `[]`, `{"max_runs_per_hour":2}`)
	f.scanConcurrently()
	if got := countRuns(f.ctx, t, f.store, "completed", rule); got != 2 {
		t.Fatalf("runs in the first hour = %d, want 2", got)
	}
	// The cards held back follow when the limit allows it.
	mustExec(f.ctx, t, f.store, `UPDATE automation_runs SET started_at = started_at - interval '2 hours' WHERE automation_id=$1`, rule)
	f.scan(time.Now())
	if got := countRuns(f.ctx, t, f.store, "completed", rule); got != 4 {
		t.Fatalf("runs after the next hour = %d, want 4", got)
	}
	for _, task := range f.tasks[:4] {
		f.want(task, 1)
	}
	f.want(f.tasks[4], 0)
}

// Whatever a due-date rule causes is marked as its doing, so the rule does not
// react to it and a chain of rules that follows from it ends.
func TestDueRuleStartsAnAutomationChain(t *testing.T) {
	f := newDueRuleFixture(t, 1)
	f.set(f.tasks[0], `due_date = now() - interval '1 hour'`)
	rule := f.rule("due_date_exceeded", `[]`, `{}`)
	f.scan(time.Now())
	payload := scalar[string](f.ctx, t, f.store, `SELECT payload::text FROM domain_events
		WHERE aggregate_id=$1 AND type='task.updated' ORDER BY seq DESC LIMIT 1`, f.tasks[0])
	got := devent.Event{Payload: json.RawMessage(payload)}.AutomationCause()
	if want := (devent.AutomationCause{Rule: "due-" + rule, Root: "due-" + rule, Depth: 1}); got != want {
		t.Errorf("cause = %+v, want %+v", got, want)
	}
}

func TestDueRunCanBeRetried(t *testing.T) {
	f := newDueRuleFixture(t, 1)
	f.set(f.tasks[0], `due_date = now() - interval '1 hour'`)
	rule := f.rule("due_date_exceeded", `[]`, `{}`)
	f.scan(time.Now())
	run := scalar[string](f.ctx, t, f.store, `SELECT id::text FROM automation_runs WHERE automation_id=$1`, rule)
	svc := appautomation.NewService(postgres.NewAutomationRepo(f.store), policytest.AllowAll{}, f.exec)
	if _, err := svc.ReplayRun(f.ctx, seedTenantID, rule, run, false); err != nil {
		t.Fatalf("replay: %v", err)
	}
	f.scan(time.Now())
	f.want(f.tasks[0], 2)
}
