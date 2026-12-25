package integration

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/id"
)

type everyTenantLimited struct{}

func (everyTenantLimited) Limited(string) (bool, error) { return true, nil }

// TestReadScopeAgreesWithCovers asks for every place and every kind of
// membership three times: the scope rule that authorization and transition
// rules use (through ResolveSubject), ReadScope in Go, and ReadScope in SQL.
func TestReadScopeAgreesWithCovers(t *testing.T) {
	d := newDestinations(t)
	ctx, store := d.ctx, d.store
	for _, card := range []struct{ workspace, node, board string }{
		{seedWorkspaceID, "", ""}, {seedWorkspaceID, projectNode, ""}, {seedWorkspaceID, productTeamNode, ""}, {seedWorkspaceID, websiteNode, ""},
		{seedWorkspaceID, "", d.second}, {seedWorkspaceID, "", d.website}, {seedWorkspaceID, projectNode, d.website}, {seedWorkspaceID, websiteNode, d.second},
		{d.otherWorkspace, "", ""}, {d.otherWorkspace, d.otherNode, ""}, {d.otherWorkspace, "", d.otherWorkspaceBoard},
	} {
		cardID := id.NewID()
		mustExec(ctx, t, store, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, node_id, board_id)
			SELECT $1,$2,$3,1000000+(random()*1000000)::int,'task','destination check','software_dev',1,'backlog','test',NULLIF($4,'')::uuid,NULLIF($5,'')::uuid`,
			cardID, seedTenantID, card.workspace, card.node, card.board)
	}
	type place struct{ ID, Workspace, Node, Board string }
	places := func(sql string, args ...any) []place {
		rows, err := store.Query(ctx, sql, args...)
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[place])
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	kinds := []struct {
		name, from string
		sql        func(apppolicy.ReadScope, string, *[]any) string
		in         func(apppolicy.ReadScope, place) bool
	}{
		{"task", `SELECT r.id::text, r.workspace_id::text, COALESCE(r.node_id::text,''), COALESCE(r.board_id::text,'') FROM tasks r WHERE r.tenant_id=$1`,
			postgres.ReadableCards, func(s apppolicy.ReadScope, p place) bool { return s.Card(p.Workspace, p.Node, p.Board) }},
		{"board", `SELECT r.id::text, r.workspace_id::text, '', r.id::text FROM board_definitions r WHERE r.tenant_id=$1`,
			postgres.ReadableBoards, func(s apppolicy.ReadScope, p place) bool { return s.Board(p.Workspace, p.ID) }},
		{"hierarchy_node", `SELECT r.id::text, r.workspace_id::text, r.id::text, '' FROM hierarchy_nodes r WHERE r.tenant_id=$1`,
			postgres.ReadableNodes, func(s apppolicy.ReadScope, p place) bool { return s.Node(p.Workspace, p.ID) }},
	}

	mustExec(ctx, t, store, `INSERT INTO roles (id, tenant_id, key, name, permissions) VALUES ($1,$2,'read_scope_blind','No view','["edit"]')`, id.NewID(), seedTenantID)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DELETE FROM roles WHERE key='read_scope_blind'`) })
	blind := "read_scope_blind"
	policy := apppolicy.NewService(postgres.NewPolicyRepo(store), apppolicy.WithReadLimits(everyTenantLimited{}))
	for name, memberships := range map[string][][3]string{
		"nothing":                 {},
		"tenant":                  {{"tenant", "", "viewer"}},
		"tenant without view":     {{"tenant", "", blind}},
		"workspace":               {{"workspace", seedWorkspaceID, "viewer"}},
		"other workspace":         {{"workspace", d.otherWorkspace, "viewer"}},
		"project":                 {{"hierarchy_node", projectNode, "viewer"}},
		"team above two projects": {{"hierarchy_node", productTeamNode, "viewer"}},
		"node in other workspace": {{"hierarchy_node", d.otherNode, "viewer"}},
		"deleted node":            {{"hierarchy_node", id.NewID(), "viewer"}},
		"board":                   {{"board", d.website, "viewer"}},
		"project and board":       {{"hierarchy_node", projectNode, "viewer"}, {"board", d.website, "viewer"}},
		"blind here, view there":  {{"workspace", seedWorkspaceID, blind}, {"hierarchy_node", d.otherNode, "viewer"}},
	} {
		as := d.as(t, memberships...)
		scope, err := policy.ReadScope(apppolicy.WithRequestMemo(as), seedTenantID)
		if err != nil {
			t.Fatal(err)
		}
		for _, kind := range kinds {
			args := []any{seedTenantID}
			var listed []string
			for _, p := range places(kind.from+kind.sql(scope, "r", &args), args...) {
				listed = append(listed, p.ID)
			}
			visible := 0
			for _, p := range places(kind.from, seedTenantID) {
				res := dpolicy.Resource{Type: kind.name, ID: p.ID, TenantID: seedTenantID, NodeID: optional(p.Node), BoardID: optional(p.Board),
					AnyMembership: true, Attributes: map[string]any{"workspace_id": p.Workspace}}
				subject, err := policy.ResolveSubject(as, res)
				if err != nil {
					t.Fatal(err)
				}
				covered, inGo, inSQL := slices.Contains(subject.RoleKeys, "viewer"), kind.in(scope, p), slices.Contains(listed, p.ID)
				if covered != inGo || covered != inSQL {
					t.Errorf("%s, %s %+v: covers = %v, Go = %v, SQL = %v", name, kind.name, p, covered, inGo, inSQL)
				}
				if covered {
					visible++
				}
			}
			t.Logf("%-24s sees %d of the %ss", name, visible, kind.name)
		}
	}

	// A tenant without the limit costs nothing.
	open := apppolicy.NewService(nil, apppolicy.WithReadLimits(limitedTenants{}))
	if scope, err := open.ReadScope(seededCtx(ctx, seedHumanID, appctx.ActorHuman), seedTenantID); err != nil || !scope.All {
		t.Errorf("without the limit: %+v, %v", scope, err)
	}
	if got := postgres.ReadableCards(apppolicy.ReadScope{All: true}, "t", nil); got != "" {
		t.Errorf("without the limit the condition is %q", got)
	}
	if got := strings.TrimSpace(postgres.ReadableCards(apppolicy.ReadScope{}, "t", nil)); got != "AND FALSE" {
		t.Errorf("without any membership the condition is %q", got)
	}
}

type limitedTenants map[string]bool

func (l limitedTenants) Limited(tenantID string) (bool, error) { return l[tenantID], nil }
