package integration

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

type failingPublisher struct{}

func (failingPublisher) Publish(context.Context, devent.Event) error {
	return errors.New("outbox unavailable")
}

// TestTaskArchiveAuthorization checks DELETE /tasks/{id} with the seeded roles:
// only a role with the archive permission may archive, and only in its tenant.
func TestTaskArchiveAuthorization(t *testing.T) {
	ctx, store := requireDatabase(t)
	const otherTenantID = "a0000000-0000-4000-8000-000000000002"
	_, ids := fixtureBoard(t, ctx, store, 1)
	taskID := ids[0]

	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	tasks := apptask.NewService(postgres.NewTaskRepo(store), nil, nil, policies,
		postgres.NewOutboxPublisher(store), store, nil)
	srv := httptest.NewServer(httpserver.NewServer(httpserver.Config{AuthSecret: authSecret},
		httpserver.ServerDeps{Logger: quietLogger(), Tasks: tasks}).Handler())
	defer srv.Close()

	isArchived := func() bool {
		t.Helper()
		return scalar[bool](ctx, t, store, `SELECT archived_at IS NOT NULL FROM tasks WHERE id=$1`, taskID)
	}
	events := func() int64 {
		t.Helper()
		return scalar[int64](ctx, t, store,
			`SELECT count(*) FROM domain_events WHERE type='task.archived' AND aggregate_id=$1`, taskID)
	}
	remove := func(identityID, tenantID, target string) int {
		t.Helper()
		token, err := authx.IssueToken([]byte(authSecret), map[string]any{
			authx.ClaimSub: identityID, authx.ClaimTenant: tenantID, authx.ClaimType: "human",
		}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, srv.URL+"/api/v1/tasks/"+target, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	for _, tc := range []struct {
		name, identity, tenant, target string
		want                           int
	}{
		{"viewer", "a1000000-0000-4000-8000-000000000003", seedTenantID, taskID, http.StatusForbidden},
		{"member", "a1000000-0000-4000-8000-000000000002", seedTenantID, taskID, http.StatusForbidden},
		{"admin of another tenant", "a1000000-0000-4000-8000-000000000011", otherTenantID, taskID, http.StatusNotFound},
		{"unknown card", seedAdminID, seedTenantID, id.NewID(), http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := remove(tc.identity, tc.tenant, tc.target); got != tc.want {
				t.Errorf("status = %d, want %d", got, tc.want)
			}
			if isArchived() || events() != 0 {
				t.Errorf("refused archive changed the card: archived=%v events=%d", isArchived(), events())
			}
		})
	}

	t.Run("a failed event keeps the card", func(t *testing.T) {
		broken := apptask.NewService(postgres.NewTaskRepo(store), nil, nil, policies, failingPublisher{}, store, nil)
		admin := appctx.WithIdentity(ctx, appctx.IdentityContext{ID: seedAdminID, TenantID: seedTenantID, Type: appctx.ActorHuman})
		if err := broken.Archive(admin, seedTenantID, taskID); err == nil {
			t.Error("archive succeeded without its event")
		}
		if isArchived() {
			t.Error("the archive was committed without its event")
		}
	})

	t.Run("tenant admin", func(t *testing.T) {
		if got := remove(seedAdminID, seedTenantID, taskID); got != http.StatusOK {
			t.Errorf("status = %d, want 200", got)
		}
		if !isArchived() || events() != 1 {
			t.Errorf("archived=%v events=%d, want true and 1", isArchived(), events())
		}
	})
}
