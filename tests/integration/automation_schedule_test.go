package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	appidentity "github.com/kanbanos/platform/internal/application/identity"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	apptag "github.com/kanbanos/platform/internal/application/tag"
	apptask "github.com/kanbanos/platform/internal/application/task"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

type noNotifications struct{}

func (noNotifications) DispatchEvent(context.Context, map[string]any, string, string, string, string) error {
	return nil
}

// withoutCreate is a caller who may configure automations but not create cards.
type withoutCreate struct{}

func (withoutCreate) Authorize(_ context.Context, action, _ string, _ dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: action != dpolicy.ActionCreate, Reason: "no create"}
}

// cardService changes cards with the rights that cards gives.
func cardService(store *postgres.Store, cards apptask.Enforcer) *apptask.Service {
	return apptask.NewService(postgres.NewTaskRepo(store), appworkflow.NewService(postgres.NewWorkflowRepo(store)),
		apptask.NewTaskTypeService(postgres.NewTaskTypeRepo(store), policytest.AllowAll{}), cards, postgres.NewOutboxPublisher(store), store,
		appidentity.NewService(postgres.NewIdentityRepo(store), apppolicy.NewService(postgres.NewPolicyRepo(store))))
}

// scheduleWorker is an automation service like the worker's, on its own pool.
func scheduleWorker(t *testing.T, store *postgres.Store, cards apptask.Enforcer) *appautomation.Service {
	t.Helper()
	all := policytest.AllowAll{}
	tasks := cardService(store, cards)
	identities := appidentity.NewService(postgres.NewIdentityRepo(store), apppolicy.NewService(postgres.NewPolicyRepo(store)))
	return appautomation.NewService(postgres.NewAutomationRepo(store), all,
		appautomation.NewExecutor(tasks, apptag.NewService(postgres.NewTagRepo(store), all, tasks), noNotifications{}, identities, nil, cards))
}

type scheduleFixture struct {
	t     *testing.T
	ctx   context.Context
	store *postgres.Store
	board string
}

func newScheduleFixture(t *testing.T) *scheduleFixture {
	ctx, store := requireDatabase(t)
	board, _ := fixtureBoard(t, ctx, store, 0)
	t.Cleanup(func() {
		clean := context.Background()
		for _, sql := range []string{
			`DELETE FROM workflow_instances WHERE task_id IN (SELECT id FROM tasks WHERE board_id=$1::uuid)`,
			`DELETE FROM domain_events WHERE aggregate_id IN (SELECT id::text FROM tasks WHERE board_id=$1::uuid)`,
			`DELETE FROM tasks WHERE board_id=$1::uuid`,
		} {
			if _, err := store.Exec(clean, sql, board); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
	})
	return &scheduleFixture{t: t, ctx: ctx, store: store, board: board}
}

func (f *scheduleFixture) input(board string) appautomation.CreateInput {
	key := "schedule_" + strings.ReplaceAll(id.NewID(), "-", "_")
	return appautomation.CreateInput{Key: key, Name: key, Enabled: true,
		Trigger: dautomation.TriggerSpec{Type: dautomation.TriggerScheduled, Config: json.RawMessage(`{"frequency":"daily","time":"09:00","timezone":"Europe/Berlin"}`)},
		Actions: []dautomation.Action{{Type: dautomation.ActionCreateTask,
			Config: json.RawMessage(fmt.Sprintf(`{"title":"Daily review","type_key":"task","priority":"high","board_id":%q,"assignee_ids":[%q]}`, board, seedHumanID))}},
	}
}

func (f *scheduleFixture) caller() context.Context {
	return appctx.WithIdentity(f.ctx, appctx.IdentityContext{ID: seedHumanID, TenantID: seedTenantID, Type: appctx.ActorHuman})
}

// rule saves a rule whose schedule counts from the given time.
func (f *scheduleFixture) rule(in appautomation.CreateInput, from time.Time) *dautomation.Definition {
	f.t.Helper()
	def, err := scheduleWorker(f.t, f.store, policytest.AllowAll{}).Create(f.caller(), in)
	if err != nil {
		f.t.Fatal(err)
	}
	mustExec(f.ctx, f.t, f.store, `UPDATE automation_definitions SET scheduled_from=$2 WHERE id=$1`, def.ID, from)
	f.t.Cleanup(func() {
		_, _ = f.store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, def.ID)
	})
	return def
}

func (f *scheduleFixture) scan(now time.Time) {
	f.t.Helper()
	if err := scheduleWorker(f.t, f.store, policytest.AllowAll{}).ScanSchedules(f.ctx, now, f.store.InSteps); err != nil {
		f.t.Errorf("scan: %v", err)
	}
}

func (f *scheduleFixture) want(cards int, when string) {
	f.t.Helper()
	if got := scalar[int](f.ctx, f.t, f.store, `SELECT count(*)::int FROM tasks WHERE board_id=$1::uuid`, f.board); got != cards {
		f.t.Errorf("%s: %d cards, want %d", when, got, cards)
	}
}

func at(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestScheduledRuleCreatesOneCardPerDueTime(t *testing.T) {
	f := newScheduleFixture(t)
	_, other := requireDatabase(t)
	def := f.rule(f.input(f.board), at(t, "2026-03-28T12:00:00Z"))

	concurrently := func(now time.Time) {
		var scans sync.WaitGroup
		for i := range 8 {
			store := []*postgres.Store{f.store, other}[i%2]
			worker := scheduleWorker(t, store, policytest.AllowAll{})
			scans.Go(func() {
				if err := worker.ScanSchedules(f.ctx, now, store.InSteps); err != nil {
					t.Errorf("scan: %v", err)
				}
			})
		}
		scans.Wait()
	}
	f.scan(at(t, "2026-03-29T06:59:59Z"))
	f.want(0, "before the time")
	concurrently(at(t, "2026-03-29T07:00:00Z")) // 09:00 in summer time, since that night
	f.want(1, "two workers")
	concurrently(at(t, "2026-03-29T08:30:00Z"))
	f.want(1, "later scans and a restart")
	concurrently(at(t, "2026-04-04T06:00:00Z"))
	f.want(2, "five days down: only the latest")

	card := scalar[string](f.ctx, t, f.store, `SELECT concat_ws('|', title, priority, creator_id, reporter_id, state_key, assignee_ids->>0) FROM tasks WHERE board_id=$1::uuid LIMIT 1`, f.board)
	if want := "Daily review|high|automation|" + seedHumanID + "|backlog|" + seedHumanID; card != want {
		t.Errorf("card = %s, want %s", card, want)
	}
	run := scalar[string](f.ctx, t, f.store, `SELECT string_agg(concat_ws('|', trigger_event, status, automation_key, saved_by), ' ' ORDER BY trigger_event) FROM automation_runs WHERE automation_id=$1`, def.ID)
	by := "|completed|" + def.Key + "|" + seedHumanID
	if want := "scheduled:2026-03-29T07:00:00Z" + by + " scheduled:2026-04-03T07:00:00Z" + by; run != want {
		t.Errorf("runs = %s, want %s", run, want)
	}
}

func TestScheduledRunIsAllOrNothing(t *testing.T) {
	f := newScheduleFixture(t)
	def := f.rule(f.input(f.board), at(t, "2026-01-01T12:00:00Z"))
	now := at(t, "2026-01-02T10:00:00Z")
	stopped := errors.New("the worker stopped")
	err := scheduleWorker(t, f.store, policytest.AllowAll{}).ScanSchedules(f.ctx, now, func(ctx context.Context, fn func(context.Context) error) error {
		return f.store.InSteps(ctx, func(ctx context.Context) error {
			if err := fn(ctx); err != nil {
				return err
			}
			return stopped
		})
	})
	if !errors.Is(err, stopped) || !strings.Contains(err.Error(), def.Key) {
		t.Errorf("err = %v, want it to name the rule", err)
	}
	f.want(0, "a worker that stopped before the commit")
	f.scan(now)
	f.want(1, "the next scan")
}

func TestFailedScheduledRunCanBeRetriedOnce(t *testing.T) {
	f := newScheduleFixture(t)
	gone, _ := fixtureBoard(t, f.ctx, f.store, 0)
	from, now := at(t, "2026-01-01T12:00:00Z"), at(t, "2026-01-02T10:00:00Z")
	broken := f.rule(f.input(gone), from)
	f.rule(f.input(f.board), from)
	mustExec(f.ctx, t, f.store, `UPDATE board_definitions SET archived_at=now() WHERE id=$1`, gone)

	f.scan(now)
	f.scan(now)
	f.want(1, "the rule with a board")
	failure := scalar[string](f.ctx, t, f.store, `SELECT string_agg(status || ': ' || error, ',') FROM automation_runs WHERE automation_id=$1`, broken.ID)
	if !strings.HasPrefix(failure, "failed: ") || !strings.Contains(failure, "archived") || strings.Contains(failure, ",failed") {
		t.Errorf("runs of the rule without a board = %q, want one failed run", failure)
	}

	mustExec(f.ctx, t, f.store, `UPDATE board_definitions SET archived_at=NULL WHERE id=$1`, gone)
	runID := scalar[string](f.ctx, t, f.store, `SELECT id::text FROM automation_runs WHERE automation_id=$1`, broken.ID)
	worker := scheduleWorker(t, f.store, policytest.AllowAll{})
	for range 2 {
		run, err := worker.RetryRun(f.caller(), seedTenantID, broken.ID, runID)
		if err != nil || run.Status != "completed" {
			t.Fatalf("retry = %+v, %v", run, err)
		}
	}
	cards := scalar[string](f.ctx, t, f.store, `SELECT coalesce(string_agg(id::text, ','), '') FROM tasks WHERE board_id=$1::uuid`, gone)
	if cards == "" || strings.Contains(cards, ",") {
		t.Errorf("cards after two retries = %q, want one", cards)
	}
	cleanupTask(t, f.ctx, f.store, cards)
}

func TestScheduleCountsFromEnabling(t *testing.T) {
	f := newScheduleFixture(t)
	in := f.input(f.board)
	def := f.rule(in, at(t, "2026-01-01T12:00:00Z"))
	worker := scheduleWorker(t, f.store, policytest.AllowAll{})
	from := func() time.Time {
		return scalar[time.Time](f.ctx, t, f.store, `SELECT scheduled_from FROM automation_definitions WHERE id=$1`, def.ID)
	}
	save := func(change func()) time.Time {
		t.Helper()
		change()
		if _, err := worker.Update(f.caller(), seedTenantID, def.ID, in); err != nil {
			t.Fatal(err)
		}
		return from()
	}
	old := from()
	if got := save(func() { in.Name = "Renamed" }); !got.Equal(old) {
		t.Errorf("a new name moved the start to %s", got)
	}
	if got := save(func() { in.Enabled = false }); !got.Equal(old) {
		t.Errorf("disabling moved the start to %s", got)
	}
	if got := save(func() { in.Enabled = true }); time.Since(got) > time.Minute {
		t.Errorf("after enabling, the schedule counts from %s", got)
	}
	mustExec(f.ctx, t, f.store, `UPDATE automation_definitions SET scheduled_from=$2 WHERE id=$1`, def.ID, old)
	if got := save(func() { in.Trigger.Config = json.RawMessage(`{"frequency":"daily","time":"10:00"}`) }); time.Since(got) > time.Minute {
		t.Errorf("after a new time, the schedule counts from %s", got)
	}
}

func TestSavingARuleChecksItsCard(t *testing.T) {
	f := newScheduleFixture(t)
	denied, allowed := scheduleWorker(t, f.store, withoutCreate{}), scheduleWorker(t, f.store, policytest.AllowAll{})
	in := f.input(f.board)
	if _, err := denied.Create(f.caller(), in); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Errorf("create without permission on the board = %v", err)
	}
	def := f.rule(in, time.Now())
	if _, err := denied.Update(f.caller(), seedTenantID, def.ID, in); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Errorf("edit without permission on the board = %v", err)
	}
	in.Enabled = false
	if _, err := denied.Update(f.caller(), seedTenantID, def.ID, in); err != nil {
		t.Errorf("disabling = %v", err)
	}
	in.Enabled = true
	if _, err := denied.Update(f.caller(), seedTenantID, def.ID, in); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Errorf("enabling without permission on the board = %v", err)
	}

	tenant, workspace, foreign, elsewhere := id.NewID(), id.NewID(), id.NewID(), id.NewID()
	mustExec(f.ctx, t, f.store, `INSERT INTO tenants (id, slug, name) VALUES ($1::uuid,$2,'Other')`, tenant, "other-"+tenant)
	t.Cleanup(func() { _, _ = f.store.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tenant) })
	mustExec(f.ctx, t, f.store, `INSERT INTO workspaces (id, tenant_id, slug, name) VALUES ($1::uuid,$2::uuid,$3,'Other')`, workspace, tenant, "other-"+workspace)
	mustExec(f.ctx, t, f.store, `INSERT INTO workspaces (id, tenant_id, slug, name) VALUES ($1::uuid,$2::uuid,$3,'Second')`, elsewhere, seedTenantID, "second-"+elsewhere)
	t.Cleanup(func() { _, _ = f.store.Exec(context.Background(), `DELETE FROM workspaces WHERE id=$1`, elsewhere) })
	mustExec(f.ctx, t, f.store, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by)
		VALUES ($1::uuid,$2::uuid,$3::uuid,$4,'Other','software_dev','test')`, foreign, tenant, workspace, "other-"+foreign)
	config := func(extra string) json.RawMessage {
		return json.RawMessage(`{"title":"x","type_key":"task","board_id":"` + f.board + `",` + extra + `}`)
	}
	for name, tc := range map[string]struct {
		config    json.RawMessage
		workspace string
		want      string
	}{
		"board of another tenant":   {json.RawMessage(`{"title":"x","type_key":"task","board_id":"` + foreign + `"}`), "", "board"},
		"board outside the rule":    {config(`"tags":[]`), elsewhere, "workspace"},
		"template that is not here": {config(`"template_id":"` + id.NewID() + `"`), "", "template"},
		"unknown assignee":          {config(`"assignee_ids":["` + id.NewID() + `"]`), "", "assignee"},
		"unknown tag":               {config(`"tags":["no-such-tag"]`), "", "no-such-tag"},
		"unknown type":              {json.RawMessage(`{"title":"x","type_key":"nope","board_id":"` + f.board + `"}`), "", "type"},
	} {
		in := f.input(f.board)
		in.Actions[0].Config = tc.config
		if tc.workspace != "" {
			in.WorkspaceID = &tc.workspace
		}
		if _, err := allowed.Create(f.caller(), in); err == nil || apperrors.Is(err, apperrors.CodeInternal) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, tc.want)
		}
	}
}

// A rule that creates a card for every new card must not run on its own cards.
func TestCreatedCardDoesNotStartItsRuleAgain(t *testing.T) {
	f := newScheduleFixture(t)
	in := f.input(f.board)
	in.Trigger = dautomation.TriggerSpec{Type: dautomation.TriggerEntityCreated}
	in.Conditions = []dautomation.Condition{{Type: "field", Field: "title", Op: dautomation.OpIn, Value: json.RawMessage(`["Start ` + in.Key + `","Daily review"]`)}}
	in.Policy = &dautomation.ExecutionPolicy{MaxRunsPerHour: 6} // should loop protection not work
	def := f.rule(in, time.Now())
	startLoopWorker(f.ctx, t)
	seed := id.NewID()
	evt := devent.New(seedTenantID, devent.TypeTaskCreated, "task", seed, "human", seedHumanID, json.RawMessage(`{"title":"Start `+in.Key+`"}`))
	if err := postgres.NewOutboxPublisher(f.store).Publish(f.ctx, evt); err != nil {
		t.Fatal(err)
	}
	cleanupTask(t, f.ctx, f.store, seed)
	waitFor(t, 20*time.Second, "the loop to be stopped", func() bool {
		return scalar[int](f.ctx, t, f.store, `SELECT count(*)::int FROM automation_runs WHERE automation_id=$1 AND status='failed' AND error LIKE 'loop protection%'`, def.ID) == 1
	})
	f.want(1, "a card for a new card")
}

func (withoutCreate) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}
