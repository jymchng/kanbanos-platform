package integration

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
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

// TestStaleScanCost seeds 2,000 stale cards in a tenant of their own, handled by
// one of two rules, and reads the plans of the scan: one query per rule, and no
// lookup of each card.
func TestStaleScanCost(t *testing.T) {
	const cards = 2000
	recorder := &sqlRecorder{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(recorder))
	tenantID, handledBy, newRule := id.NewID(), id.NewID(), id.NewID()
	t.Cleanup(func() {
		for _, table := range []string{"automation_runs", "automation_definitions", "workflow_instances", "tasks"} {
			mustExec(ctx, t, store, `DELETE FROM `+table+` WHERE tenant_id=$1`, tenantID)
		}
		mustExec(ctx, t, store, `DELETE FROM tenants WHERE id=$1`, tenantID)
	})
	mustExec(ctx, t, store, `INSERT INTO tenants (id, name, slug) VALUES ($1::uuid, $2, $2)`, tenantID, tenantID)
	mustExec(ctx, t, store, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id)
		SELECT gen_random_uuid(), $1, $2, n, 'task', 'Old card ' || n, 'software_dev', 1, 'ready', 'test' FROM generate_series(1, $3::int) n`, tenantID, seedWorkspaceID, cards)
	mustExec(ctx, t, store, `INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state, entered_at)
		SELECT gen_random_uuid(), tenant_id, workflow_key, workflow_version, id, state_key, now() - interval '9 days' + number * interval '1.000001 seconds'
		FROM tasks WHERE tenant_id=$1`, tenantID)
	for _, automationID := range []string{handledBy, newRule} {
		mustExec(ctx, t, store, `INSERT INTO automation_definitions (id, tenant_id, key, name, enabled, trigger, created_by)
			VALUES ($1::uuid, $2, $3, 'Stale', TRUE, '{"type":"task_stale"}', 'test')`, automationID, tenantID, automationID)
	}
	repo := postgres.NewAutomationRepo(store)
	cutoff := time.Now().Add(-72 * time.Hour)
	rule := func(automationID string) *dautomation.Definition {
		return &dautomation.Definition{ID: automationID, TenantID: tenantID}
	}
	all, err := repo.PreviewStaleTasks(ctx, rule(handledBy), cutoff, dautomation.StaleTriggerConfig{})
	if err != nil || len(all) != cards {
		t.Fatalf("stale cards = %d, %v, want %d", len(all), err, cards)
	}
	// Every card but the last was handled, under the key the service used to
	// build in Go. A retry repeats the key.
	var keys, taskIDs []string
	for _, task := range all[:cards-1] {
		keys = append(keys, fmt.Sprintf("task.stale:%s:%d", task.ID, task.EnteredAt.UnixNano()))
		taskIDs = append(taskIDs, task.ID)
	}
	mustExec(ctx, t, store, `INSERT INTO automation_runs (id, tenant_id, automation_id, trigger_event, status, trigger_type, task_id)
		SELECT gen_random_uuid(), $1, $2, key, 'completed', 'task_stale', task_id FROM unnest($3::text[], $4::uuid[]) AS run(key, task_id)`, tenantID, handledBy, keys, taskIDs)
	mustExec(ctx, t, store, `ANALYZE tasks, workflow_instances, automation_runs, workflow_definitions`)

	for name, tc := range map[string]struct {
		automationID string
		want         []dautomation.StaleTask
	}{
		"handled but one": {handledBy, all[cards-1:]},
		"nothing handled": {newRule, all[:100]},
	} {
		t.Run(name, func(t *testing.T) {
			recorder.take()
			got, err := repo.ListStaleTasks(ctx, rule(tc.automationID), cutoff, dautomation.StaleTriggerConfig{}, nil, 100)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.EqualFunc(got, tc.want, func(a, b dautomation.StaleTask) bool { return a.ID == b.ID }) {
				t.Errorf("got %d cards, want %d, the oldest first", len(got), len(tc.want))
			}
			queries := recorder.take()
			if len(queries) != 1 {
				t.Fatalf("%d queries, want 1", len(queries))
			}
			var plan []struct {
				Plan struct {
					Hit  int `json:"Shared Hit Blocks"`
					Read int `json:"Shared Read Blocks"`
				}
			}
			raw := scalar[string](ctx, t, store, `EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) `+queries[0].sql, queries[0].args...)
			if err := json.Unmarshal([]byte(raw), &plan); err != nil {
				t.Fatal(err)
			}
			// A lookup of each card reads at least two blocks per card.
			if blocks := plan[0].Plan.Hit + plan[0].Plan.Read; blocks >= cards {
				t.Errorf("the scan read %d blocks for %d cards:\n%s", blocks, cards, raw)
			}
		})
	}
	// The next page starts behind the last card of the previous one.
	next, err := repo.ListStaleTasks(ctx, rule(newRule), cutoff, dautomation.StaleTriggerConfig{}, &all[99], 1)
	if err != nil || len(next) != 1 || next[0].ID != all[100].ID {
		t.Errorf("next page = %+v, %v, want %s", next, err, all[100].ID)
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
