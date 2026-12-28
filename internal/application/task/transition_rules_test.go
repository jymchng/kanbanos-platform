package task_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// rulePolicyRepo backs the real policy engine. Memberships and capabilities
// are keyed "tenant/identity", so nothing leaks between tenants unnoticed.
type rulePolicyRepo struct {
	apppolicy.Repository
	members map[string][]apppolicy.MembershipRow
	caps    map[string][]string
	capsErr error
}

func (r *rulePolicyRepo) MembershipsForIdentity(_ context.Context, tenant, who string) ([]apppolicy.MembershipRow, error) {
	return r.members[tenant+"/"+who], nil
}
func (r *rulePolicyRepo) RolesByKeys(_ context.Context, _ string, keys []string) ([]dpolicy.Role, error) {
	worker := []string{"transition", "archive", "restore"}
	perms := map[string][]string{"member": worker, "lead": worker, "contractor": worker,
		"approver": {"transition", "approve"}, "editor": {"transition", "edit"}, "viewer": {"view"}}
	var out []dpolicy.Role
	for _, k := range keys {
		if p, ok := perms[k]; ok {
			out = append(out, dpolicy.Role{Key: k, Permissions: p})
		}
	}
	return out, nil
}
func (r *rulePolicyRepo) ListRules(context.Context, string) ([]dpolicy.Rule, error) { return nil, nil }
func (r *rulePolicyRepo) Placement(_ context.Context, _ string, ref apppolicy.PlaceRef) (apppolicy.Placement, error) {
	at := apppolicy.Placement{BoardID: ref.BoardID}
	if ref.BoardID == "b1" {
		at.BoardNodePath = []string{"division", "team"}
	}
	return at, nil
}
func (r *rulePolicyRepo) ProfileCapabilities(_ context.Context, tenant, who string) ([]string, error) {
	return r.caps[tenant+"/"+who], r.capsErr
}

type ruleFixture struct {
	svc    *apptask.Service
	repo   *revertRepo
	wf     *revertWorkflows
	policy *rulePolicyRepo
}

// newRuleFixture is a card on board b1 in state, assigned to "assignee" and
// reported by "reporter". Every named identity below may transition it.
func newRuleFixture(state string, transitions ...dworkflow.Transition) *ruleFixture {
	tenantRole := func(role string) []apppolicy.MembershipRow {
		return []apppolicy.MembershipRow{{ResourceType: "tenant", RoleKeys: []string{role}}}
	}
	boardRole := func(board string) []apppolicy.MembershipRow {
		return append(tenantRole("member"), apppolicy.MembershipRow{ResourceType: "board", ResourceID: board, RoleKeys: []string{"lead"}})
	}
	nodeRole := func(node string) []apppolicy.MembershipRow {
		return append(tenantRole("member"), apppolicy.MembershipRow{ResourceType: "hierarchy_node", ResourceID: node, RoleKeys: []string{"lead"}})
	}
	pol := &rulePolicyRepo{
		members: map[string][]apppolicy.MembershipRow{
			"t1/member": tenantRole("member"), "t1/assignee": tenantRole("member"), "t1/reporter": tenantRole("member"),
			"t1/lead": tenantRole("lead"), "t1/contractor": tenantRole("contractor"), "t1/approver": tenantRole("approver"), "t1/editor": tenantRole("editor"),
			"t1/agent": tenantRole("member"), "t1/viewer": tenantRole("viewer"),
			"t1/lead-here": boardRole("b1"), "t1/lead-elsewhere": boardRole("b2"),
			"t1/lead-of-team": nodeRole("division"), "t1/lead-of-other-team": nodeRole("other"),
			// Known in t1 as a member; lead and capable only in t2.
			"t1/visitor": tenantRole("member"), "t2/visitor": tenantRole("lead"),
		},
		caps: map[string][]string{"t1/agent": {"code-review"}, "t2/visitor": {"code-review"}},
	}
	def := &dworkflow.Definition{ID: "cfg-1", TenantID: "t1", Key: "software_dev", Version: 1, Document: dworkflow.DefinitionDocument{
		Name: "W", InitialState: "backlog",
		States: []dworkflow.State{
			{Key: "backlog", Category: dworkflow.CategoryOpen, IsInitial: true},
			{Key: "doing", Category: dworkflow.CategoryActive},
			{Key: "done", Category: dworkflow.CategoryDone, IsTerminal: true},
			{Key: "cancelled", Category: dworkflow.CategoryCancelled, IsTerminal: true},
		},
		Transitions: transitions,
	}}
	task := &dtask.Task{ID: "task-1", TenantID: "t1", WorkspaceID: "w1", BoardID: ptr("b1"), Title: "Card",
		WorkflowKey: "software_dev", StateKey: state, Version: 1, AssigneeIDs: []string{"assignee"}, ReporterID: "reporter", CreatorID: "creator"}
	f := &ruleFixture{policy: pol, repo: &revertRepo{fakeTaskRepo: &fakeTaskRepo{}, task: task},
		wf: &revertWorkflows{fakeWorkflows: &fakeWorkflows{def: def}}}
	f.svc = apptask.NewService(f.repo, f.wf, &fakeTaskTypes{}, apppolicy.NewService(pol), &fakeEvents{}, &passthroughTx{}, nil)
	return f
}

func as(who string) context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: who, TenantID: "t1", Type: appctx.ActorHuman})
}

func finish(rules ...dworkflow.TransitionRule) dworkflow.Transition {
	return dworkflow.Transition{Key: "finish", FromKey: "backlog", ToKey: "done", Rules: rules}
}

func allow(kind dworkflow.RuleType, values ...string) dworkflow.TransitionRule {
	return dworkflow.TransitionRule{Effect: dworkflow.RuleAllow, Type: kind, Values: values}
}

func deny(kind dworkflow.RuleType, values ...string) dworkflow.TransitionRule {
	return dworkflow.TransitionRule{Effect: dworkflow.RuleDeny, Type: kind, Values: values}
}

// wantDenied checks for the explainable Forbidden error and an untouched card.
func (f *ruleFixture) wantDenied(t *testing.T, err error, state, reason string) {
	t.Helper()
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperrors.CodeForbidden {
		t.Fatalf("err = %v, want forbidden", err)
	}
	got, _ := appErr.Details["reason"].(string)
	if !strings.Contains(got, reason) || !strings.Contains(appErr.Message, got) {
		t.Errorf("message %q, reason %q, want it to contain %q", appErr.Message, got, reason)
	}
	if f.repo.task.StateKey != state || len(f.wf.recorded) != 0 {
		t.Errorf("a denied move changed the card: state %q, history %+v", f.repo.task.StateKey, f.wf.recorded)
	}
}

// TestTransitionRulesPerKind runs Transition and the listing side by side:
// what the listing says is what executing the transition does.
func TestTransitionRulesPerKind(t *testing.T) {
	withPermission := finish()
	withPermission.RequiredPermissions = []string{"approve"}
	both := finish(deny(dworkflow.RuleAssignee))
	both.RequiredPermissions = []string{"approve"}

	cases := []struct {
		name, who  string
		transition dworkflow.Transition
		denied     string // expected reason; empty means allowed
	}{
		{"no rules", "member", finish(), ""},
		{"allow role held", "lead", finish(allow(dworkflow.RuleRole, "lead")), ""},
		{"allow role not held", "member", finish(allow(dworkflow.RuleRole, "lead")), "allowed only for role lead"},
		{"allow role held on this board", "lead-here", finish(allow(dworkflow.RuleRole, "lead")), ""},
		{"allow role held on another board", "lead-elsewhere", finish(allow(dworkflow.RuleRole, "lead")), "allowed only for role lead"},
		{"allow role held on the node above the board's owner", "lead-of-team", finish(allow(dworkflow.RuleRole, "lead")), ""},
		{"deny role held on the node above the board's owner", "lead-of-team", finish(deny(dworkflow.RuleRole, "lead")), "denied for role lead"},
		{"allow role held on another node", "lead-of-other-team", finish(allow(dworkflow.RuleRole, "lead")), "allowed only for role lead"},
		{"allow role held in another tenant", "visitor", finish(allow(dworkflow.RuleRole, "lead")), "allowed only for role lead"},
		{"deny role held", "contractor", finish(deny(dworkflow.RuleRole, "contractor")), "denied for role contractor"},
		{"deny role not held", "member", finish(deny(dworkflow.RuleRole, "contractor")), ""},
		{"allow assignee", "assignee", finish(allow(dworkflow.RuleAssignee)), ""},
		{"allow assignee, is not", "member", finish(allow(dworkflow.RuleAssignee)), "allowed only for assignees"},
		{"deny assignee", "assignee", finish(deny(dworkflow.RuleAssignee)), "denied for assignees"},
		{"allow reporter", "reporter", finish(allow(dworkflow.RuleReporter)), ""},
		{"allow reporter, is not", "assignee", finish(allow(dworkflow.RuleReporter)), "allowed only for the reporter"},
		{"deny reporter", "reporter", finish(deny(dworkflow.RuleReporter)), "denied for the reporter"},
		{"allow capability", "agent", finish(allow(dworkflow.RuleCapability, "code-review")), ""},
		{"allow capability, has none", "member", finish(allow(dworkflow.RuleCapability, "code-review")), "allowed only for capability code-review"},
		{"capability of another tenant", "visitor", finish(allow(dworkflow.RuleCapability, "code-review")), "allowed only for capability code-review"},
		{"deny capability", "agent", finish(deny(dworkflow.RuleCapability, "code-review")), "denied for capability code-review"},
		{"deny wins over allow", "assignee", finish(allow(dworkflow.RuleRole, "member"), deny(dworkflow.RuleAssignee)), "denied for assignees"},
		{"required permission held", "approver", withPermission, ""},
		{"required permission missing", "member", withPermission, "requires permission approve"},
		{"rules and permission, permission missing", "member", both, "requires permission approve"},
		{"an allow rule grants no permission", "viewer", finish(allow(dworkflow.RuleRole, "viewer")), `grants "transition"`},
		{"unknown kind in a stored document", "lead", finish(allow("moon_phase")), "unknown rule type"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newRuleFixture("backlog", tc.transition)
			list, err := f.svc.TransitionsFor(as(tc.who), "t1", "task-1")
			if err != nil || len(list) != 1 {
				t.Fatalf("TransitionsFor = %+v, %v; a denied transition must stay listed", list, err)
			}
			if list[0].Allowed != (tc.denied == "") || !strings.Contains(list[0].DeniedReason, tc.denied) {
				t.Errorf("listed allowed=%v reason=%q, want reason %q", list[0].Allowed, list[0].DeniedReason, tc.denied)
			}
			_, err = f.svc.Transition(as(tc.who), "t1", "task-1", apptask.TransitionInput{TransitionKey: "finish"})
			if tc.denied == "" {
				if err != nil || f.repo.task.StateKey != "done" {
					t.Fatalf("err = %v, state %q, want done", err, f.repo.task.StateKey)
				}
				return
			}
			if tc.who == "viewer" {
				// The action permission itself fails, as it did before rules.
				if !apperrors.Is(err, apperrors.CodeForbidden) || strings.Contains(err.Error(), "finish") {
					t.Fatalf("err = %v, want the plain permission denial", err)
				}
				return
			}
			f.wantDenied(t, err, "backlog", tc.denied)
		})
	}
}

func TestTransitionRulesFailClosedWhenPolicyIsUnavailable(t *testing.T) {
	f := newRuleFixture("backlog", finish(allow(dworkflow.RuleRole, "lead")))
	f.policy.capsErr = errors.New("dial tcp 10.0.0.7: refused")
	_, err := f.svc.Transition(as("lead"), "t1", "task-1", apptask.TransitionInput{TransitionKey: "finish"})
	f.wantDenied(t, err, "backlog", "could not be read")
	if strings.Contains(err.Error(), "10.0.0.7") {
		t.Errorf("the denial leaks the internal error: %v", err)
	}

	// An enforcer without subject resolution cannot judge rules.
	f = newRuleFixture("backlog", finish(deny(dworkflow.RuleRole, "contractor")))
	svc := apptask.NewService(f.repo, f.wf, &fakeTaskTypes{}, &allowEnforcer{}, &fakeEvents{}, &passthroughTx{}, nil)
	_, err = svc.Transition(as("member"), "t1", "task-1", apptask.TransitionInput{TransitionKey: "finish"})
	f.wantDenied(t, err, "backlog", "cannot be evaluated")
}

func TestTransitionRuleDenialComesBeforeGuardsAndNamesNobody(t *testing.T) {
	tr := finish(allow(dworkflow.RuleAssignee), allow(dworkflow.RuleReporter))
	tr.RequiredFields = []string{"secret_field"}
	f := newRuleFixture("backlog", tr)
	f.repo.task.AssigneeIDs, f.repo.task.ReporterID = []string{"id-of-assignee"}, "id-of-reporter"
	_, err := f.svc.Transition(as("member"), "t1", "task-1", apptask.TransitionInput{TransitionKey: "finish"})
	f.wantDenied(t, err, "backlog", "allowed only for assignees")
	for _, secret := range []string{"secret_field", "id-of-assignee", "id-of-reporter"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the denial leaks %q: %v", secret, err)
		}
	}
}

func TestTransitionRulesTenantScoping(t *testing.T) {
	f := newRuleFixture("backlog", finish(allow(dworkflow.RuleRole, "lead")))
	// The other tenant's lead cannot see the card, let alone its rules.
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: "visitor", TenantID: "t2", Type: appctx.ActorHuman})
	if _, err := f.svc.Transition(ctx, "t2", "task-1", apptask.TransitionInput{TransitionKey: "finish"}); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("Transition from t2: err = %v, want not found", err)
	}
	if _, err := f.svc.TransitionsFor(ctx, "t2", "task-1"); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("TransitionsFor from t2: err = %v, want not found", err)
	}
	// A stranger to the tenant is told that, and nothing about the rules.
	list, err := f.svc.TransitionsFor(as("stranger"), "t1", "task-1")
	if err != nil || list[0].Allowed || strings.Contains(list[0].DeniedReason, "lead") {
		t.Errorf("stranger's listing = %+v, %v", list, err)
	}
	if _, err := f.svc.TransitionsFor(context.Background(), "t1", "task-1"); !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Errorf("without an identity: err = %v, want unauthorized", err)
	}
}

func TestCompleteTaskObeysTransitionRules(t *testing.T) {
	f := newRuleFixture("backlog", finish(allow(dworkflow.RuleRole, "lead")))
	_, err := f.svc.CompleteTask(as("member"), "t1", "task-1", apptask.CompleteInput{})
	f.wantDenied(t, err, "backlog", "allowed only for role lead")
	if _, err := f.svc.CompleteTask(as("lead"), "t1", "task-1", apptask.CompleteInput{}); err != nil {
		t.Fatal(err)
	}
}

func TestSystemActorPassesTransitionRules(t *testing.T) {
	tr := finish(allow(dworkflow.RuleRole, "lead"))
	tr.RequiredPermissions = []string{"approve"}
	f := newRuleFixture("backlog", tr)
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: "automation", TenantID: "t1", Type: appctx.ActorSystem})
	if _, err := f.svc.Transition(ctx, "t1", "task-1", apptask.TransitionInput{TransitionKey: "finish"}); err != nil {
		t.Fatalf("a configured automation must pass: %v", err)
	}
}

func TestCancelObeysTransitionRules(t *testing.T) {
	leadOnly := dworkflow.Transition{Key: "abandon", FromKey: "backlog", ToKey: "cancelled", Rules: []dworkflow.TransitionRule{allow(dworkflow.RuleRole, "lead")}}
	f := newRuleFixture("backlog", leadOnly)
	_, err := f.svc.Cancel(as("member"), "t1", "task-1", apptask.CancelInput{Reason: "not needed"})
	f.wantDenied(t, err, "backlog", "allowed only for role lead")
	if _, err := f.svc.Cancel(as("lead"), "t1", "task-1", apptask.CancelInput{Reason: "not needed"}); err != nil {
		t.Fatal(err)
	}
	if f.wf.recorded[0].key != "abandon" {
		t.Errorf("history = %+v, want the configured key", f.wf.recorded)
	}

	// A second transition between the states that admits the caller is enough,
	// and history names the one that did.
	f = newRuleFixture("backlog", leadOnly, dworkflow.Transition{Key: "drop", FromKey: "backlog", ToKey: "cancelled"})
	if _, err := f.svc.Cancel(as("member"), "t1", "task-1", apptask.CancelInput{Reason: "not needed"}); err != nil {
		t.Fatal(err)
	}
	if f.wf.recorded[0].key != "drop" {
		t.Errorf("history = %+v, want drop", f.wf.recorded)
	}

	// From a state without a configured cancellation, archive is enough.
	f = newRuleFixture("doing", leadOnly)
	if _, err := f.svc.Cancel(as("member"), "t1", "task-1", apptask.CancelInput{Reason: "not needed"}); err != nil {
		t.Fatal(err)
	}
}

func TestLeavingCancelledObeysTransitionRules(t *testing.T) {
	resume := dworkflow.Transition{Key: "resume", FromKey: "cancelled", ToKey: "backlog", Rules: []dworkflow.TransitionRule{allow(dworkflow.RuleRole, "lead")}}
	operations := map[string]func(*ruleFixture, string) error{
		"reopen": func(f *ruleFixture, who string) error {
			_, err := f.svc.Reopen(as(who), "t1", "task-1", apptask.ReopenInput{Note: "needed again"})
			return err
		},
		"restore": func(f *ruleFixture, who string) error {
			_, err := f.svc.Restore(as(who), "t1", "task-1")
			return err
		},
		"transition": func(f *ruleFixture, who string) error {
			_, err := f.svc.Transition(as(who), "t1", "task-1", apptask.TransitionInput{TransitionKey: "resume", Note: "needed again"})
			return err
		},
	}
	for name, run := range operations {
		t.Run(name, func(t *testing.T) {
			f := newRuleFixture("cancelled", resume)
			at := f.repo.task.CreatedAt
			f.repo.task.CancelledAt, f.repo.task.CancelledFromState = &at, "backlog"
			f.wantDenied(t, run(f, "member"), "cancelled", "allowed only for role lead")

			// Both listed ways out (resume and the synthetic reopen) say so.
			list, err := f.svc.TransitionsFor(as("member"), "t1", "task-1")
			if err != nil || len(list) != 2 || list[0].Allowed || list[1].Allowed {
				t.Errorf("listing = %+v, %v, want two denied entries", list, err)
			}
			if err := run(f, "lead"); err != nil || f.repo.task.StateKey != "backlog" {
				t.Fatalf("lead: err = %v, state %q", err, f.repo.task.StateKey)
			}
		})
	}
}

func TestRevertObeysTransitionRules(t *testing.T) {
	gated := finish(allow(dworkflow.RuleRole, "lead"))
	start := dworkflow.Transition{Key: "start", FromKey: "backlog", ToKey: "doing"}
	revert := func(f *ruleFixture, who, target string) error {
		f.wf.history = []dworkflow.History{{ID: "h1", TaskID: "task-1", FromState: target, ToState: "backlog"}}
		_, err := f.svc.RevertState(as(who), "t1", "task-1", apptask.RevertInput{HistoryID: "h1", ExpectedVersion: 1, Reason: "wrong column"})
		return err
	}

	// backlog -> done is a gated transition: reverting may not replace it.
	f := newRuleFixture("backlog", gated, start)
	f.wantDenied(t, revert(f, "member", "done"), "backlog", "allowed only for role lead")
	if err := revert(f, "lead", "done"); err != nil {
		t.Fatal(err)
	}
	// Nor may it from a state with no transition to done at all.
	f = newRuleFixture("doing", gated, start)
	f.wantDenied(t, revert(f, "member", "done"), "doing", "allowed only for role lead")
	// Going back into a state nothing gates stays a plain repair.
	f = newRuleFixture("done", gated, start)
	if err := revert(f, "member", "backlog"); err != nil || f.repo.task.StateKey != "backlog" {
		t.Fatalf("err = %v, state %q", err, f.repo.task.StateKey)
	}
}

// Existing clients keep every field they read; the listing only adds two.
func TestTransitionsForIsAdditive(t *testing.T) {
	f := newRuleFixture("backlog", finish())
	list, err := f.svc.TransitionsFor(as("member"), "t1", "task-1")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(list[0])
	var got map[string]any
	_ = json.Unmarshal(raw, &got)
	if got["key"] != "finish" || got["from"] != "backlog" || got["to"] != "done" || got["to_terminal"] != true || got["allowed"] != true {
		t.Fatalf("listed transition = %s", raw)
	}
	for _, absent := range []string{"denied_reason", "rules"} {
		if _, ok := got[absent]; ok {
			t.Errorf("%s must be omitted: %s", absent, raw)
		}
	}
}

func TestCompleteTaskRefusesClosedCards(t *testing.T) {
	now := time.Now()
	for name, tc := range map[string]struct {
		close  func(*dtask.Task)
		reason string
	}{
		"cancelled": {func(t *dtask.Task) { t.CancelledAt = &now }, "the task is cancelled"},
		"archived":  {func(t *dtask.Task) { t.ArchivedAt = &now }, "the task is archived"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRuleFixture("backlog", finish())
			tc.close(f.repo.task)
			before := *f.repo.task
			// A note this long is what reopening asks for.
			_, err := f.svc.CompleteTask(as("member"), "t1", "task-1", apptask.CompleteInput{Note: "all done here"})
			if !apperrors.Is(err, apperrors.CodeInvalidTransition) || !strings.Contains(err.Error(), tc.reason) {
				t.Errorf("err = %v, want invalid_transition with %q", err, tc.reason)
			}
			if !reflect.DeepEqual(*f.repo.task, before) || len(f.wf.recorded) != 0 {
				t.Errorf("a refused completion changed the card: %+v", f.repo.task)
			}
			if _, err := f.svc.CompleteTask(as("viewer"), "t1", "task-1", apptask.CompleteInput{}); !apperrors.Is(err, apperrors.CodeForbidden) {
				t.Errorf("a viewer gets %v, want forbidden", err)
			}
		})
	}
}

func (*rulePolicyRepo) LimitsReading(context.Context, string) (bool, error) { return false, nil }
