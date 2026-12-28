package integration

import (
	"context"
	"syscall"
	"testing"
	"time"

	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	apptask "github.com/kanbanos/platform/internal/application/task"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
)

// TestAssigneesOfANewCardAreTold runs the real worker on cards that are created
// with assignees, in a tenant that limits reading.
func TestAssigneesOfANewCardAreTold(t *testing.T) {
	r := newMessageRig(t)
	r.limit(t, true)
	person := func(memberships ...[3]string) (context.Context, string) {
		as := r.destinations.as(t, memberships...)
		idn, _ := appctx.IdentityFrom(as)
		return as, idn.ID
	}
	author, authorID := person([3]string{"tenant", "", "tenant_admin"})
	_, second := person([3]string{"hierarchy_node", projectNode, "member"})
	_, third := person([3]string{"hierarchy_node", projectNode, "member"})

	// The agent listens to assignments.
	agent := seededCtx(r.ctx, seedAgentID, appctx.ActorAgent)
	mustExec(r.ctx, t, r.store, `INSERT INTO memberships (id, tenant_id, identity_id, resource_type, resource_id, role_keys)
		VALUES (gen_random_uuid(),$1,$2,'board',$3,'["viewer"]')`, seedTenantID, seedAgentID, r.second)
	t.Cleanup(func() {
		_, _ = r.store.Exec(context.Background(), `DELETE FROM memberships WHERE identity_id=$1 AND resource_id=$2`, seedAgentID, r.second)
	})
	events := appagentevents.NewService(postgres.NewAgentEventRepo(r.store), r.policy)
	sub, err := events.Create(agent, seedTenantID, appagentevents.CreateInput{Name: "assigned", EventTypes: []string{devent.TypeTaskAssigned}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = r.store.Exec(context.Background(), `DELETE FROM agent_event_subscriptions WHERE id=$1`, sub.ID)
	})

	const title, made = "destination check new", "destination check made by a rule"
	comment := assignmentRule(r.ctx, t, r.store, title, `{"type":"create_comment","config":{"body":"hello"}}`)
	create := assignmentRule(r.ctx, t, r.store, title,
		`{"type":"create_task","config":{"title":"`+made+`","type_key":"task","board_id":"`+r.second+`","assignee_ids":["`+second+`"]}}`)

	stop := runWorker(r.ctx, t, buildWorker(r.ctx, t))
	defer stop(syscall.SIGTERM)
	newCard := func(title, board string, assignees ...string) *dtask.Task {
		t.Helper()
		card, err := r.tasks.Create(author, apptask.CreateInput{WorkspaceID: seedWorkspaceID, TypeKey: "task", Title: title,
			Priority: "medium", BoardID: optional(board), AssigneeIDs: assignees})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = r.store.Exec(context.Background(), `DELETE FROM notifications WHERE resource_id=$1`, card.ID)
			_, _ = r.store.Exec(context.Background(), `DELETE FROM domain_events WHERE aggregate_id=$1`, card.ID)
		})
		return card
	}
	consumed := func(card string) {
		t.Helper()
		waitFor(t, 30*time.Second, "the worker to handle the card's events", func() bool {
			return scalar[int](r.ctx, t, r.store, `SELECT count(*)::int FROM domain_events WHERE aggregate_id=$1 AND published_at IS NULL`, card) == 0
		})
	}
	told := func(when, card string, want map[string]int) {
		t.Helper()
		consumed(card)
		for who, n := range want {
			if got := scalar[int](r.ctx, t, r.store, `SELECT count(*)::int FROM notifications WHERE resource_id=$1 AND recipient_id=$2`, card, who); got != n {
				t.Errorf("%s: %s has %d notifications, want %d", when, who, got, n)
			}
		}
	}

	card := newCard(title, r.second, r.reader, seedAgentID, authorID)
	told("created", card.ID, map[string]int{r.reader: 1, seedAgentID: 1, authorID: 0, second: 0})
	if page, err := events.Events(agent, seedTenantID, sub.ID, -1, 10); err != nil || len(page.Events) == 0 || page.Events[0].AggregateID != card.ID {
		t.Errorf("the agent's subscription = %+v, %v, want the new card", page, err)
	}
	for what, rule := range map[string]string{"comment": comment, "create": create} {
		if got := scalar[string](r.ctx, t, r.store, `SELECT coalesce(string_agg(concat_ws(' ', status, nullif(error, '')), ', '), '') FROM automation_runs WHERE automation_id=$1`, rule); got != "completed" {
			t.Errorf("runs of the %s rule = %q, want one completed", what, got)
		}
	}

	// A card that a rule creates is announced like any other.
	ruleCard := scalar[string](r.ctx, t, r.store, `SELECT coalesce(max(id::text), '') FROM tasks WHERE title=$1`, made)
	told("created by a rule", ruleCard, map[string]int{second: 1})

	// Triage and later edits tell only those who are new.
	batch, err := r.tasks.Triage(author, seedTenantID, apptask.TriageInput{Action: dtask.TriageActionAssign, TaskIDs: []string{card.ID}, AssigneeIDs: []string{r.reader, second}})
	if err != nil || batch.Succeeded != 1 {
		t.Fatalf("triage = %+v, %v", batch, err)
	}
	told("triaged", card.ID, map[string]int{r.reader: 1, second: 1})
	everybody := []string{r.reader, second, third}
	if _, err := r.tasks.Update(author, seedTenantID, card.ID, dtask.UpdateInput{AssigneeIDs: &everybody, ExpectedVersion: batch.Results[0].Task.Version}); err != nil {
		t.Fatal(err)
	}
	told("edited", card.ID, map[string]int{r.reader: 1, second: 1, third: 1})

	accepted := newCard("destination check accepted", r.second, third)
	if batch, err := r.tasks.Triage(author, seedTenantID, apptask.TriageInput{Action: dtask.TriageActionAccept, TaskIDs: []string{accepted.ID}}); err != nil || batch.Succeeded != 1 {
		t.Fatalf("triage = %+v, %v", batch, err)
	}
	told("accepted", accepted.ID, map[string]int{third: 1})

	// The reader has no role on the website board.
	consumed(newCard("destination check secret", r.website, r.reader).ID)
	inbox := appnotification.NewService(postgres.NewNotificationRepo(r.store), r.policy)
	if counts, err := inbox.Counts(r.as, seedTenantID, r.reader); err != nil || counts.Total != 1 {
		t.Errorf("the reader's inbox = %+v, %v, want only the card they can read", counts, err)
	}
}
