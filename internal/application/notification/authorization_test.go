package notification_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	appnotification "github.com/kanbanos/platform/internal/application/notification"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// policyRepo grants each identity the tenant role of the same name, with the
// seeded permissions; "nodeadmin" administers a workspace only.
type policyRepo struct{ apppolicy.Repository }

func (policyRepo) MembershipsForIdentity(_ context.Context, _, id string) ([]apppolicy.MembershipRow, error) {
	if id == "nodeadmin" {
		return []apppolicy.MembershipRow{
			{ResourceType: "workspace", ResourceID: "w1", RoleKeys: []string{"tenant_admin"}},
			{ResourceType: "tenant", RoleKeys: []string{"viewer"}},
		}, nil
	}
	return []apppolicy.MembershipRow{{ResourceType: "tenant", RoleKeys: []string{id}}}, nil
}

func (policyRepo) RolesByKeys(_ context.Context, _ string, keys []string) ([]dpolicy.Role, error) {
	perms := map[string][]string{
		"tenant_admin": {"view", "create", "edit", "delete", "configure"},
		"member":       {"view", "create", "edit"},
		"viewer":       {"view"},
	}
	var out []dpolicy.Role
	for _, k := range keys {
		out = append(out, dpolicy.Role{Key: k, Permissions: perms[k]})
	}
	return out, nil
}

func (policyRepo) ListRules(context.Context, string) ([]dpolicy.Rule, error) { return nil, nil }

func (policyRepo) LimitsReading(context.Context, string) (bool, error) { return false, nil }

func testPolicy() apppolicy.Reader { return apppolicy.NewService(policyRepo{}) }

func TestWebhookManagementNeedsConfigure(t *testing.T) {
	url := "https://example.test/hook"
	calls := map[string]func(*appnotification.Service, context.Context, string) error{
		"CreateWebhook": func(s *appnotification.Service, ctx context.Context, tenant string) error {
			_, _, err := s.CreateWebhook(ctx, tenant, appnotification.CreateWebhookInput{URL: url})
			return err
		},
		"UpdateWebhook": func(s *appnotification.Service, ctx context.Context, tenant string) error {
			_, err := s.UpdateWebhook(ctx, tenant, "e1", appnotification.UpdateWebhookInput{URL: &url})
			return err
		},
		"GetWebhook": func(s *appnotification.Service, ctx context.Context, tenant string) error {
			_, err := s.GetWebhook(ctx, tenant, "e1")
			return err
		},
		"ListWebhooks": func(s *appnotification.Service, ctx context.Context, tenant string) error {
			_, err := s.ListWebhooks(ctx, tenant)
			return err
		},
		"DeleteWebhook": func(s *appnotification.Service, ctx context.Context, tenant string) error {
			return s.DeleteWebhook(ctx, tenant, "e1")
		},
		"TestWebhook": func(s *appnotification.Service, ctx context.Context, tenant string) error {
			_, err := s.TestWebhook(ctx, tenant, "e1")
			return err
		},
		"ListWebhookDeliveries": func(s *appnotification.Service, ctx context.Context, tenant string) error {
			_, err := s.ListWebhookDeliveries(ctx, tenant, "", pagination.PageRequest{})
			return err
		},
		"GetWebhookDelivery": func(s *appnotification.Service, ctx context.Context, tenant string) error {
			_, err := s.GetWebhookDelivery(ctx, tenant, "d1")
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			repo := &fakeRepo{
				webhooks:   []dnotification.WebhookEndpoint{{ID: "e1", TenantID: "t1", URL: "https://old.test", Active: true}},
				deliveries: []dnotification.WebhookDelivery{{ID: "d1", TenantID: "t1", EndpointID: "e1"}},
			}
			svc := appnotification.NewService(repo, testPolicy())
			for _, who := range []string{"viewer", "member", "nodeadmin"} {
				if err := call(svc, agentCtx(who), "t1"); !apperrors.Is(err, apperrors.CodeForbidden) {
					t.Errorf("%s: err = %v, want forbidden", who, err)
				}
			}
			if err := call(svc, context.Background(), "t1"); !apperrors.Is(err, apperrors.CodeUnauthorized) {
				t.Errorf("no identity: err = %v, want unauthorized", err)
			}
			if err := call(svc, agentCtx("tenant_admin"), "t2"); !apperrors.Is(err, apperrors.CodeTenantMismatch) {
				t.Errorf("other tenant: err = %v, want tenant mismatch", err)
			}
			if len(repo.webhooks) != 1 || repo.webhooks[0].URL != "https://old.test" || len(repo.deliveries) != 1 {
				t.Fatalf("a refused call changed state: %+v %+v", repo.webhooks, repo.deliveries)
			}
			if err := call(svc, agentCtx("tenant_admin"), "t1"); err != nil {
				t.Errorf("tenant_admin: %v", err)
			}
		})
	}
}

func TestNotificationRuleOwnership(t *testing.T) {
	repo := &fakeRepo{rules: []dnotification.Rule{
		{ID: "r-viewer", TenantID: "t1", OwnerID: "viewer"},
		{ID: "r-member", TenantID: "t1", OwnerID: "member"},
	}}
	svc := appnotification.NewService(repo, testPolicy())
	upsert := func(who, owner string) error {
		rule, err := svc.UpsertRule(agentCtx(who), "t1", appnotification.UpsertRuleInput{OwnerID: owner})
		if err == nil && owner != "" && rule.OwnerID != owner {
			t.Errorf("rule owner = %q, want %q", rule.OwnerID, owner)
		}
		return err
	}
	list := func(who, owner string) error {
		_, err := svc.ListRules(agentCtx(who), "t1", owner)
		return err
	}
	remove := func(who, id string) error { return svc.DeleteRule(agentCtx(who), "t1", id) }

	for name, err := range map[string]error{
		"upsert own":         upsert("viewer", "viewer"),
		"upsert default":     upsert("viewer", ""),
		"list own":           list("viewer", "viewer"),
		"delete own":         remove("viewer", "r-viewer"),
		"admin upsert other": upsert("tenant_admin", "member"),
		"admin list other":   list("tenant_admin", "member"),
		"admin delete other": remove("tenant_admin", "r-member"),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	repo.deletedRules = nil
	for name, err := range map[string]error{
		"upsert other":     upsert("member", "viewer"),
		"list other":       list("member", "viewer"),
		"list tenant-wide": list("member", ""),
		"delete other":     remove("member", "r-viewer"),
		"delete unknown":   remove("member", "missing"),
	} {
		if !apperrors.Is(err, apperrors.CodeForbidden) {
			t.Errorf("%s: err = %v, want forbidden", name, err)
		}
	}
	if len(repo.deletedRules) != 0 {
		t.Errorf("refused deletes reached the repository: %v", repo.deletedRules)
	}
}

// deliverTo sends one delivery to url and returns the recorded outcome.
func deliverTo(t *testing.T, url string, opts ...appnotification.Option) appnotification.WebhookAttemptResult {
	t.Helper()
	repo := &fakeRepo{claimed: []dnotification.WebhookDelivery{{
		ID: "d1", TenantID: "t1", EndpointID: "e1", EventType: "task.created", Payload: json.RawMessage(`{}`),
		MaxAttempts: 3, TargetURL: url, Secret: "s", EndpointActive: true,
	}}}
	svc := appnotification.NewService(repo, testPolicy(), opts...)
	if _, err := svc.DeliverDueWebhooks(context.Background(), 1); err != nil {
		t.Fatalf("DeliverDueWebhooks: %v", err)
	}
	if len(repo.completed) != 1 {
		t.Fatalf("completions = %+v, want 1", repo.completed)
	}
	return repo.completed[0].Result
}

func TestDeliverWebhookRefusesInternalAddresses(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("internal secret"))
	}))
	defer srv.Close()
	port := srv.URL[strings.LastIndex(srv.URL, ":"):]

	// "localhost" is a name that passes URL validation and only turns out to
	// be internal once it is resolved.
	for _, host := range []string{"127.0.0.1", "localhost", "[::ffff:127.0.0.1]", "0.0.0.0"} {
		res := deliverTo(t, "http://"+host+port)
		if res.Status != dnotification.WebhookRetrying || res.ResponseStatus != 0 || res.ResponseBody != "" {
			t.Errorf("%s: result = %+v, want a failed attempt without a response", host, res)
		}
		if !strings.HasPrefix(res.LastError, "refused:") {
			t.Errorf("%s: error = %q, want a refusal", host, res.LastError)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the internal server received %d requests", n)
	}

	// The same receiver is reachable once its range is opted in.
	if res := deliverTo(t, "http://localhost"+port, fastWebhooks(3)); res.Status != dnotification.WebhookDelivered || res.ResponseBody != "internal secret" {
		t.Fatalf("allowlisted delivery = %+v, want delivered", res)
	}
}

func TestDeliverWebhookDoesNotFollowRedirects(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer target.Close()
	// Both servers are allowlisted, so only the redirect policy protects target.
	for _, location := range []string{target.URL, "http://169.254.169.254/latest/meta-data/"} {
		for _, code := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			srv := httptest.NewServer(http.RedirectHandler(location, code))
			res := deliverTo(t, srv.URL, fastWebhooks(3))
			srv.Close()
			if res.Status != dnotification.WebhookRetrying || res.ResponseStatus != code || !strings.Contains(res.LastError, "redirects are not followed") {
				t.Errorf("%d to %s: result = %+v, want a failed attempt", code, location, res)
			}
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the redirect target received %d requests", n)
	}
}
