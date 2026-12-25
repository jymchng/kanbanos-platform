package integration

import (
	"testing"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

// TestTransitionActionsAuthorization checks caller-supplied transition actions
// with the seeded roles and stored cards. scout is an agent_worker (transition
// and comment, no edit or assign); bob is a member and holds all of them.
func TestTransitionActionsAuthorization(t *testing.T) {
	ctx, store := requireDatabase(t)
	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	svc := apptask.NewService(postgres.NewTaskRepo(store), appworkflow.NewService(postgres.NewWorkflowRepo(store)),
		apptask.NewTaskTypeService(postgres.NewTaskTypeRepo(store), policies), policies,
		postgres.NewOutboxPublisher(store), store, nil)
	scout := appctx.WithIdentity(ctx, appctx.IdentityContext{
		ID: "a2000000-0000-4000-8000-000000000002", TenantID: seedTenantID, Type: appctx.ActorAgent})
	bob := appctx.WithIdentity(ctx, appctx.IdentityContext{
		ID: "a1000000-0000-4000-8000-000000000002", TenantID: seedTenantID, Type: appctx.ActorHuman})

	_, ids := fixtureBoard(t, ctx, store, 4)
	card, other, blocker, done := ids[0], ids[1], ids[2], ids[3]
	for _, taskID := range ids {
		mustExec(ctx, t, store, `INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state)
			VALUES ($1,$2,'software_dev',1,$3,'backlog')`, id.NewID(), seedTenantID, taskID)
	}
	// blocker blocks card, so card may not block blocker.
	if _, err := svc.CreateRelationship(bob, seedTenantID, apptask.CreateRelationshipInput{
		FromTaskID: blocker, ToTaskID: card, TypeKey: "blocks"}); err != nil {
		t.Fatal(err)
	}
	foreign := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id)
		VALUES ($1,'a0000000-0000-4000-8000-000000000002','b0000000-0000-4000-8000-000000000002',990001,'task','Other tenant','research',1,'proposed','test')`, foreign)
	cleanupTask(t, ctx, store, foreign)

	setTitle := dworkflow.PostTransitionAction{Type: "set_fields", Fields: map[string]any{"title": "Changed"}}
	assign := dworkflow.PostTransitionAction{Type: "assign", AssigneeIDs: []string{seedHumanID}}
	link := func(to, linkType string) dworkflow.PostTransitionAction {
		return dworkflow.PostTransitionAction{Type: "create_link", ToTaskID: to, LinkType: linkType}
	}
	for _, tc := range []struct {
		name   string
		member bool
		action dworkflow.PostTransitionAction
		want   apperrors.Code
	}{
		{"agent sets fields", false, setTitle, apperrors.CodeForbidden},
		{"agent assigns", false, assign, apperrors.CodeForbidden},
		{"agent links", false, link(other, "blocks"), apperrors.CodeForbidden},
		{"member links to another tenant", true, link(foreign, "blocks"), apperrors.CodeNotFound},
		{"member closes a cycle", true, link(blocker, "blocks"), apperrors.CodeValidation},
		{"member uses an unknown type", true, link(other, "made_up"), apperrors.CodeValidation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			who := scout
			if tc.member {
				who = bob
			}
			_, err := svc.Transition(who, seedTenantID, card, apptask.TransitionInput{
				TransitionKey: "ready_it", Actions: []dworkflow.PostTransitionAction{tc.action}})
			if !apperrors.Is(err, tc.want) {
				t.Errorf("err = %v, want %s", err, tc.want)
			}
			after, err := svc.Get(ctx, seedTenantID, card)
			if err != nil {
				t.Fatal(err)
			}
			links, err := svc.ListRelationships(ctx, seedTenantID, card)
			if err != nil {
				t.Fatal(err)
			}
			if after.StateKey != "backlog" || after.Version != 1 || after.Title == "Changed" || len(after.AssigneeIDs) != 0 || len(links) != 1 {
				t.Errorf("refused transition changed the card: state=%s version=%d title=%q assignees=%v links=%d",
					after.StateKey, after.Version, after.Title, after.AssigneeIDs, len(links))
				// Put the card back so the next case starts clean.
				mustExec(ctx, t, store, `UPDATE tasks SET state_key='backlog', version=1, title='Fixture', assignee_ids='[]' WHERE id=$1`, card)
				mustExec(ctx, t, store, `DELETE FROM task_relationships WHERE from_task_id=$1`, card)
			}
		})
	}

	t.Run("agent comments", func(t *testing.T) {
		if _, err := svc.Transition(scout, seedTenantID, other, apptask.TransitionInput{TransitionKey: "ready_it",
			Actions: []dworkflow.PostTransitionAction{{Type: "comment", Body: "ready"}}}); err != nil {
			t.Error(err)
		}
	})
	t.Run("member runs every kind", func(t *testing.T) {
		got, err := svc.Transition(bob, seedTenantID, done, apptask.TransitionInput{TransitionKey: "ready_it",
			Actions: []dworkflow.PostTransitionAction{setTitle, assign, link(other, "blocks")}})
		if err != nil {
			t.Fatal(err)
		}
		links, _ := svc.ListRelationships(ctx, seedTenantID, done)
		if got.Title != "Changed" || len(got.AssigneeIDs) != 1 || len(links) != 1 {
			t.Errorf("title=%q assignees=%v links=%d", got.Title, got.AssigneeIDs, len(links))
		}
	})
}
