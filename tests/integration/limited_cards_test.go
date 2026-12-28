package integration

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// TestLimitedCards covers what TestReadPaths cannot see: links from a visible
// card to a hidden one, totals next to other cards, and refused changes.
func TestLimitedCards(t *testing.T) {
	d := newDestinations(t)
	own, hidden, absent := d.card(t, projectNode, ""), d.card(t, "", d.website), id.NewID()
	platform := seededCtx(d.ctx, id.NewID(), appctx.ActorSystem)
	if _, err := d.tasks.CreateRelationship(platform, seedTenantID, apptask.CreateRelationshipInput{FromTaskID: own.ID, ToTaskID: hidden.ID, TypeKey: dtask.RelBlocks}); err != nil {
		t.Fatal(err)
	}
	as := d.as(t, [3]string{"hierarchy_node", projectNode, "member"})
	agent := appctx.WithIdentity(d.ctx, appctx.IdentityContext{ID: seedAgentID, TenantID: seedTenantID, Type: appctx.ActorAgent})
	limit := func(on bool) {
		mustExec(context.Background(), t, d.store, `UPDATE tenants SET limit_reading=$2 WHERE id=$1`, seedTenantID, on)
	}
	t.Cleanup(func() { limit(false) })
	filter := dtask.Filter{WorkspaceID: seedWorkspaceID, Search: "destination check"}
	count := func(when string, want int64) {
		t.Helper()
		page, err := d.tasks.List(as, seedTenantID, filter, pagination.PageRequest{})
		if err != nil || page.Total != want || int64(len(page.Items)) != want {
			t.Errorf("%s: list = %d of %d, %v, want %d", when, len(page.Items), page.Total, err, want)
		}
		cursor, total, err := d.tasks.ListCursor(as, seedTenantID, filter, pagination.NumberCursorRequest{})
		if err != nil || total != want || int64(len(cursor.Items)) != want {
			t.Errorf("%s: cursor = %d of %d, %v, want %d", when, len(cursor.Items), total, err, want)
		}
		// The quick lookup of Ctrl K, also when asked for the hidden card itself.
		for find, found := range map[string]int64{"destination check": want, fmt.Sprintf("#%d", hidden.Number): want - 1, strconv.FormatInt(hidden.Number, 10): want - 1} {
			page, err := d.tasks.List(as, seedTenantID, dtask.Filter{WorkspaceID: seedWorkspaceID, Find: find}, pagination.PageRequest{})
			got := int64(0)
			for _, card := range page.Items {
				if card.ID == hidden.ID || find == "destination check" {
					got++
				}
			}
			if err != nil || got != found {
				t.Errorf("%s: find %q = %d cards, %v, want %d", when, find, got, err, found)
			}
		}
		states, err := d.tasks.CountPerState(as, seedTenantID, filter)
		var sum int64
		for _, c := range states {
			sum += int64(c.Total)
		}
		if err != nil || sum != want {
			t.Errorf("%s: states = %v, %v, want %d cards", when, states, err, want)
		}
	}
	links := func(when, wantID string) {
		t.Helper()
		rels, err := d.tasks.ListRelationships(as, seedTenantID, own.ID)
		if err != nil || len(rels) != 1 || rels[0].ToTaskID != wantID || rels[0].TypeKey != dtask.RelBlocks || rels[0].Hidden != (wantID == "") {
			t.Errorf("%s: relationships = %+v, %v", when, rels, err)
		}
		line, err := d.tasks.Timeline(as, seedTenantID, own.ID, dtask.TimelineFilter{Kinds: []string{"link"}}, pagination.PageRequest{})
		if err != nil || len(line.Items) != 1 || line.Items[0].Detail != wantID || strings.Contains(string(line.Items[0].Meta), hidden.ID) != (wantID != "") {
			t.Errorf("%s: timeline = %+v, %v", when, line.Items, err)
		}
	}

	title := "changed"
	changes := map[string]func(taskID string) error{
		"get": func(taskID string) error { _, err := d.tasks.Get(as, seedTenantID, taskID); return err },
		"update": func(taskID string) error {
			_, err := d.tasks.Update(as, seedTenantID, taskID, dtask.UpdateInput{Title: &title, ExpectedVersion: 1})
			return err
		},
		"comment": func(taskID string) error {
			_, err := d.tasks.AddComment(as, seedTenantID, taskID, apptask.CommentInput{Body: "text"})
			return err
		},
		"archive": func(taskID string) error { return d.tasks.Archive(as, seedTenantID, taskID) },
		"link to": func(taskID string) error {
			_, err := d.tasks.CreateRelationship(as, seedTenantID, apptask.CreateRelationshipInput{FromTaskID: own.ID, ToTaskID: taskID, TypeKey: dtask.RelReferences})
			return err
		},
		"child of": func(taskID string) error {
			_, err := d.create(as, seedWorkspaceID, projectNode, "", taskID)
			return err
		},
	}

	count("off", 2)
	links("off", hidden.ID)
	wantCode(t, changes["get"](hidden.ID), accepted)
	wantCode(t, changes["update"](hidden.ID), forbidden)

	limit(true)
	count("on", 1)
	links("on", "")
	for name, change := range changes {
		gone, refused := change(absent), change(hidden.ID)
		if gone == nil || refused == nil || apperrors.CodeOf(gone) != apperrors.CodeOf(refused) ||
			strings.ReplaceAll(gone.Error(), absent, "") != strings.ReplaceAll(refused.Error(), hidden.ID, "") {
			t.Errorf("%s: hidden card = %v, missing card = %v", name, refused, gone)
		}
	}

	// A read that lost its caller shows no card; the platform's own work says so.
	nobody := context.Background()
	page, err := d.tasks.List(nobody, seedTenantID, filter, pagination.PageRequest{})
	wantCode(t, err, apperrors.CodeUnauthorized)
	cursor, total, err := d.tasks.ListCursor(nobody, seedTenantID, filter, pagination.NumberCursorRequest{})
	wantCode(t, err, apperrors.CodeUnauthorized)
	states, err := d.tasks.CountPerState(nobody, seedTenantID, filter)
	wantCode(t, err, apperrors.CodeUnauthorized)
	card, err := d.tasks.Get(nobody, seedTenantID, own.ID)
	wantCode(t, err, apperrors.CodeUnauthorized)
	if page.Total+total != 0 || len(page.Items)+len(cursor.Items)+len(states) != 0 || card != nil {
		t.Errorf("without an identity: %+v, %+v of %d, %v, %+v", page, cursor, total, states, card)
	}
	if page, err := d.tasks.List(platform, seedTenantID, filter, pagination.PageRequest{}); err != nil || page.Total != 2 {
		t.Errorf("system actor: list = %d, %v, want 2", page.Total, err)
	}

	// Agents see the cards they filed only while these are in their scope.
	policy := apppolicy.NewService(postgres.NewPolicyRepo(d.store))
	agents := appagent.NewService(postgres.NewAgentRepo(d.store), nil, nil, nil, policy, nil, nil)
	mustExec(d.ctx, t, d.store, `DELETE FROM agent_filed_cards WHERE agent_id=$1`, seedAgentID)
	mustExec(d.ctx, t, d.store, `INSERT INTO agent_filed_cards (id, tenant_id, agent_id, task_id, kind) VALUES ($1,$2,$3,$4,'follow_up')`,
		id.NewID(), seedTenantID, seedAgentID, hidden.ID)
	filed, err := agents.ListFiled(agent, pagination.PageRequest{})
	scope, scopeErr := policy.ReadScope(agent, seedTenantID)
	if err != nil || scopeErr != nil {
		t.Fatal(err, scopeErr)
	}
	if want := scope.Card(seedWorkspaceID, "", d.website); (filed.Total == 1) != want || (len(filed.Items) == 1) != want {
		t.Errorf("filed cards = %d of %d, in scope = %v", len(filed.Items), filed.Total, want)
	}
}
