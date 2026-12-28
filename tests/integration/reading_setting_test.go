package integration

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	appaudit "github.com/kanbanos/platform/internal/application/audit"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	apptenant "github.com/kanbanos/platform/internal/application/tenant"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// TestReadingPreviewAgreesWithReadScope counts what the lists hide from each
// kind of member and expects the same from the preview.
func TestReadingPreviewAgreesWithReadScope(t *testing.T) {
	d := newDestinations(t)
	ctx, store := d.ctx, d.store
	policy := apppolicy.NewService(postgres.NewPolicyRepo(store), apppolicy.WithReadLimits(everyTenantLimited{}))
	repo := postgres.NewTenantRepo(store)

	people := map[string]context.Context{}
	for name, memberships := range map[string][][3]string{
		"nothing":                 {},
		"tenant":                  {{"tenant", "", "viewer"}},
		"workspace":               {{"workspace", seedWorkspaceID, "viewer"}},
		"project":                 {{"hierarchy_node", projectNode, "viewer"}},
		"team above two projects": {{"hierarchy_node", productTeamNode, "viewer"}},
		"node in other workspace": {{"hierarchy_node", d.otherNode, "viewer"}},
		"deleted node":            {{"hierarchy_node", id.NewID(), "viewer"}},
		"project and board":       {{"hierarchy_node", projectNode, "viewer"}, {"board", d.website, "viewer"}},
	} {
		people[name] = d.as(t, memberships...)
	}
	projectMember, _ := appctx.IdentityFrom(people["project"])
	gone := d.card(t, "", d.website)
	for _, c := range []string{d.card(t, "", "").ID, d.card(t, projectNode, "").ID, d.card(t, websiteNode, "").ID, d.card(t, "", d.website).ID, gone.ID} {
		mustExec(ctx, t, store, `UPDATE tasks SET assignee_ids=jsonb_build_array($2::text) WHERE id=$1`, c, projectMember.ID)
	}
	mustExec(ctx, t, store, `UPDATE tasks SET archived_at=now() WHERE id=$1`, gone.ID)

	got, err := policy.PreviewReading(ctx, repo, seedTenantID)
	if err != nil {
		t.Fatal(err)
	}
	hidden := func(table, extra string, limit func(args *[]any) string) int {
		t.Helper()
		args := []any{seedTenantID}
		sql := `SELECT count(*) FROM ` + table + ` r WHERE r.tenant_id=$1 AND r.archived_at IS NULL` + extra
		where := limit(&args)
		rows, err := store.Query(ctx, `SELECT (`+sql+`)-(`+sql+where+`)`, args...)
		if err != nil {
			t.Fatal(err)
		}
		n, err := pgx.CollectExactlyOneRow(rows, pgx.RowTo[int])
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for name, as := range people {
		who, _ := appctx.IdentityFrom(as)
		scope, err := policy.ReadScope(as, seedTenantID)
		if err != nil {
			t.Fatal(err)
		}
		want := apppolicy.ReadingLoss{IdentityID: who.ID, Name: "Destination", Type: "human",
			Cards:         hidden("tasks", "", func(a *[]any) string { return postgres.ReadableCards(scope, "r", a) }),
			Boards:        hidden("board_definitions", "", func(a *[]any) string { return postgres.ReadableBoards(scope, "r", a) }),
			Nodes:         hidden("hierarchy_nodes", "", func(a *[]any) string { return postgres.ReadableNodes(scope, "r", a) }),
			AssignedCards: hidden("tasks", ` AND r.assignee_ids ? '`+who.ID+`'`, func(a *[]any) string { return postgres.ReadableCards(scope, "r", a) }),
			SeesNothing:   name == "nothing" || name == "deleted node",
		}
		i := slices.IndexFunc(got.Affected, func(l apppolicy.ReadingLoss) bool { return l.IdentityID == who.ID })
		if name == "tenant" {
			if i >= 0 {
				t.Errorf("a tenant-wide viewer is listed: %+v", got.Affected[i])
			}
			continue
		}
		if i < 0 || got.Affected[i] != want {
			t.Errorf("%s: entry %d of %+v, want %+v", name, i, got.Affected, want)
		}
		if name == "project" && want.AssignedCards != 2 {
			t.Errorf("the project's member loses %d assigned cards, want 2", want.AssignedCards)
		}
	}
	if got.SeesAll == 0 || got.People < got.SeesAll+len(got.Affected) {
		t.Errorf("%d people, %d see all, %d affected", got.People, got.SeesAll, len(got.Affected))
	}
}

// TestLimitReadingCanAlwaysBeTurnedOff turns the setting on as somebody whose
// role holds configure but not view: the one who loses everything by it.
func TestLimitReadingCanAlwaysBeTurnedOff(t *testing.T) {
	d := newDestinations(t)
	ctx, store := d.ctx, d.store
	policy := apppolicy.NewService(postgres.NewPolicyRepo(store))
	audit := appaudit.NewService(postgres.NewAuditRepo(store), policy)
	reading := apptenant.NewReading(postgres.NewTenantRepo(store), policy, audit)
	mustExec(ctx, t, store, `INSERT INTO roles (id, tenant_id, key, name, permissions) VALUES ($1,$2,'reading_configurer','Configurer','["configure"]')`, id.NewID(), seedTenantID)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `UPDATE tenants SET limit_reading=FALSE WHERE id=$1`, seedTenantID)
		_, _ = store.Exec(context.Background(), `DELETE FROM roles WHERE key='reading_configurer'`)
		_, _ = store.Exec(context.Background(), `DELETE FROM audit_events WHERE resource_type='tenant'`)
	})

	project := d.as(t, [3]string{"hierarchy_node", projectNode, "tenant_admin"}, [3]string{"tenant", "", "viewer"})
	wantCode(t, reading.Set(project, seedTenantID, true), forbidden)
	_, err := reading.Get(project, seedTenantID)
	wantCode(t, err, forbidden)

	admin := d.as(t, [3]string{"tenant", "", "reading_configurer"})
	who, _ := appctx.IdentityFrom(admin)
	set := func(on bool) {
		t.Helper()
		if err := reading.Set(admin, seedTenantID, on); err != nil {
			t.Fatalf("set %v: %v", on, err)
		}
		got, err := reading.Get(admin, seedTenantID)
		if err != nil || got.LimitReading != on {
			t.Fatalf("after setting %v: %+v, %v", on, got, err)
		}
		if !slices.ContainsFunc(got.Preview.Affected, func(l apppolicy.ReadingLoss) bool { return l.IdentityID == who.ID && l.SeesNothing }) {
			t.Error("the preview does not warn the caller")
		}
	}
	set(true)
	if scope, err := policy.ReadScope(admin, seedTenantID); err != nil || scope.All || scope.Workspaces != nil {
		t.Fatalf("the caller still reads %+v, %v", scope, err)
	}
	set(true) // changes nothing, so it is not recorded
	set(false)

	events, err := audit.List(admin, seedTenantID, appaudit.Filter{ActorID: who.ID}, pagination.PageRequest{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var changes []string
	for _, e := range events.Items {
		var before, after map[string]bool
		if json.Unmarshal(e.Before, &before) != nil || json.Unmarshal(e.After, &after) != nil || e.ResourceID != seedTenantID ||
			before["limit_reading"] == after["limit_reading"] {
			t.Errorf("audit event %+v", e)
		}
		changes = append(changes, e.Action+map[bool]string{true: " on", false: " off"}[after["limit_reading"]])
	}
	if !slices.Equal(changes, []string{"update off", "update on"}) {
		t.Errorf("audit = %v", changes)
	}
}

// TestReadingPreviewOfALargeTenant checks that the number of statements does not
// grow, and measures: 50,000 cards on 200 boards, 200 nodes and 500 people.
func TestReadingPreviewOfALargeTenant(t *testing.T) {
	if os.Getenv("KANBANOS_MEASURE") == "" {
		t.Skip("set KANBANOS_MEASURE=1 to measure")
	}
	counter := &statementCounter{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(counter))
	tenant := id.NewID()
	t.Cleanup(func() { deleteTenant(t, store, tenant) })
	for _, sql := range []string{
		`INSERT INTO tenants (id, slug, name) VALUES ($1::uuid,$1::text,'Large')`,
		`INSERT INTO workspaces (id, tenant_id, slug, name) VALUES ($1,$1,'large','Large')`,
		`INSERT INTO roles (id, tenant_id, key, name, permissions) VALUES (gen_random_uuid(),$1,'viewer','Viewer','["view"]')`,
		`INSERT INTO hierarchy_nodes (id, tenant_id, workspace_id, schema_id, node_type_key, name, path, created_by)
			SELECT n, $1, $1, $1, 'project', 'Node', CASE WHEN i%10=0 THEN '/' ELSE '/'||md5($1::text||(i-i%10))::uuid||'/' END||n||'/', 'test'
			FROM (SELECT i, md5($1::text||i)::uuid AS n FROM generate_series(0,199) i) x`,
		`INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, owner_node_id, created_by)
			SELECT id, $1, $1, id::text, 'Board', 'w', id, 'test' FROM hierarchy_nodes WHERE tenant_id=$1`,
		`INSERT INTO identities (id, tenant_id, type, username, display_name) SELECT md5($1::text||'p'||i)::uuid, $1, 'human', 'p'||i, 'Person '||i FROM generate_series(0,499) i`,
		`INSERT INTO memberships (id, tenant_id, identity_id, resource_type, resource_id, role_keys)
			SELECT gen_random_uuid(), $1, md5($1::text||'p'||i)::uuid, 'hierarchy_node', md5($1::text||(i+k*37)%200)::uuid, '["viewer"]'
			FROM generate_series(10,499) i, generate_series(0,2) k`,
		`INSERT INTO memberships (id, tenant_id, identity_id, resource_type, role_keys)
			SELECT gen_random_uuid(), $1, md5($1::text||'p'||i)::uuid, 'tenant', '["viewer"]' FROM generate_series(0,4) i`,
		`INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, board_id, node_id, assignee_ids)
			SELECT gen_random_uuid(), $1, $1, i, 'task', 'Card', 'w', 1, 's', 'test', md5($1::text||i%200)::uuid,
				CASE WHEN i%3=0 THEN md5($1::text||i%190)::uuid END, jsonb_build_array(md5($1::text||'p'||i%500)::uuid)
			FROM generate_series(1,50000) i`,
	} {
		mustExec(ctx, t, store, strings.ReplaceAll(sql, "$1", "'"+tenant+"'::uuid"))
	}
	mustExec(ctx, t, store, `ANALYZE`)
	policy, repo := apppolicy.NewService(postgres.NewPolicyRepo(store)), postgres.NewTenantRepo(store)
	var took []time.Duration
	for range 9 {
		counter.reset()
		start := time.Now()
		snap, err := repo.ReadingSnapshot(ctx, tenant)
		if err != nil {
			t.Fatal(err)
		}
		loaded := time.Since(start)
		got, err := policy.PreviewReading(ctx, repo, tenant)
		if err != nil {
			t.Fatal(err)
		}
		took = append(took, time.Since(start)-loaded)
		if n := len(counter.snapshot()); n != 7+8 { // the snapshot twice, the roles once
			t.Errorf("%d statements", n)
		}
		if got.Cards != 50000 || got.People != 500 || got.SeesAll != 5 || len(got.Affected) != 495 {
			t.Errorf("preview = %d cards, %d people, %d see all, %d affected", got.Cards, got.People, got.SeesAll, len(got.Affected))
		}
		t.Logf("load %v for %d places, preview with load %v", loaded, len(snap.Cards), took[len(took)-1])
	}
	slices.Sort(took)
	t.Logf("preview: median %v, slowest %v", took[len(took)/2], took[len(took)-1])
}

// TestAssigneesWithoutAccess: a card says which assignees cannot read it, and
// says nothing, without a further query, while the tenant does not limit reading.
func TestAssigneesWithoutAccess(t *testing.T) {
	d := newDestinations(t)
	limit := func(on bool) {
		mustExec(context.Background(), t, d.store, `UPDATE tenants SET limit_reading=$2 WHERE id=$1`, seedTenantID, on)
	}
	t.Cleanup(func() { limit(false) })
	card := d.card(t, projectNode, "")
	admin := d.as(t, [3]string{"tenant", "", "tenant_admin"})
	inside, _ := appctx.IdentityFrom(d.as(t, [3]string{"hierarchy_node", projectNode, "viewer"}))
	outside, _ := appctx.IdentityFrom(d.as(t, [3]string{"board", d.website, "viewer"}))
	assign := []string{inside.ID, outside.ID}
	for _, on := range []bool{false, true} {
		limit(on)
		var want []string
		if on {
			want = []string{outside.ID}
		}
		saved, err := d.tasks.Update(admin, seedTenantID, card.ID, dtask.UpdateInput{AssigneeIDs: &assign, ExpectedVersion: card.Version})
		if err != nil {
			t.Fatal(err)
		}
		card = saved
		read, err := d.tasks.Get(admin, seedTenantID, card.ID)
		if err != nil {
			t.Fatal(err)
		}
		created, err := d.tasks.Create(admin, apptask.CreateInput{WorkspaceID: seedWorkspaceID, TypeKey: "task", Title: "destination check",
			Priority: "medium", NodeID: optional(projectNode), AssigneeIDs: assign})
		if err != nil {
			t.Fatal(err)
		}
		for what, got := range map[string]*dtask.Task{"update": saved, "get": read, "create": created} {
			if !slices.Equal(got.AssigneesWithoutAccess, want) {
				t.Errorf("limited %v, %s: without access = %v, want %v", on, what, got.AssigneesWithoutAccess, want)
			}
		}
	}
}
