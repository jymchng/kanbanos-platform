package automation_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// ---- fakes ----

type fakeAutoRepo struct {
	enabled            []dautomation.Definition
	staleTasks         []dautomation.StaleTask
	dueTasks           []dautomation.DueTask
	runs               map[string]*dautomation.Run
	runOrder           []string
	staleLimits        []int // of each ListStaleTasks call
	runsSince          int
	createRunErr       func(*dautomation.Run) error
	lastFilter         dautomation.RunFilter
	lastPage           pagination.PageRequest
	alertState         *dautomation.AlertState
	alertHistory       []dautomation.AlertHistory
	lastHistoryPage    pagination.PageRequest
	claimOK            bool
	claimCalls         int
	resolveCalls       int
	digestOK           bool
	digestErr          error
	digestCount        int
	digestCalls        int
	pendingDigests     []dautomation.AlertState
	listPendingCalls   int
	getDefinitionCalls int
	getDefinitionErr   error
	escalationOK       bool
	escalationCalls    int
	taskContext        *dautomation.AlertTaskContext
	routingAudits      []dautomation.RoutingAudit
	lastAuditFilter    dautomation.RoutingAuditFilter
	lastAuditPage      pagination.PageRequest
	auditListCalls     int
	wipOver            []dautomation.WIPColumn
}

func (f *fakeAutoRepo) MarkWIPOver(_ context.Context, _, _ string, column dautomation.WIPColumn) (bool, error) {
	if slices.Contains(f.wipOver, column) {
		return false, nil
	}
	f.wipOver = append(f.wipOver, column)
	return true, nil
}
func (f *fakeAutoRepo) ClearWIPOver(_ context.Context, _, _, boardID string, except []string) error {
	f.wipOver = slices.DeleteFunc(f.wipOver, func(c dautomation.WIPColumn) bool {
		return c.BoardID == boardID && !slices.Contains(except, c.ColumnKey)
	})
	return nil
}
func (f *fakeAutoRepo) ListWIPOver(context.Context, string, string) ([]dautomation.WIPColumn, error) {
	return slices.Clone(f.wipOver), nil
}
func (f *fakeAutoRepo) ReplaceWIPOver(ctx context.Context, _, _ string, over []dautomation.WIPColumn, save func(context.Context) error) error {
	f.wipOver = over
	return save(ctx)
}

func (f *fakeAutoRepo) InTx(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

func (f *fakeAutoRepo) CreateDefinition(context.Context, *dautomation.Definition) error { return nil }
func (f *fakeAutoRepo) GetDefinition(_ context.Context, _, id string) (*dautomation.Definition, error) {
	f.getDefinitionCalls++
	if f.getDefinitionErr != nil && id == "auto-error" {
		return nil, f.getDefinitionErr
	}
	for i := range f.enabled {
		if f.enabled[i].ID == id {
			return &f.enabled[i], nil
		}
	}
	return nil, apperrors.NotFound("automation %q not found", id)
}
func (f *fakeAutoRepo) GetDefinitionByKey(context.Context, string, string) (*dautomation.Definition, error) {
	return nil, apperrors.NotFound("unused")
}
func (f *fakeAutoRepo) ListDefinitions(context.Context, string, pagination.PageRequest) ([]dautomation.Definition, int64, error) {
	return f.enabled, int64(len(f.enabled)), nil
}
func (f *fakeAutoRepo) UpdateDefinition(context.Context, *dautomation.Definition) error {
	return nil
}
func (f *fakeAutoRepo) UpdateDefinitionWithRoutingAudit(_ context.Context, _ *dautomation.Definition, entry *dautomation.RoutingAudit) error {
	f.routingAudits = append(f.routingAudits, *entry)
	return nil
}
func (f *fakeAutoRepo) UpdateDefinitionIfUnchanged(context.Context, *dautomation.Definition, int, *dautomation.RoutingAudit) error {
	return nil
}
func (f *fakeAutoRepo) DeleteDefinitionIfUnchanged(context.Context, string, string, int) error {
	return nil
}
func (f *fakeAutoRepo) ListRoutingAudit(_ context.Context, _, _ string, filter dautomation.RoutingAuditFilter, page pagination.PageRequest) ([]dautomation.RoutingAudit, int64, error) {
	f.lastAuditFilter = filter
	f.lastAuditPage = page
	f.auditListCalls++
	start := page.Offset
	if start > len(f.routingAudits) {
		start = len(f.routingAudits)
	}
	end := start + page.Limit
	if end > len(f.routingAudits) {
		end = len(f.routingAudits)
	}
	return f.routingAudits[start:end], int64(len(f.routingAudits)), nil
}
func (f *fakeAutoRepo) DeleteDefinition(context.Context, string, string) error {
	return nil
}
func (f *fakeAutoRepo) ListEnabled(context.Context, string) ([]dautomation.Definition, error) {
	return f.enabled, nil
}
func (f *fakeAutoRepo) ListEnabledByTrigger(_ context.Context, trigger string) ([]dautomation.Definition, error) {
	out := []dautomation.Definition{}
	for _, def := range f.enabled {
		if def.Enabled && string(def.Trigger.Type) == trigger {
			out = append(out, def)
		}
	}
	return out, nil
}
func (f *fakeAutoRepo) ListStaleTasks(ctx context.Context, def *dautomation.Definition, cutoff time.Time, config dautomation.StaleTriggerConfig, after *dautomation.StaleTask, limit int) ([]dautomation.StaleTask, error) {
	f.staleLimits = append(f.staleLimits, limit)
	all, _ := f.PreviewStaleTasks(ctx, def, cutoff, config)
	out := []dautomation.StaleTask{}
	for _, task := range all {
		behind := after == nil || task.EnteredAt.After(after.EnteredAt) || task.EnteredAt.Equal(after.EnteredAt) && task.ID > after.ID
		if !task.AlreadyFired && behind && len(out) < limit {
			out = append(out, task)
		}
	}
	return out, nil
}
func (f *fakeAutoRepo) PreviewStaleTasks(_ context.Context, def *dautomation.Definition, cutoff time.Time, config dautomation.StaleTriggerConfig) ([]dautomation.StaleTask, error) {
	pending, fired := []dautomation.StaleTask{}, []dautomation.StaleTask{}
	for _, task := range f.staleTasks {
		if task.TenantID != def.TenantID || task.EnteredAt.After(cutoff) || config.BoardID != "" && task.BoardID != config.BoardID ||
			len(config.StateKeys) > 0 && !slices.Contains(config.StateKeys, task.StateKey) {
			continue
		}
		task.TriggerEvent = fmt.Sprintf("task.stale:%s:%d", task.ID, task.EnteredAt.UnixNano())
		for _, run := range f.runs {
			if !run.DryRun && run.AutomationID == def.ID && run.TriggerEvent == task.TriggerEvent {
				task.AlreadyFired = true
			}
		}
		if task.AlreadyFired {
			fired = append(fired, task)
		} else {
			pending = append(pending, task)
		}
	}
	oldestFirst := func(a, b dautomation.StaleTask) int {
		return cmp.Or(a.EnteredAt.Compare(b.EnteredAt), cmp.Compare(a.ID, b.ID))
	}
	slices.SortFunc(pending, oldestFirst)
	slices.SortFunc(fired, oldestFirst)
	return append(pending, fired...), nil
}
func (f *fakeAutoRepo) ListDueTasks(context.Context, *dautomation.Definition, string, time.Time, time.Time) ([]dautomation.DueTask, error) {
	return f.dueTasks, nil
}

func (f *fakeAutoRepo) FailAbandonedRuns(context.Context, string, string, time.Time) error {
	return nil
}

func (f *fakeAutoRepo) CreateRun(_ context.Context, r *dautomation.Run) error {
	if f.createRunErr != nil {
		if err := f.createRunErr(r); err != nil {
			return err
		}
	}
	cp := *r
	if f.runs == nil {
		f.runs = map[string]*dautomation.Run{}
	}
	f.runs[r.ID] = &cp
	f.runOrder = append(f.runOrder, r.ID)
	return nil
}
func (f *fakeAutoRepo) FinishRun(_ context.Context, r *dautomation.Run) error {
	if stored, ok := f.runs[r.ID]; ok {
		cp := *r
		*stored = cp
	}
	return nil
}
func (f *fakeAutoRepo) GetRun(_ context.Context, tenantID, runID string, _ dpolicy.ReadScope) (*dautomation.Run, error) {
	r, ok := f.runs[runID]
	if !ok || r.TenantID != tenantID {
		return nil, apperrors.NotFound("run %q not found", runID)
	}
	cp := *r
	return &cp, nil
}
func (f *fakeAutoRepo) RecordAlertFailure(_ context.Context, tenantID, automationID, runID string, now time.Time) (*dautomation.AlertState, error) {
	if f.alertState == nil {
		f.alertState = &dautomation.AlertState{AutomationID: automationID, TenantID: tenantID, OpenedAt: &now}
	}
	f.alertState.Status = "open"
	f.alertState.ConsecutiveFailures++
	f.alertState.LastRunID = runID
	f.alertState.UpdatedAt = now
	cp := *f.alertState
	return &cp, nil
}
func (f *fakeAutoRepo) ClaimAlertNotification(_ context.Context, _ string, _, now time.Time) (bool, error) {
	f.claimCalls++
	if !f.claimOK {
		return false, nil
	}
	if f.alertState != nil {
		f.alertState.LastNotifiedAt = &now
	}
	return true, nil
}
func (f *fakeAutoRepo) ResolveAlert(_ context.Context, _ string, now time.Time) (bool, error) {
	f.resolveCalls++
	if f.alertState == nil || f.alertState.Status != "open" {
		return false, nil
	}
	f.alertState.Status = "resolved"
	f.alertState.ResolvedAt = &now
	f.alertState.ConsecutiveFailures = 0
	f.alertState.PendingAlerts = 0
	f.alertState.EscalatedAt = nil
	return true, nil
}
func (f *fakeAutoRepo) GetAlertState(_ context.Context, tenantID, automationID string) (*dautomation.AlertState, error) {
	if f.alertState == nil || f.alertState.AutomationID != automationID || f.alertState.TenantID != tenantID {
		return nil, apperrors.NotFound("alert state")
	}
	cp := *f.alertState
	return &cp, nil
}
func (f *fakeAutoRepo) SetAlertMute(_ context.Context, tenantID, automationID string, until *time.Time, reason string, now time.Time) (*dautomation.AlertState, error) {
	if f.alertState == nil {
		f.alertState = &dautomation.AlertState{AutomationID: automationID, TenantID: tenantID, Status: "resolved"}
	}
	f.alertState.MutedUntil = until
	f.alertState.MuteReason = reason
	f.alertState.UpdatedAt = now
	cp := *f.alertState
	return &cp, nil
}
func (f *fakeAutoRepo) AddAlertHistory(_ context.Context, entry *dautomation.AlertHistory) error {
	f.alertHistory = append(f.alertHistory, *entry)
	return nil
}
func (f *fakeAutoRepo) ListAlertHistory(_ context.Context, tenantID, automationID string, page pagination.PageRequest) ([]dautomation.AlertHistory, int64, error) {
	f.lastHistoryPage = page
	out := []dautomation.AlertHistory{}
	for _, entry := range f.alertHistory {
		if entry.TenantID == tenantID && entry.AutomationID == automationID {
			out = append(out, entry)
		}
	}
	total := int64(len(out))
	start := page.Offset
	if start > len(out) {
		start = len(out)
	}
	end := start + page.Limit
	if end > len(out) {
		end = len(out)
	}
	return out[start:end], total, nil
}
func (f *fakeAutoRepo) IncrementPendingAlert(_ context.Context, automationID string) (int, error) {
	if f.alertState == nil {
		f.alertState = &dautomation.AlertState{AutomationID: automationID, TenantID: "t1", Status: "open"}
	}
	f.alertState.PendingAlerts++
	return f.alertState.PendingAlerts, nil
}
func (f *fakeAutoRepo) ClaimDigest(ctx context.Context, automationID string, _, now time.Time, send func(context.Context, int) error) (bool, error) {
	f.digestCalls++
	if f.digestErr != nil {
		return false, f.digestErr
	}
	if !f.digestOK {
		return false, nil
	}
	count := f.digestCount
	if f.alertState != nil {
		if count == 0 {
			count = f.alertState.PendingAlerts
		}
		f.alertState.PendingAlerts = 0
		f.alertState.LastDigestAt = &now
	}
	if count == 0 {
		return false, nil
	}
	err := send(ctx, count)
	return err == nil, err
}
func (f *fakeAutoRepo) ForEachPendingDigestState(_ context.Context, fn func(dautomation.AlertState) error) error {
	f.listPendingCalls++
	for _, state := range f.pendingDigests {
		if err := fn(state); err != nil {
			return err
		}
	}
	return nil
}
func (f *fakeAutoRepo) ClaimEscalation(_ context.Context, _ string, now time.Time) (bool, error) {
	f.escalationCalls++
	if !f.escalationOK {
		return false, nil
	}
	if f.alertState != nil && f.alertState.EscalatedAt == nil {
		f.alertState.EscalatedAt = &now
		return true, nil
	}
	return false, nil
}
func (f *fakeAutoRepo) TaskAlertContext(context.Context, string, string) (*dautomation.AlertTaskContext, error) {
	if f.taskContext == nil {
		return &dautomation.AlertTaskContext{}, nil
	}
	cp := *f.taskContext
	return &cp, nil
}
func (f *fakeAutoRepo) CountRunsSince(context.Context, string, time.Time) (int, error) {
	return f.runsSince, nil
}
func (f *fakeAutoRepo) ListRuns(_ context.Context, _ string, _ string, filter dautomation.RunFilter, _ dpolicy.ReadScope, page pagination.PageRequest) ([]dautomation.Run, int64, error) {
	f.lastFilter = filter
	f.lastPage = page
	return []dautomation.Run{}, 0, nil
}

type fakeExecutor struct {
	calls   []string // action types executed, in order
	lastEvt devent.Event
	failOn  map[dautomation.ActionType]string
}

func (f *fakeExecutor) Execute(_ context.Context, _ *dautomation.Definition, action dautomation.Action, evt devent.Event) error {
	if msg, fail := f.failOn[action.Type]; fail {
		f.calls = append(f.calls, string(action.Type))
		return apperrors.Internal("%s", msg)
	}
	f.calls = append(f.calls, string(action.Type))
	f.lastEvt = evt
	return nil
}

// ---- helpers ----

func fieldCond(field string, op dautomation.ConditionOp, value any) dautomation.Condition {
	return dautomation.Condition{Type: "field", Field: field, Op: op, Value: mustRaw(value)}
}

func mustRaw(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}

func transitionEvent(payload string) devent.Event {
	return devent.Event{
		ID:            "evt-1",
		TenantID:      "t1",
		Type:          devent.TypeTaskTransitioned,
		AggregateType: "task",
		AggregateID:   "task-1",
		Payload:       json.RawMessage(payload),
		OccurredAt:    time.Now().UTC(),
	}
}

func autoDef(key string, conds []dautomation.Condition) dautomation.Definition {
	return dautomation.Definition{
		ID:         "auto-" + key,
		TenantID:   "t1",
		Key:        key,
		Name:       key,
		Enabled:    true,
		Trigger:    dautomation.TriggerSpec{Type: dautomation.TriggerWorkflowTransition},
		Conditions: conds,
		Actions: []dautomation.Action{
			{Type: dautomation.ActionAddTag, Config: json.RawMessage(`{"tag":"auto"}`)},
		},
	}
}

func newAutoService(def dautomation.Definition) (*appautomation.Service, *fakeAutoRepo, *fakeExecutor) {
	repo := &fakeAutoRepo{enabled: []dautomation.Definition{def}}
	exec := &fakeExecutor{}
	return appautomation.NewService(repo, policytest.AllowAll{}, exec), repo, exec
}

// ---- tests ----
// conditionsMatch and evalCondition are unexported; they are exercised through
// the exported HandleEvent entry point with fakes, as the worker invokes it.

func TestAutomationFieldEqualsMatchAndNoMatch(t *testing.T) {
	svc, repo, exec := newAutoService(autoDef("on_done", []dautomation.Condition{
		fieldCond("to_state", dautomation.OpEquals, "done"),
	}))

	// Matching payload -> one run, one action.
	if err := svc.HandleEvent(context.Background(), transitionEvent(`{"to_state":"done"}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(exec.calls) != 1 || exec.calls[0] != string(dautomation.ActionAddTag) {
		t.Fatalf("executor must run once for a matching event, got %v", exec.calls)
	}
	if len(repo.runOrder) != 1 {
		t.Fatalf("expected one run record, got %d", len(repo.runOrder))
	}

	// Non-matching payload -> no run, no action.
	svc2, repo2, exec2 := newAutoService(autoDef("on_done", []dautomation.Condition{
		fieldCond("to_state", dautomation.OpEquals, "done"),
	}))
	if err := svc2.HandleEvent(context.Background(), transitionEvent(`{"to_state":"in_progress"}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(exec2.calls) != 0 || len(repo2.runOrder) != 0 {
		t.Fatalf("no run must be created when the condition does not match: %v %v", exec2.calls, repo2.runOrder)
	}
}

func TestAutomationFieldOperators(t *testing.T) {
	cases := []struct {
		name    string
		cond    dautomation.Condition
		payload string
		want    bool
	}{
		{"not_equals matches", fieldCond("to_state", dautomation.OpNotEquals, "done"), `{"to_state":"open"}`, true},
		{"not_equals misses", fieldCond("to_state", dautomation.OpNotEquals, "done"), `{"to_state":"done"}`, false},
		{"numeric greater_than", fieldCond("story_points", dautomation.OpGreaterThan, 2), `{"story_points":5}`, true},
		{"numeric less_than", fieldCond("story_points", dautomation.OpLessThan, 2), `{"story_points":5}`, false},
		{"string contains", fieldCond("title", dautomation.OpContains, "login"), `{"title":"fix the login bug"}`, true},
		{"string contains miss", fieldCond("title", dautomation.OpContains, "logout"), `{"title":"fix the login bug"}`, false},
		{"in list", fieldCond("state_key", dautomation.OpIn, []string{"review", "done"}), `{"state_key":"review"}`, true},
		{"in list miss", fieldCond("state_key", dautomation.OpIn, []string{"review"}), `{"state_key":"open"}`, false},
		{"empty op", fieldCond("note", dautomation.OpEmpty, nil), `{"note":""}`, true},
		{"not_empty op", fieldCond("note", dautomation.OpNotEmpty, nil), `{"note":"hi"}`, true},
		{"not_empty on missing", fieldCond("note", dautomation.OpNotEmpty, nil), `{}`, false},
		{"nested dot path", fieldCond("issue.key", dautomation.OpEquals, "KAN-1"), `{"issue":{"key":"KAN-1"}}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo, exec := newAutoService(autoDef("cond", []dautomation.Condition{tc.cond}))
			if err := svc.HandleEvent(context.Background(), transitionEvent(tc.payload)); err != nil {
				t.Fatalf("HandleEvent failed: %v", err)
			}
			ran := len(repo.runOrder) == 1
			if ran != tc.want {
				t.Fatalf("run created = %v, want %v (executor calls %v)", ran, tc.want, exec.calls)
			}
		})
	}
}

func TestAutomationAndOrNotGroups(t *testing.T) {
	matchBoth := []dautomation.Condition{{
		Type: "and", Children: []dautomation.Condition{
			fieldCond("to_state", dautomation.OpEquals, "done"),
			fieldCond("priority", dautomation.OpEquals, "high"),
		},
	}}

	svc, repo, _ := newAutoService(autoDef("and_group", matchBoth))
	if err := svc.HandleEvent(context.Background(), transitionEvent(`{"to_state":"done","priority":"high"}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo.runOrder) != 1 {
		t.Fatalf("and-group with all children true must run")
	}

	svc2, repo2, _ := newAutoService(autoDef("and_group", matchBoth))
	if err := svc2.HandleEvent(context.Background(), transitionEvent(`{"to_state":"done","priority":"low"}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo2.runOrder) != 0 {
		t.Fatalf("and-group with one false child must not run")
	}

	orGroup := []dautomation.Condition{{
		Type: "or", Children: []dautomation.Condition{
			fieldCond("to_state", dautomation.OpEquals, "done"),
			fieldCond("priority", dautomation.OpEquals, "high"),
		},
	}}
	svc3, repo3, _ := newAutoService(autoDef("or_group", orGroup))
	if err := svc3.HandleEvent(context.Background(), transitionEvent(`{"to_state":"open","priority":"high"}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo3.runOrder) != 1 {
		t.Fatalf("or-group with one true child must run")
	}

	svc4, repo4, _ := newAutoService(autoDef("or_group", orGroup))
	if err := svc4.HandleEvent(context.Background(), transitionEvent(`{"to_state":"open","priority":"low"}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo4.runOrder) != 0 {
		t.Fatalf("or-group with all false children must not run")
	}

	notGroup := []dautomation.Condition{{
		Type: "not", Children: []dautomation.Condition{
			fieldCond("to_state", dautomation.OpEquals, "cancelled"),
		},
	}}
	svc5, repo5, _ := newAutoService(autoDef("not_group", notGroup))
	if err := svc5.HandleEvent(context.Background(), transitionEvent(`{"to_state":"in_progress"}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo5.runOrder) != 1 {
		t.Fatalf("not-group over a false child must run")
	}

	svc6, repo6, _ := newAutoService(autoDef("not_group", notGroup))
	if err := svc6.HandleEvent(context.Background(), transitionEvent(`{"to_state":"cancelled"}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo6.runOrder) != 0 {
		t.Fatalf("not-group over a true child must not run")
	}
}

func TestAutomationTagPresentAssigneeIsStateIn(t *testing.T) {
	cases := []struct {
		name    string
		cond    dautomation.Condition
		payload string
		want    bool
	}{
		{
			"tag present",
			dautomation.Condition{Type: "tag_present", Value: mustRaw("urgent")},
			`{"tags":["urgent","backend"]}`, true,
		},
		{
			"tag missing",
			dautomation.Condition{Type: "tag_present", Value: mustRaw("customer")},
			`{"tags":["urgent","backend"]}`, false,
		},
		{
			"tags absent entirely",
			dautomation.Condition{Type: "tag_present", Value: mustRaw("urgent")},
			`{}`, false,
		},
		{
			"assignee matches",
			dautomation.Condition{Type: "assignee_is", Value: mustRaw("u1")},
			`{"assignee_ids":["u1","u2"]}`, true,
		},
		{
			"assignee differs",
			dautomation.Condition{Type: "assignee_is", Value: mustRaw("u9")},
			`{"assignee_ids":["u1"]}`, false,
		},
		{
			"state in set",
			dautomation.Condition{Type: "state_in", Value: mustRaw([]string{"review", "done"})},
			`{"state_key":"review"}`, true,
		},
		{
			"state not in set",
			dautomation.Condition{Type: "state_in", Value: mustRaw([]string{"done"})},
			`{"state_key":"review"}`, false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo, _ := newAutoService(autoDef("c", []dautomation.Condition{tc.cond}))
			if err := svc.HandleEvent(context.Background(), transitionEvent(tc.payload)); err != nil {
				t.Fatalf("HandleEvent failed: %v", err)
			}
			if got := len(repo.runOrder) == 1; got != tc.want {
				t.Fatalf("run created = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAutomationNoConditionsMatchesEverything(t *testing.T) {
	svc, repo, exec := newAutoService(autoDef("always", nil))
	if err := svc.HandleEvent(context.Background(), transitionEvent(`{}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo.runOrder) != 1 || len(exec.calls) != 1 {
		t.Fatalf("automation without conditions must run for every matching trigger")
	}
}

func TestAutomationLoopProtection(t *testing.T) {
	svc, repo, exec := newAutoService(autoDef("auto1", nil))

	// An event produced by this automation itself must not run its actions,
	// and the stop must be recorded.
	if err := svc.HandleEvent(context.Background(),
		transitionEvent(`{"_automation":"auto1"}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(exec.calls) != 0 {
		t.Fatalf("automation must not re-trigger on its own event (loop protection)")
	}
	assertStopped(t, repo, `"auto1"`)
	repo.runOrder = nil

	// Event from a different automation still triggers.
	if err := svc.HandleEvent(context.Background(),
		transitionEvent(`{"_automation":"auto2"}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo.runOrder) != 1 || len(exec.calls) != 1 {
		t.Fatalf("event from another automation must trigger normally")
	}
}

func assertStopped(t *testing.T, repo *fakeAutoRepo, names ...string) {
	t.Helper()
	if len(repo.runOrder) != 1 {
		t.Fatalf("recorded runs = %d, want 1 stopped run", len(repo.runOrder))
	}
	run := repo.runs[repo.runOrder[0]]
	if run.Status != "failed" || run.FinishedAt == nil || run.ActionsRun != 0 {
		t.Errorf("stopped run = %+v", run)
	}
	for _, name := range append(names, "loop protection") {
		if !strings.Contains(run.Error, name) {
			t.Errorf("reason %q does not contain %s", run.Error, name)
		}
	}
}

func TestAutomationChainStopsAtMaxDepth(t *testing.T) {
	event := func(depth int) devent.Event {
		return transitionEvent(fmt.Sprintf(`{"_automation":"prev","_automation_root":"root","_automation_depth":%d}`, depth))
	}
	svc, repo, exec := newAutoService(autoDef("auto1", nil))
	if err := svc.HandleEvent(context.Background(), event(appautomation.MaxChainDepth-1)); err != nil {
		t.Fatal(err)
	}
	if len(exec.calls) != 1 {
		t.Fatalf("actions below the limit = %d, want 1", len(exec.calls))
	}
	repo.runOrder = nil
	if err := svc.HandleEvent(context.Background(), event(appautomation.MaxChainDepth)); err != nil {
		t.Fatal(err)
	}
	if len(exec.calls) != 1 {
		t.Fatal("a rule ran beyond the limit")
	}
	assertStopped(t, repo, `"auto1"`, `"prev"`, `"root"`)

	// A rule whose conditions do not match was never going to run.
	svc, repo, _ = newAutoService(autoDef("auto1", []dautomation.Condition{
		{Type: "field", Field: "to_state", Op: dautomation.OpEquals, Value: json.RawMessage(`"done"`)}}))
	if err := svc.HandleEvent(context.Background(), event(appautomation.MaxChainDepth)); err != nil {
		t.Fatal(err)
	}
	if len(repo.runOrder) != 0 {
		t.Error("recorded a stop for a rule that does not match")
	}
}

func TestAutomationRateLimit(t *testing.T) {
	def := autoDef("rate_limited", nil)
	def.Policy = dautomation.ExecutionPolicy{MaxRunsPerHour: 2, StopOnActionError: true}
	svc, repo, exec := newAutoService(def)

	repo.runsSince = 2 // already at the cap
	if err := svc.HandleEvent(context.Background(), transitionEvent(`{}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo.runOrder) != 0 {
		t.Fatalf("rate limit must skip execution when runs >= max_runs_per_hour")
	}

	repo.runsSince = 1 // below the cap
	if err := svc.HandleEvent(context.Background(), transitionEvent(`{}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo.runOrder) != 1 || len(exec.calls) != 1 {
		t.Fatalf("automation below the cap must run")
	}
}

func TestAutomationRunRecordLifecycle(t *testing.T) {
	svc, repo, exec := newAutoService(autoDef("lifecycle", nil))
	before := time.Now().UTC().Add(-time.Second)
	if err := svc.HandleEvent(context.Background(), transitionEvent(`{}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo.runOrder) != 1 {
		t.Fatalf("expected exactly one run")
	}
	run := repo.runs[repo.runOrder[0]]
	if run.Status != "completed" {
		t.Errorf("run status = %q, want completed", run.Status)
	}
	if run.ActionsRun != 1 {
		t.Errorf("actions_run = %d, want 1", run.ActionsRun)
	}
	if run.FinishedAt == nil || run.FinishedAt.Before(before) {
		t.Errorf("finished_at must be set: %v", run.FinishedAt)
	}
	if run.TriggerEvent != devent.TypeTaskTransitioned {
		t.Errorf("trigger_event = %q, want task.transitioned", run.TriggerEvent)
	}
	if run.AutomationID != "auto-lifecycle" {
		t.Errorf("automation_id = %q", run.AutomationID)
	}
	if exec.lastEvt.ID != "evt-1" {
		t.Errorf("executor must receive the triggering event")
	}
}

func TestAutomationActionFailureMarksRunFailed(t *testing.T) {
	def := autoDef("failing", nil)
	def.Actions = []dautomation.Action{
		{Type: dautomation.ActionAddTag, Config: json.RawMessage(`{"tag_key":"bug"}`)},
		{Type: dautomation.ActionCreateComment},
	}
	def.Policy = dautomation.ExecutionPolicy{}
	repo := &fakeAutoRepo{enabled: []dautomation.Definition{def}}
	exec := &fakeExecutor{failOn: map[dautomation.ActionType]string{
		dautomation.ActionAddTag: "boom",
	}}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, exec)

	if err := svc.HandleEvent(context.Background(), transitionEvent(`{}`)); err != nil {
		t.Fatalf("HandleEvent must not fail: HandleEvent itself returns nil, got %v", err)
	}
	run := repo.runs[repo.runOrder[0]]
	if run.Status != "failed" {
		t.Fatalf("run status = %q, want failed", run.Status)
	}
	if !strings.Contains(run.Error, "boom") {
		t.Errorf("run error should carry the failure message, got %q", run.Error)
	}
	// Without stop_on_action_error the remaining action still runs.
	if len(exec.calls) != 2 {
		t.Errorf("both actions should be attempted, got %v", exec.calls)
	}
	if run.ActionsRun != 1 {
		t.Errorf("only the successful action counts, got %d", run.ActionsRun)
	}
}

func TestAutomationStopOnActionError(t *testing.T) {
	def := autoDef("stop_on_error", nil)
	def.Actions = []dautomation.Action{
		{Type: dautomation.ActionAddTag, Config: json.RawMessage(`{"tag_key":"bug"}`)},
		{Type: dautomation.ActionCreateComment},
	}
	def.Policy = dautomation.ExecutionPolicy{StopOnActionError: true}
	repo := &fakeAutoRepo{enabled: []dautomation.Definition{def}}
	exec := &fakeExecutor{failOn: map[dautomation.ActionType]string{
		dautomation.ActionAddTag: "stop here",
	}}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, exec)

	if err := svc.HandleEvent(context.Background(), transitionEvent(`{}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(exec.calls) != 1 {
		t.Fatalf("stop_on_action_error must halt remaining actions, got %v", exec.calls)
	}
	run := repo.runs[repo.runOrder[0]]
	if run.Status != "failed" {
		t.Errorf("run status = %q, want failed", run.Status)
	}
}

func TestAutomationTriggerMatching(t *testing.T) {
	// workflow_transition triggers on task.transitioned only.
	svc, repo, _ := newAutoService(autoDef("tr", nil))
	if err := svc.HandleEvent(context.Background(), transitionEvent(`{}`)); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo.runOrder) != 1 {
		t.Fatalf("workflow_transition must fire on task.transitioned")
	}

	svc2, repo2, _ := newAutoService(autoDef("tr", nil))
	evt := transitionEvent(`{}`)
	evt.Type = devent.TypeTaskCreated
	if err := svc2.HandleEvent(context.Background(), evt); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo2.runOrder) != 0 {
		t.Fatalf("workflow_transition must not fire on task.created")
	}

	// task_assigned trigger fires on task.assigned.
	def := autoDef("assigned", nil)
	def.Trigger = dautomation.TriggerSpec{Type: dautomation.TriggerTaskAssigned}
	svc3, repo3, _ := newAutoService(def)
	evt3 := transitionEvent(`{}`)
	evt3.Type = devent.TypeTaskAssigned
	if err := svc3.HandleEvent(context.Background(), evt3); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo3.runOrder) != 1 {
		t.Fatalf("task_assigned must fire on task.assigned")
	}

	evt3b := transitionEvent(`{}`)
	evt3b.Type = devent.TypeTaskUpdated
	svc4, repo4, _ := newAutoService(def)
	if err := svc4.HandleEvent(context.Background(), evt3b); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(repo4.runOrder) != 0 {
		t.Fatalf("task_assigned must not fire on task.updated")
	}
}

func TestAutomationCreateValidatesInput(t *testing.T) {
	repo := &fakeAutoRepo{}
	exec := &fakeExecutor{}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, exec)
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "u1", TenantID: "t1", Type: appctx.ActorHuman,
	})

	base := appautomation.CreateInput{
		Key:     "auto_ok",
		Name:    "Auto",
		Enabled: true,
		Trigger: dautomation.TriggerSpec{Type: dautomation.TriggerWorkflowTransition},
		Actions: []dautomation.Action{{Type: dautomation.ActionAddTag, Config: json.RawMessage(`{"tag_key":"bug"}`)}},
	}

	if _, err := svc.Create(ctx, base); err != nil {
		t.Fatalf("valid create failed: %v", err)
	}

	cases := []struct {
		name        string
		keyOverride string // empty keeps a unique valid key
		mutate      func(in appautomation.CreateInput) appautomation.CreateInput
		code        apperrors.Code
	}{
		{"bad key", "Not A Key", nil, apperrors.CodeValidation},
		{"missing name", "", func(in appautomation.CreateInput) appautomation.CreateInput {
			in.Name = ""
			return in
		}, apperrors.CodeValidation},
		{"unknown trigger", "", func(in appautomation.CreateInput) appautomation.CreateInput {
			in.Trigger = dautomation.TriggerSpec{Type: "turbo_reactor"}
			return in
		}, apperrors.CodeValidation},
		{"no actions", "", func(in appautomation.CreateInput) appautomation.CreateInput {
			in.Actions = nil
			return in
		}, apperrors.CodeValidation},
		{"unknown action", "", func(in appautomation.CreateInput) appautomation.CreateInput {
			in.Actions = []dautomation.Action{{Type: "self_destruct"}}
			return in
		}, apperrors.CodeValidation},
		{"unknown condition type", "", func(in appautomation.CreateInput) appautomation.CreateInput {
			in.Conditions = []dautomation.Condition{{Type: "quantum_flux"}}
			return in
		}, apperrors.CodeValidation},
		{"group condition without children", "", func(in appautomation.CreateInput) appautomation.CreateInput {
			in.Conditions = []dautomation.Condition{{Type: "and"}}
			return in
		}, apperrors.CodeValidation},
		{"field condition without field", "", func(in appautomation.CreateInput) appautomation.CreateInput {
			in.Conditions = []dautomation.Condition{{Type: "field", Op: dautomation.OpEquals}}
			return in
		}, apperrors.CodeValidation},
		{"routing rule without recipients", "", func(in appautomation.CreateInput) appautomation.CreateInput {
			in.Policy = &dautomation.ExecutionPolicy{
				AlertRouting: []dautomation.AlertRoute{{Priorities: []string{"high"}}},
			}
			return in
		}, apperrors.CodeValidation},
		{"routing catch-all before another enabled rule", "", func(in appautomation.CreateInput) appautomation.CreateInput {
			in.Policy = &dautomation.ExecutionPolicy{
				AlertRouting: []dautomation.AlertRoute{
					{Recipients: []string{"a1000000-0000-4000-8000-000000000001"}},
					{Priorities: []string{"high"}, Recipients: []string{"a1000000-0000-4000-8000-000000000002"}},
				},
			}
			return in
		}, apperrors.CodeValidation},
		{"too many routing rules", "", func(in appautomation.CreateInput) appautomation.CreateInput {
			in.Policy = &dautomation.ExecutionPolicy{
				AlertRouting: make([]dautomation.AlertRoute, dautomation.MaxAlertRoutingRules+1),
			}
			return in
		}, apperrors.CodeValidation},
		{"routing recipient is not a UUID", "", func(in appautomation.CreateInput) appautomation.CreateInput {
			in.Policy = &dautomation.ExecutionPolicy{
				AlertRouting: []dautomation.AlertRoute{{Priorities: []string{"high"}, Recipients: []string{"nope"}}},
			}
			return in
		}, apperrors.CodeValidation},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			if tc.mutate != nil {
				in = tc.mutate(in)
			}
			// Keep the key valid so each case fails on its own dimension,
			// except the bad-key case which must fail key validation itself.
			if tc.keyOverride != "" {
				in.Key = tc.keyOverride
			} else {
				in.Key = "auto_" + strings.ReplaceAll(strings.ReplaceAll(tc.name, " ", "_"), "-", "_")
			}
			_, err := svc.Create(ctx, in)
			if !apperrors.Is(err, tc.code) {
				t.Fatalf("expected %s error, got %v", tc.code, err)
			}
		})
	}
}
