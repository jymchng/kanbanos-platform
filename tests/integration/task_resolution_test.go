package integration

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/id"
)

// TestResolutionIsStored closes and reopens cards on every path and reads
// them back from PostgreSQL: the returned task alone proves nothing.
func TestResolutionIsStored(t *testing.T) {
	ctx, store := requireDatabase(t)
	ctx = appctx.WithIdentity(ctx, appctx.IdentityContext{ID: seedHumanID, TenantID: seedTenantID, Type: appctx.ActorHuman})
	workflows := appworkflow.NewService(postgres.NewWorkflowRepo(store))
	repo := postgres.NewTaskRepo(store)
	svc := apptask.NewService(repo, workflows, nil, apppolicy.NewService(postgres.NewPolicyRepo(store)),
		postgres.NewOutboxPublisher(store), store, nil)

	const (
		states = `{"key":"backlog","category":"open","is_initial":true},
			{"key":"done","category":"done","is_terminal":true}`
		transitions = `{"key":"finish","from":"backlog","to":"done"},{"key":"redo","from":"done","to":"backlog"}`
	)
	publish := func(states, transitions string) string {
		workflowID, key := id.NewID(), "resolution_"+id.NewID()[:8]
		if err := workflows.MaterializePublished(ctx, seedTenantID, workflowID, 1, json.RawMessage(
			`{"_key":"`+key+`","name":"R","initial_state":"backlog","states":[`+states+`],"transitions":[`+transitions+`]}`)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = store.Exec(c, `DELETE FROM workflow_definitions WHERE id=$1`, workflowID)
		})
		return key
	}
	full := publish(states+`,{"key":"cancelled","category":"cancelled","is_terminal":true}`,
		transitions+`,{"key":"drop","from":"backlog","to":"cancelled"}`)
	archiving := publish(states, transitions) // no cancelled state: cancelling archives

	type step func(taskID, original string) (*dtask.Task, error)
	move := func(key, resolution string, duplicate bool) step {
		return func(taskID, original string) (*dtask.Task, error) {
			in := apptask.TransitionInput{TransitionKey: key, Resolution: resolution, Note: "test note"}
			if duplicate {
				in.DuplicateOfTaskID = original
			}
			return svc.Transition(ctx, seedTenantID, taskID, in)
		}
	}
	complete := func(taskID, _ string) (*dtask.Task, error) {
		return svc.CompleteTask(ctx, seedTenantID, taskID, apptask.CompleteInput{})
	}
	cancel := func(taskID, _ string) (*dtask.Task, error) {
		return svc.Cancel(ctx, seedTenantID, taskID, apptask.CancelInput{Reason: "not needed"})
	}
	reopen := func(taskID, _ string) (*dtask.Task, error) {
		return svc.Reopen(ctx, seedTenantID, taskID, apptask.ReopenInput{Note: "needed again"})
	}
	restore := func(taskID, _ string) (*dtask.Task, error) { return svc.Restore(ctx, seedTenantID, taskID) }
	// revertFrom undoes the history entry that left state.
	revertFrom := func(state string) step {
		return func(taskID, _ string) (*dtask.Task, error) {
			entry := scalar[string](ctx, t, store, `SELECT id::text FROM workflow_transition_history
				WHERE task_id=$1 AND from_state=$2 ORDER BY at DESC LIMIT 1`, taskID, state)
			version := scalar[int](ctx, t, store, `SELECT version FROM tasks WHERE id=$1`, taskID)
			return svc.RevertState(ctx, seedTenantID, taskID, apptask.RevertInput{HistoryID: entry, ExpectedVersion: version, Reason: "wrong column"})
		}
	}
	triageDuplicate := func(taskID, original string) (*dtask.Task, error) {
		mustExec(ctx, t, store, `UPDATE tasks SET triage_state='pending' WHERE id=$1`, taskID)
		batch, err := svc.Triage(ctx, seedTenantID, apptask.TriageInput{Action: dtask.TriageActionDuplicate, TaskIDs: []string{taskID}, DuplicateOfTaskID: original})
		if err != nil {
			return nil, err
		}
		if batch.Failed > 0 {
			t.Fatalf("triage: %+v", batch.Results)
		}
		return batch.Results[0].Task, nil
	}
	archive := func(taskID, _ string) (*dtask.Task, error) {
		mustExec(ctx, t, store, `UPDATE tasks SET archived_at=now() WHERE id=$1`, taskID)
		return repo.Get(ctx, seedTenantID, taskID)
	}

	cases := []struct {
		name, workflow string
		steps          []step
		resolution     string // empty means open: no resolution and no date
		linked         bool
	}{
		{"transition, default", full, []step{move("finish", "", false)}, "completed", false},
		{"transition, chosen", full, []step{move("finish", "wont_do", false)}, "wont_do", false},
		{"transition, duplicate", full, []step{move("finish", "duplicate", true)}, "duplicate", true},
		{"transition to cancelled", full, []step{move("drop", "", false)}, "cancelled", false},
		{"complete", full, []step{complete}, "completed", false},
		{"cancel", full, []step{cancel}, "cancelled", false},
		{"cancel by archiving", archiving, []step{cancel}, "cancelled", false},
		{"revert into a closed state", full, []step{complete, move("redo", "", false), revertFrom("done")}, "completed", false},
		{"transition out of done", full, []step{move("finish", "duplicate", true), move("redo", "", false)}, "", false},
		{"revert out of done", full, []step{move("finish", "duplicate", true), revertFrom("backlog")}, "", false},
		{"reopen", full, []step{cancel, reopen}, "", false},
		{"reopen after a drop", full, []step{move("drop", "duplicate", true), reopen}, "", false},
		{"reopen an archived cancellation", archiving, []step{cancel, reopen}, "", false},
		{"restore", full, []step{cancel, restore}, "", false},
		{"restore an archived cancellation", archiving, []step{cancel, restore}, "", false},
		{"unarchive a closed card", full, []step{move("finish", "wont_do", false), archive, restore}, "wont_do", false},
		{"closing again drops the old link", full, []step{move("finish", "duplicate", true), move("redo", "", false), complete}, "completed", false},
		{"triage as duplicate does not close", full, []step{triageDuplicate}, "", true},
		{"triage link survives a reopen", full, []step{triageDuplicate, complete, move("redo", "", false)}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, taskIDs := fixtureBoard(t, ctx, store, 2)
			taskID, original := taskIDs[0], taskIDs[1]
			mustExec(ctx, t, store, `INSERT INTO domain_events (id, tenant_id, type, aggregate_type, aggregate_id, payload, occurred_at)
				VALUES ($1, $2, 'task.created', 'task', $3, '{"state_key":"backlog"}', now() - interval '1 minute')`, id.NewID(), seedTenantID, taskID)
			mustExec(ctx, t, store, `UPDATE tasks SET workflow_key=$2 WHERE id=$1`, taskID, tc.workflow)
			mustExec(ctx, t, store, `INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state)
				VALUES ($1, $2, $3, 1, $4, 'backlog')`, id.NewID(), seedTenantID, tc.workflow, taskID)

			var returned, stored *dtask.Task
			for i, run := range tc.steps {
				before := scalar[int](ctx, t, store, `SELECT version FROM tasks WHERE id=$1`, taskID)
				var err error
				if returned, err = run(taskID, original); err != nil {
					t.Fatalf("step %d: %v", i+1, err)
				}
				if stored, err = repo.Get(ctx, seedTenantID, taskID); err != nil {
					t.Fatal(err)
				}
				if stored.Version > before+1 {
					t.Errorf("step %d took %d version steps, want one", i+1, stored.Version-before)
				}
			}
			// The flow report has the card where it is, or nowhere when cancelling
			// archived it.
			want := stored.StateKey
			if stored.CancelledAt != nil && tc.workflow == archiving {
				want = ""
			}
			if flow := scalar[string](ctx, t, store, `SELECT to_state FROM card_state_changes
				WHERE task_id=$1 ORDER BY changed_at DESC, event_seq DESC LIMIT 1`, taskID); flow != want {
				t.Errorf("state in the flow report = %q, want %q", flow, want)
			}
			if stored.Resolution != tc.resolution || (stored.ResolvedAt != nil) != (tc.resolution != "") {
				t.Errorf("stored resolution = %q at %v, want %q", stored.Resolution, stored.ResolvedAt, tc.resolution)
			}
			if linked := stored.DuplicateOfTaskID != nil && *stored.DuplicateOfTaskID == original; linked != tc.linked || (!tc.linked && stored.DuplicateOfTaskID != nil) {
				t.Errorf("stored duplicate link = %v, want linked=%v", stored.DuplicateOfTaskID, tc.linked)
			}
			if returned.Resolution != stored.Resolution || (returned.ResolvedAt == nil) != (stored.ResolvedAt == nil) ||
				(returned.DuplicateOfTaskID == nil) != (stored.DuplicateOfTaskID == nil) || returned.Version != stored.Version {
				t.Errorf("returned task differs from the stored one:\n%+v\n%+v", returned, stored)
			}
		})
	}
}
