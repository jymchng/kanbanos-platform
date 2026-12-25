package integration

import (
	"slices"
	"testing"
	"time"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/id"
)

// TestStaleRuleStatesOnRealDatabase covers the optional state_keys of a stale
// rule: without them it matches cards in every open state, in the dry run and
// in the scan; with them only cards in those states.
func TestStaleRuleStatesOnRealDatabase(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewAutomationRepo(store)
	service := appautomation.NewService(repo, apppolicy.NewService(postgres.NewPolicyRepo(store)), nil)
	boardID, tasks := fixtureBoard(t, ctx, store, 3)
	for i, state := range []string{"backlog", "blocked", "completed"} {
		mustExec(ctx, t, store, `UPDATE tasks SET state_key=$2 WHERE id=$1`, tasks[i], state)
		mustExec(ctx, t, store, `INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state, entered_at)
			VALUES ($1::uuid, $2, 'software_dev', 1, $3, $4, now() - make_interval(days => $5))`,
			id.NewID(), seedTenantID, tasks[i], state, 10-i)
	}
	open := tasks[:2]
	adminCtx := appctx.WithIdentity(ctx, appctx.IdentityContext{ID: seedHumanID, TenantID: seedTenantID, Type: appctx.ActorHuman})

	for name, tc := range map[string]struct {
		states string
		want   []string
	}{
		"no state_keys":    {``, open},
		"null state_keys":  {`,"state_keys":null`, open},
		"empty state_keys": {`,"state_keys":[]`, open},
		"one open state":   {`,"state_keys":["blocked"]`, tasks[1:2]},
		"a closed state":   {`,"state_keys":["completed"]`, tasks[2:]},
	} {
		t.Run(name, func(t *testing.T) {
			automationID := fixtureAutomation(ctx, t, store, seedTenantID)
			mustExec(ctx, t, store, `UPDATE automation_definitions SET enabled=TRUE, trigger=$2::jsonb WHERE id=$1`, automationID,
				`{"type":"task_stale","config":{"threshold":"24h","board_id":"`+boardID+`"`+tc.states+`}}`)
			preview, err := service.DryRunStale(adminCtx, seedTenantID, automationID, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			got := []string{}
			for _, match := range preview.Matches {
				got = append(got, match.TaskID)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("dry run matched %v, want %v", got, tc.want)
			}
			if _, err := service.ScanStale(ctx, time.Now()); err != nil {
				t.Fatal(err)
			}
			fired := scalar[string](ctx, t, store, `SELECT COALESCE(string_agg(r.task_id::text, ',' ORDER BY w.entered_at), '')
				FROM automation_runs r JOIN workflow_instances w ON w.task_id = r.task_id
				WHERE r.automation_id=$1 AND NOT r.dry_run`, automationID)
			want := ""
			for i, taskID := range tc.want {
				if i > 0 {
					want += ","
				}
				want += taskID
			}
			if fired != want {
				t.Errorf("scan fired for %q, want %q", fired, want)
			}
		})
	}
}

// TestDryRunsDoNotUseUpTheHourlyLimit counts a rule's runs for
// max_runs_per_hour.
func TestDryRunsDoNotUseUpTheHourlyLimit(t *testing.T) {
	ctx, store := requireDatabase(t)
	automationID := fixtureAutomation(ctx, t, store, seedTenantID)
	mustExec(ctx, t, store, `INSERT INTO automation_runs (id, tenant_id, automation_id, trigger_event, status, dry_run, started_at)
		SELECT gen_random_uuid(), $2, $1::uuid, 'fixture:' || n, 'completed', n > 1, now() FROM generate_series(1, 3) n`, automationID, seedTenantID)
	n, err := postgres.NewAutomationRepo(store).CountRunsSince(ctx, automationID, time.Now().Add(-time.Hour))
	if err != nil || n != 1 {
		t.Errorf("runs = %d, %v, want 1", n, err)
	}
}

// TestMoveSubtreeRewritesTheDescendants moves a node with a child under
// another node: the paths and depths of both follow.
func TestMoveSubtreeRewritesTheDescendants(t *testing.T) {
	ctx, store := requireDatabase(t)
	target, moved, child := id.NewID(), id.NewID(), id.NewID()
	t.Cleanup(func() {
		mustExec(ctx, t, store, `DELETE FROM hierarchy_nodes WHERE id = ANY($1::uuid[])`, []string{target, moved, child})
	})
	for _, node := range []struct {
		id, path string
		parent   any
		depth    int
	}{{target, target + "/", nil, 0}, {moved, moved + "/", nil, 0}, {child, moved + "/" + child + "/", moved, 1}} {
		mustExec(ctx, t, store, `INSERT INTO hierarchy_nodes (id, tenant_id, workspace_id, schema_id, node_type_key, parent_id, name, path, depth, created_by)
			VALUES ($1::uuid, $2, $3, gen_random_uuid(), 'fixture', $4, 'Fixture node', $5, $6, 'test')`,
			node.id, seedTenantID, seedWorkspaceID, node.parent, node.path, node.depth)
	}
	repo := postgres.NewHierarchyRepo(store)
	if err := repo.MoveSubtree(ctx, seedTenantID, moved, &target, moved+"/", target+"/"+moved+"/", 1); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetNode(ctx, seedTenantID, child)
	if err != nil {
		t.Fatal(err)
	}
	if want := target + "/" + moved + "/" + child + "/"; got.Path != want || got.Depth != 2 {
		t.Errorf("child = %s depth %d, want %s depth 2", got.Path, got.Depth, want)
	}
}
