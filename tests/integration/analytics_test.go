package integration

import (
	"context"
	"strings"
	"testing"
	"time"

	appanalytics "github.com/kanbanos/platform/internal/application/analytics"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
)

type analyticsAllow struct{}

func (analyticsAllow) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: true}
}

func TestAnalyticsReportFromPersistedEvents(t *testing.T) {
	ctx, store := requireDatabase(t)
	board := id.NewID()
	taskID := id.NewID()
	otherTaskID := id.NewID()
	created := time.Now().Add(-3 * time.Hour).UTC().Truncate(time.Second)

	mustExec(ctx, t, store, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, created_by)
		VALUES ($1::uuid,$2::uuid,$3::uuid,$4,'Analytics board','software_dev','test')`,
		board, seedTenantID, seedWorkspaceID, "analytics-"+board)

	insertTask := func(task, tenant, workspace, title string) {
		mustExec(ctx, t, store, `
			WITH n AS (
				INSERT INTO workspace_sequences (workspace_id, next_number) VALUES ($3::uuid, 2)
				ON CONFLICT (workspace_id) DO UPDATE SET next_number = workspace_sequences.next_number + 1
				RETURNING next_number - 1 AS number
			)
			INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id)
			SELECT $1::uuid,$2::uuid,$3::uuid,n.number,'task',$4,'software_dev',1,'backlog','test',$5::uuid FROM n`,
			task, tenant, workspace, title, board)
	}
	insertTask(taskID, seedTenantID, seedWorkspaceID, "Analytics task")
	insertTask(otherTaskID, "a0000000-0000-4000-8000-000000000002", "b0000000-0000-4000-8000-000000000002", "Other tenant task")
	t.Cleanup(func() {
		clean := context.Background()
		_, _ = store.Exec(clean, `DELETE FROM domain_events WHERE aggregate_id = ANY($1::text[])`, []string{taskID, otherTaskID})
		_, _ = store.Exec(clean, `DELETE FROM tasks WHERE id = ANY($1::uuid[])`, []string{taskID, otherTaskID})
		_, _ = store.Exec(clean, `DELETE FROM board_definitions WHERE id = $1::uuid`, board)
	})

	insertEvent := func(task, tenant, kind, payload string, at time.Time) {
		mustExec(ctx, t, store, `INSERT INTO domain_events (id, tenant_id, type, aggregate_type, aggregate_id, payload, occurred_at, published_at)
			VALUES ($1,$2,$3,'task',$4,$5::jsonb,$6,now())`, id.NewID(), tenant, kind, task, payload, at)
	}
	insertEvent(taskID, seedTenantID, "task.created", `{"state_key":"backlog"}`, created)
	insertEvent(taskID, seedTenantID, "task.transitioned", `{"from_state":"backlog","to_state":"in_progress"}`, created.Add(time.Hour))
	insertEvent(taskID, seedTenantID, "task.completed", `{"state_key":"done"}`, created.Add(2*time.Hour))
	insertEvent(otherTaskID, "a0000000-0000-4000-8000-000000000002", "task.created", `{"state_key":"backlog"}`, created)

	repo := postgres.NewAnalyticsRepo(store)
	svc := appanalytics.NewService(repo, analyticsAllow{})
	report, err := svc.Report(ctx, seedTenantID, created.Add(-time.Hour), created.Add(3*time.Hour))
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	if report.Summary.Completed != 1 || len(report.Cards) != 1 || report.Cards[0].TaskID != taskID {
		t.Fatalf("report = %+v, want only the tenant's completed task", report)
	}
	if report.Cards[0].LeadSeconds == nil || *report.Cards[0].LeadSeconds != int64(2*time.Hour/time.Second) {
		t.Errorf("lead = %v, want 2h", report.Cards[0].LeadSeconds)
	}
	if report.Cards[0].CycleSeconds == nil || *report.Cards[0].CycleSeconds != int64(time.Hour/time.Second) {
		t.Errorf("cycle = %v, want 1h", report.Cards[0].CycleSeconds)
	}
	if card := report.Cards[0]; card.Title != "Analytics task" || card.Number == 0 {
		t.Errorf("card = %+v, want the task's number and title", card)
	}
	if states := strings.Join(report.States, ","); !strings.Contains(states, "in_progress") || !strings.Contains(states, "done") {
		t.Errorf("states = %s, want those of the transition and the completion", states)
	}
	if len(report.Flow) == 0 {
		t.Error("flow points missing")
	}
}

// TestAnalyticsNeedsATenantWideRole: the report covers every card, so while the
// tenant limits reading only those who may read every card get it.
func TestAnalyticsNeedsATenantWideRole(t *testing.T) {
	d := newDestinations(t)
	mustExec(d.ctx, t, d.store, `UPDATE tenants SET limit_reading = true WHERE id = $1`, seedTenantID)
	t.Cleanup(func() {
		mustExec(context.Background(), t, d.store, `UPDATE tenants SET limit_reading = false WHERE id = $1`, seedTenantID)
	})
	svc := appanalytics.NewService(postgres.NewAnalyticsRepo(d.store), apppolicy.NewService(postgres.NewPolicyRepo(d.store)))
	// First, so that a cached report is there for the others to be refused.
	_, err := svc.Report(d.as(t, [3]string{"tenant", seedTenantID, "member"}), seedTenantID, time.Time{}, time.Time{})
	wantCode(t, err, accepted)
	for _, place := range [][3]string{
		{"hierarchy_node", projectNode, "member"}, {"board", d.website, "member"}, {"workspace", seedWorkspaceID, "member"},
	} {
		report, err := svc.Report(d.as(t, place), seedTenantID, time.Time{}, time.Time{})
		wantCode(t, err, forbidden)
		if report != nil {
			t.Errorf("%s member got a report", place[0])
		}
	}
}
