package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	appboard "github.com/kanbanos/platform/internal/application/board"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptenant "github.com/kanbanos/platform/internal/application/tenant"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

// saveResult is what one save of a record answered.
type saveResult struct {
	status  int
	version int
	details map[string]any
}

// saveFunc saves a record under a name. An expected version of 0 is not sent.
type saveFunc func(name string, expected int) saveResult

// TestSettingsSavesDetectConcurrentChanges saves tenant, workspace and board
// settings against PostgreSQL: a save based on an old version is refused, one
// without a version is not, and of two simultaneous saves exactly one wins.
func TestSettingsSavesDetectConcurrentChanges(t *testing.T) {
	ctx, store := requireDatabase(t)
	boardID, _ := fixtureBoard(t, ctx, store, 0)
	workspaceID := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO workspaces (id, tenant_id, name, slug, status, created_at, updated_at)
		VALUES ($1::uuid, $2, 'Settings', $3, 'active', now(), now())`, workspaceID, seedTenantID, "settings-"+workspaceID)
	query := func(sql string, args ...any) string {
		t.Helper()
		rows, err := store.Query(ctx, sql, args...)
		if err != nil {
			t.Fatal(err)
		}
		value, err := pgx.CollectExactlyOneRow(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	tenantName := query(`SELECT name FROM tenants WHERE id=$1`, seedTenantID)
	t.Cleanup(func() {
		clean := context.Background()
		mustExec(clean, t, store, `UPDATE tenants SET name=$2 WHERE id=$1`, seedTenantID, tenantName)
		mustExec(clean, t, store, `DELETE FROM workspaces WHERE id=$1`, workspaceID)
	})

	locker, err := pgx.Connect(ctx, databaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = locker.Close(context.Background()) }()

	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	tenants := apptenant.NewService(postgres.NewTenantRepo(store), policies)
	handler := httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{
		Logger: quietLogger(), Tenants: tenants,
		Boards: appboard.NewService(postgres.NewBoardRepo(store), nil, transferWorkflowSource{}, policies),
	}).Handler()
	token := seededToken(t)

	// body is the smallest valid save; the version is left out when it is 0.
	body := func(name string, expected int, extra string) string {
		if expected != 0 {
			extra += fmt.Sprintf(`,"expected_version":%d`, expected)
		}
		return fmt.Sprintf(`{"name":%q%s}`, name, extra)
	}
	put := func(path, extra string) saveFunc {
		return func(name string, expected int) saveResult {
			req := httptest.NewRequest(http.MethodPut, "/api/v1"+path, strings.NewReader(body(name, expected, extra)))
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			var out struct {
				Data struct {
					Version int `json:"version"`
					Error   struct {
						Details map[string]any `json:"details"`
					} `json:"error"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Errorf("PUT %s: %v (%s)", path, err, rec.Body)
			}
			return saveResult{rec.Code, out.Data.Version, out.Data.Error.Details}
		}
	}
	// No route updates a workspace, so its service is called directly.
	saveWorkspace := func(name string, expected int) saveResult {
		var in apptenant.CreateWorkspaceInput
		if err := json.Unmarshal([]byte(body(name, expected, "")), &in); err != nil {
			t.Error(err)
		}
		as := appctx.WithIdentity(ctx, appctx.IdentityContext{ID: seedHumanID, TenantID: seedTenantID, Type: appctx.ActorHuman})
		w, err := tenants.UpdateWorkspace(as, seedTenantID, workspaceID, in)
		if err != nil {
			var appErr *apperrors.AppError
			if !errors.As(err, &appErr) || appErr.Code != apperrors.CodeConcurrencyConflict {
				t.Errorf("update workspace: %v", err)
				return saveResult{}
			}
			raw, _ := json.Marshal(appErr.Details)
			var details map[string]any
			_ = json.Unmarshal(raw, &details)
			return saveResult{status: http.StatusConflict, details: details}
		}
		raw, _ := json.Marshal(w)
		var out struct {
			Version int `json:"version"`
		}
		_ = json.Unmarshal(raw, &out)
		return saveResult{status: http.StatusOK, version: out.Version}
	}

	for _, tc := range []struct {
		table, id string
		save      saveFunc
	}{
		{"tenants", seedTenantID, put("/tenants/"+seedTenantID, "")},
		{"workspaces", workspaceID, saveWorkspace},
		{"board_definitions", boardID, put("/boards/"+boardID, `,"columns":[{"key":"backlog","label":"Backlog","state_keys":["backlog"]}]`)},
	} {
		t.Run(tc.table, func(t *testing.T) {
			storedName := func() string {
				return query(`SELECT name FROM `+tc.table+` WHERE id=$1::uuid`, tc.id)
			}

			opened := tc.save("Opened", 0)
			if opened.status != http.StatusOK || opened.version == 0 {
				t.Errorf("save without a version = %+v, want 200 and a version", opened)
			}
			first := tc.save("First", opened.version)
			if first.status != http.StatusOK || first.version != opened.version+1 {
				t.Errorf("save on the current version = %+v, want 200 and version %d", first, opened.version+1)
			}
			stale := max(opened.version, 1)
			late := tc.save("Second", stale)
			if late.status != http.StatusConflict || storedName() != "First" {
				t.Errorf("save on an old version = %d and stored %q, want 409 and First", late.status, storedName())
			}
			if fmt.Sprint(late.details["current_version"], late.details["expected_version"]) != fmt.Sprint(first.version, stale) {
				t.Errorf("409 details = %v, want current_version %d and expected_version %d", late.details, first.version, stale)
			}
			if diff, _ := json.Marshal(late.details["field_diff"]); string(diff) != `{"name":{"current":"First","submitted":"Second"}}` {
				t.Errorf("409 field_diff = %s", diff)
			}

			// Both saves read the record while its row is locked, so both have
			// passed every check made before the write when the lock is released.
			lock, err := locker.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = lock.Rollback(context.Background()) }()
			if _, err := lock.Exec(ctx, `SELECT 1 FROM `+tc.table+` WHERE id=$1::uuid FOR UPDATE`, tc.id); err != nil {
				t.Fatal(err)
			}
			results := make(chan saveResult, 2)
			for _, name := range []string{"Alice", "Bob"} {
				go func() { results <- tc.save(name, max(first.version, 1)) }()
			}
			for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if query(`SELECT count(*)::text FROM pg_stat_activity WHERE datname=current_database()
					AND wait_event_type='Lock' AND query LIKE '%UPDATE '||$1::text||'%'`, tc.table) == "2" {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the two saves did not both wait for the row")
				}
			}
			if err := lock.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			byStatus := map[int]int{}
			for range 2 {
				byStatus[(<-results).status]++
			}
			if byStatus[http.StatusOK] != 1 || byStatus[http.StatusConflict] != 1 {
				t.Errorf("two saves at once = %v, want one 200 and one 409", byStatus)
			}
		})
	}
}
