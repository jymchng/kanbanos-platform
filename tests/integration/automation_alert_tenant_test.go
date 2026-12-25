package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

const (
	otherTenantID = "a0000000-0000-4000-8000-000000000002" // helix, from the demo seed
	otherAdminID  = "a1000000-0000-4000-8000-000000000011" // dana, tenant admin of helix
)

func fixtureAutomation(ctx context.Context, t *testing.T, store *postgres.Store, tenantID string) string {
	t.Helper()
	automationID := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO automation_definitions (id, tenant_id, key, name, enabled, trigger, created_by)
		VALUES ($1::uuid, $2, $3, 'Fixture rule', FALSE, '{"type":"task_stale"}', 'test')`, automationID, tenantID, "fixture_"+automationID)
	t.Cleanup(func() {
		if _, err := store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, automationID); err != nil {
			t.Errorf("clean up automation: %v", err)
		}
	})
	return automationID
}

// TestAlertMuteIsScopedToTheTenant drives both mute routes as administrators
// of two tenants. An automation of another tenant is not found, nothing is
// stored, and the owner's state does not change.
func TestAlertMuteIsScopedToTheTenant(t *testing.T) {
	ctx, store := requireDatabase(t)
	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	handler := httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{
		Logger: quietLogger(), Automations: appautomation.NewService(postgres.NewAutomationRepo(store), policies, nil),
	}).Handler()
	call := func(token, method, automationID string) *httptest.ResponseRecorder {
		body := ""
		if method == http.MethodPost {
			body = `{"minutes":5,"reason":"fixture"}`
		}
		req := httptest.NewRequest(method, "/api/v1/automations/"+automationID+"/alert-mute", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	owner := seededToken(t)
	other, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: otherAdminID, authx.ClaimTenant: otherTenantID, authx.ClaimType: "human",
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	stored := func(automationID string) string {
		return scalar[string](ctx, t, store,
			`SELECT COALESCE((SELECT s::text FROM automation_alert_state s WHERE automation_id=$1), 'none')`, automationID)
	}

	for _, tc := range []struct {
		name  string
		muted bool
	}{{"without a state", false}, {"with the owner's mute", true}} {
		t.Run(tc.name, func(t *testing.T) {
			automationID := fixtureAutomation(ctx, t, store, seedTenantID)
			if tc.muted {
				if rec := call(owner, http.MethodPost, automationID); rec.Code != http.StatusOK {
					t.Fatalf("owner mute = %d %s", rec.Code, rec.Body)
				}
			}
			before := stored(automationID)
			for _, method := range []string{http.MethodPost, http.MethodDelete} {
				rec := call(other, method, automationID)
				if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), seedTenantID) {
					t.Errorf("%s from another tenant = %d %s, want 404", method, rec.Code, rec.Body)
				}
				if after := stored(automationID); after != before {
					t.Errorf("%s from another tenant changed the state:\n%s\n%s", method, before, after)
				}
			}
			for _, method := range []string{http.MethodPost, http.MethodDelete} {
				if rec := call(owner, method, automationID); rec.Code != http.StatusOK {
					t.Errorf("owner %s = %d %s", method, rec.Code, rec.Body)
				}
			}
		})
	}
	if rec := call(other, http.MethodPost, fixtureAutomation(ctx, t, store, otherTenantID)); rec.Code != http.StatusOK {
		t.Errorf("the other administrator on its own automation = %d %s", rec.Code, rec.Body)
	}
	if rec := call(owner, http.MethodPost, id.NewID()); rec.Code != http.StatusNotFound {
		t.Errorf("unknown automation = %d %s, want 404", rec.Code, rec.Body)
	}
}

// TestAlertStateTenantRepair runs migration 50 on one misplaced and one
// correct row.
func TestAlertStateTenantRepair(t *testing.T) {
	ctx, store := requireDatabase(t)
	migration, err := os.ReadFile("../../migrations/000050_alert_state_tenant.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		storedTenant string
		keepsMute    bool
	}{"misplaced": {otherTenantID, false}, "correct": {seedTenantID, true}} {
		automationID := fixtureAutomation(ctx, t, store, seedTenantID)
		mustExec(ctx, t, store, `INSERT INTO automation_alert_state (id, tenant_id, automation_id, consecutive_failures, muted_until, mute_reason)
			VALUES ($1::uuid, $2, $3, 4, now() + interval '1 hour', 'reason')`, id.NewID(), tc.storedTenant, automationID)
		mustExec(ctx, t, store, string(migration))
		state, err := postgres.NewAutomationRepo(store).GetAlertState(ctx, seedTenantID, automationID)
		if err != nil {
			t.Fatalf("%s: owner reads the state: %v", name, err)
		}
		if (state.MutedUntil != nil) != tc.keepsMute || state.ConsecutiveFailures != 4 {
			t.Errorf("%s: state = %+v, keeps mute = %v", name, state, tc.keepsMute)
		}
	}
}
