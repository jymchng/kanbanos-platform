package integration

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	appaudit "github.com/kanbanos/platform/internal/application/audit"
	appautomation "github.com/kanbanos/platform/internal/application/automation"
	appboard "github.com/kanbanos/platform/internal/application/board"
	appcycle "github.com/kanbanos/platform/internal/application/cycle"
	apphierarchy "github.com/kanbanos/platform/internal/application/hierarchy"
	appidentity "github.com/kanbanos/platform/internal/application/identity"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptag "github.com/kanbanos/platform/internal/application/tag"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dhierarchy "github.com/kanbanos/platform/internal/domain/hierarchy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// TestLimitedBoards covers what TestReadPaths cannot see for boards and nodes:
// what a role on a project shows of the nodes above it, links to hidden nodes,
// a card that left its cycle's board, and refused changes. The caller is an
// administrator of one project.
func TestLimitedBoards(t *testing.T) {
	d := newDestinations(t)
	policy := apppolicy.NewService(postgres.NewPolicyRepo(d.store))
	cycles := appcycle.NewService(postgres.NewCycleRepo(d.store), d.boards, appworkflow.NewService(postgres.NewWorkflowRepo(d.store)), policy)
	tags := apptag.NewService(postgres.NewTagRepo(d.store), policy, d.tasks)
	identities := appidentity.NewService(postgres.NewIdentityRepo(d.store), policy)
	audits := appaudit.NewService(postgres.NewAuditRepo(d.store), policy)
	automations := appautomation.NewService(postgres.NewAutomationRepo(d.store), policy, nil).
		WithBoardLoads(appboard.NewLoadReader(postgres.NewBoardRepo(d.store), postgres.NewTaskRepo(d.store)))
	limit := func(on bool) {
		mustExec(context.Background(), t, d.store, `UPDATE tenants SET limit_reading=$2 WHERE id=$1`, seedTenantID, on)
	}
	t.Cleanup(func() { limit(false) })
	as := d.as(t, [3]string{"hierarchy_node", projectNode, "tenant_admin"})
	who, _ := appctx.IdentityFrom(as)
	absent, page := id.NewID(), pagination.PageRequest{Limit: 100}

	link, cycle, rule := id.NewID(), id.NewID(), id.NewID()
	mustExec(d.ctx, t, d.store, `INSERT INTO hierarchy_node_relationships (id, tenant_id, from_node_id, to_node_id, rel_type, created_by) VALUES ($1,$2,$3,$4,'depends_on','test')`,
		link, seedTenantID, projectNode, websiteNode)
	mustExec(d.ctx, t, d.store, `INSERT INTO cycles (id, tenant_id, board_id, name, starts_at, ends_at) VALUES ($1,$2,$3,'destination check',now(),now()+interval '1 day')`, cycle, seedTenantID, d.second)
	mustExec(d.ctx, t, d.store, `INSERT INTO automation_definitions (id, tenant_id, key, name, enabled, trigger, created_by)
		VALUES ($1::uuid,$2,$1::text,'destination check',FALSE,jsonb_build_object('type','wip_limit_exceeded','config',jsonb_build_object('board_id',$3::text)),'test')`, rule, seedTenantID, d.website)
	for _, board := range []string{d.second, d.website} {
		mustExec(d.ctx, t, d.store, `INSERT INTO board_views (id, tenant_id, board_id, owner_id, name, view_type, config, sharing) VALUES ($1,$2,$3,'test','destination check','kanban','{}','tenant')`,
			id.NewID(), seedTenantID, board)
		mustExec(d.ctx, t, d.store, `INSERT INTO audit_events (id, tenant_id, actor_type, actor_id, action, resource_type, resource_id) VALUES ($1,$2,'human','destination check','create','board',$3)`,
			id.NewID(), seedTenantID, board)
	}
	mustExec(d.ctx, t, d.store, `INSERT INTO audit_events (id, tenant_id, actor_type, actor_id, action, resource_type, resource_id) VALUES ($1,$2,'human','destination check','import','configuration','batch')`, id.NewID(), seedTenantID)
	t.Cleanup(func() {
		for _, query := range []string{`DELETE FROM hierarchy_node_relationships WHERE id=$1`, `DELETE FROM automation_definitions WHERE id=$1`} {
			_, _ = d.store.Exec(context.Background(), query, map[bool]string{true: link, false: rule}[strings.Contains(query, "relationships")])
		}
		_, _ = d.store.Exec(context.Background(), `DELETE FROM audit_events WHERE actor_id='destination check'`)
	})
	stays, left := d.card(t, "", d.second), d.card(t, "", d.website)
	mustExec(d.ctx, t, d.store, `UPDATE tasks SET cycle_id=$1 WHERE id=ANY($2::uuid[])`, cycle, []string{stays.ID, left.ID})

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// see says what the caller sees of the project's surroundings.
	see := func() map[string]string {
		out := map[string]string{}
		set := func(name string, value any) {
			raw, err := json.Marshal(value)
			must(err)
			out[name] = string(raw)
		}
		boards, err := d.boards.List(as, seedTenantID, "", "destination", page)
		must(err)
		set("boards", []any{len(boards.Items), boards.Total})
		views, err := d.boards.ListViews(as, seedTenantID, who.ID, nil)
		must(err)
		set("views", len(slices.DeleteFunc(views, func(v dboard.SavedView) bool { return v.Name != "destination check" })))
		found, err := d.nodes.Search(as, seedTenantID, seedWorkspaceID, "", nil, page)
		must(err)
		set("nodes", []any{len(found.Items), found.Total})
		i := slices.IndexFunc(found.Items, func(n dhierarchy.Node) bool { return n.ID == boardNode })
		set("path names", found.Items[i].PathNames)
		above, err := d.nodes.Ancestors(as, seedTenantID, boardNode)
		must(err)
		names := []string{}
		for _, n := range above {
			if n.ID == "" || n.Hidden != (n.Name == "") {
				t.Errorf("ancestor %+v", n)
			}
			names = append(names, n.Name)
		}
		set("ancestors", names)
		children, err := d.nodes.ListChildren(as, seedTenantID, productTeamNode, false)
		must(err)
		set("children of a node outside", len(children))
		links, err := d.nodes.ListNodeRelationships(as, seedTenantID, projectNode)
		must(err)
		set("link", []any{len(links), links[0].ToNodeID, links[0].Hidden, links[0].RelType})
		links, err = d.nodes.ListNodeRelationships(as, seedTenantID, websiteNode)
		must(err)
		set("links of a node outside", len(links))
		cards, err := cycles.Tasks(as, cycle)
		must(err)
		set("cycle", len(cards))
		events, err := audits.List(as, seedTenantID, appaudit.Filter{ActorID: "destination check"}, page)
		must(err)
		set("audit", []any{len(events.Items), events.Total})
		memberships, err := identities.ListTenantMemberships(as, seedTenantID, &who.ID, page)
		must(err)
		set("membership", memberships.Items[0].Resource)
		def, err := automations.Get(as, seedTenantID, rule)
		must(err)
		set("rule", def.Unmet)
		return out
	}
	compare := func(when string, want map[string]string) {
		t.Helper()
		got := see()
		for name := range got {
			if got[name] != want[name] {
				t.Errorf("%s, %s: %s, want %s", when, name, got[name], want[name])
			}
		}
	}

	open := map[string]string{
		"boards": `[3,3]`, "views": `2`, "nodes": `[8,8]`,
		"path names":                 `["Acme Federation","Acme Software Corp","Engineering","Platform Team","Orchestrator Platform"]`,
		"ancestors":                  `["Acme Federation","Acme Software Corp","Engineering","Platform Team","Orchestrator Platform"]`,
		"children of a node outside": `1`, "links of a node outside": `1`,
		"link": `[1,"` + websiteNode + `",false,"depends_on"]`, "cycle": `2`, "audit": `[3,3]`,
		"membership": `{"name":"Orchestrator Platform","path":["Engineering","Acme Federation","Acme Software Corp","Engineering","Platform Team"],"archived":false}`,
		"rule":       `["trigger wip_limit_exceeded: no column of board \"destination check\" has a WIP limit"]`,
	}
	compare("off", open)

	// Each change answers for a hidden record what it answers for a missing one.
	system := seededCtx(d.ctx, id.NewID(), appctx.ActorSystem)
	view, err := d.boards.ListViews(system, seedTenantID, "test", &d.website)
	must(err)
	name := "changed"
	node := func(change func(nodeID string) error) [2]func() error {
		return [2]func() error{func() error { return change(websiteNode) }, func() error { return change(absent) }}
	}
	board := func(change func(boardID string) error) [2]func() error {
		return [2]func() error{func() error { return change(d.website) }, func() error { return change(absent) }}
	}
	template := func(boardID string) error {
		_, err := d.tasks.CreateCardTemplate(as, seedTenantID, dtask.CardTemplateInput{WorkspaceID: seedWorkspaceID, BoardID: &boardID, Name: "destination check", TypeKey: "task", Priority: "medium"})
		return err
	}
	changes := map[string][2]func() error{
		"get board":     board(func(b string) error { _, err := d.boards.Get(as, seedTenantID, b); return err }),
		"board content": board(func(b string) error { return d.boards.RequireContentAccess(as, seedTenantID, b) }),
		"snapshot": board(func(b string) error {
			_, err := d.boards.Snapshot(as, seedTenantID, appboard.SnapshotOptions{BoardID: b})
			return err
		}),
		"export board": board(func(b string) error { _, err := d.boards.Export(as, seedTenantID, who.ID, b); return err }),
		"update board": board(func(b string) error {
			_, err := d.boards.Update(as, seedTenantID, b, appboard.UpdateInput{Name: &name})
			return err
		}),
		"archive board": board(func(b string) error { return d.boards.Archive(as, seedTenantID, b) }),
		"save view": board(func(b string) error {
			_, err := d.boards.SaveView(as, seedTenantID, who.ID, appboard.SaveViewInput{BoardID: &b, Name: "destination check", ViewType: "kanban"})
			return err
		}),
		"card on board": board(func(b string) error { _, err := d.create(as, seedWorkspaceID, "", b, ""); return err }),
		"template":      board(template),
		"cycles":        board(func(b string) error { _, err := cycles.List(as, b); return err }),
		"get node":      node(func(n string) error { _, err := d.nodes.GetNode(as, seedTenantID, n); return err }),
		"ancestors":     node(func(n string) error { _, err := d.nodes.Ancestors(as, seedTenantID, n); return err }),
		"descendants":   node(func(n string) error { _, err := d.nodes.Descendants(as, seedTenantID, n, 10); return err }),
		"rename node": node(func(n string) error {
			_, err := d.nodes.UpdateNode(as, seedTenantID, n, apphierarchy.UpdateNodeInput{Name: &name})
			return err
		}),
		"archive node": node(func(n string) error { return d.nodes.ArchiveNode(as, seedTenantID, n) }),
		"move node": node(func(n string) error {
			_, err := d.nodes.MoveNode(as, seedTenantID, n, apphierarchy.MoveInput{NewParentID: optional(projectNode)})
			return err
		}),
		"move below": node(func(n string) error {
			_, err := d.nodes.MoveNode(as, seedTenantID, boardNode, apphierarchy.MoveInput{NewParentID: &n})
			return err
		}),
		"create below": node(func(n string) error {
			_, err := d.nodes.CreateNode(as, seedTenantID, who.ID, apphierarchy.CreateNodeInput{ParentID: &n, Name: name, SchemaID: seedSchemaID, NodeTypeKey: "board"})
			return err
		}),
		"link node": node(func(n string) error {
			_, err := d.nodes.AddNodeRelationship(as, seedTenantID, who.ID, apphierarchy.NodeRelationshipInput{FromNodeID: projectNode, ToNodeID: n, RelType: "related_to"})
			return err
		}),
		"card on node": node(func(n string) error { _, err := d.create(as, seedWorkspaceID, n, "", ""); return err }),
		"tag node":     node(func(n string) error { return tags.TagTarget(as, seedTenantID, "bug", "hierarchy_node", n) }),
		"owner of board": node(func(n string) error {
			_, err := d.boards.Create(as, appboard.CreateInput{WorkspaceID: seedWorkspaceID, Key: "destination_check", Name: "destination check", WorkflowKey: "software_dev", OwnerNodeID: &n})
			return err
		}),
		"update view": {
			func() error {
				_, err := d.boards.UpdateView(as, seedTenantID, "test", view[0].ID, appboard.UpdateViewInput{Name: name})
				return err
			},
			func() error {
				_, err := d.boards.UpdateView(as, seedTenantID, "test", absent, appboard.UpdateViewInput{Name: name})
				return err
			},
		},
	}

	limit(true)
	compare("on", map[string]string{
		"boards": `[1,1]`, "views": `1`, "nodes": `[2,2]`,
		"path names": `["Orchestrator Platform"]`, "ancestors": `["","","","","Orchestrator Platform"]`,
		"children of a node outside": `0`, "links of a node outside": `0`,
		"link": `[1,"",true,"depends_on"]`, "cycle": `1`, "audit": `[2,2]`,
		"membership": `{"name":"Orchestrator Platform","path":["Engineering"],"archived":false}`,
		"rule":       `["trigger wip_limit_exceeded: the board does not exist"]`,
	})
	for name, change := range changes {
		refused, gone := change[0](), change[1]()
		if gone == nil || refused == nil || apperrors.CodeOf(gone) != apperrors.CodeOf(refused) ||
			strings.ReplaceAll(gone.Error(), absent, "") != strings.NewReplacer(d.website, "", websiteNode, "").Replace(refused.Error()) {
			t.Errorf("%s: hidden = %v, missing = %v", name, refused, gone)
		}
	}
	_, err = d.boards.Get(context.Background(), seedTenantID, d.second)
	wantCode(t, err, apperrors.CodeUnauthorized)
	_, err = d.nodes.GetNode(context.Background(), seedTenantID, projectNode)
	wantCode(t, err, apperrors.CodeUnauthorized)

	// The project's administrator still works in the project, and a role that
	// creates without view still puts cards where it could before.
	_, err = d.boards.Update(as, seedTenantID, d.second, appboard.UpdateInput{Name: optional("destination check, renamed")})
	must(err)
	mustExec(d.ctx, t, d.store, `INSERT INTO roles (id, tenant_id, key, name, permissions) VALUES ($1,$2,'limited_intake','Intake','["create"]')`, id.NewID(), seedTenantID)
	t.Cleanup(func() { _, _ = d.store.Exec(context.Background(), `DELETE FROM roles WHERE key='limited_intake'`) })
	intake := d.as(t, [3]string{"board", d.website, "limited_intake"})
	if _, err := d.create(intake, seedWorkspaceID, "", d.website, ""); err != nil {
		t.Errorf("create without view: %v", err)
	}
	_, err = d.boards.Get(intake, seedTenantID, d.website)
	wantCode(t, err, apperrors.CodeNotFound)

	limit(false)
	open["boards"] = `[3,3]`
	compare("off again", open)
}
