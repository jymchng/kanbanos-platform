package http

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
)

type allowAutomationEnforcer struct{}

func (allowAutomationEnforcer) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: true}
}

func routingWarningsServer() *Server {
	return NewServer(Config{AuthSecret: "test"}, ServerDeps{
		Automations: appautomation.NewService(nil, allowAutomationEnforcer{}, nil),
	})
}

func TestAnalyzeAutomationRoutingHandlerReturnsWarnings(t *testing.T) {
	srv := routingWarningsServer()
	body := `{"alert_routing":[{"recipients":["a"]},{"priorities":["critical"],"recipients":["b"]}]}`
	req := httptest.NewRequest("POST", "/api/v1/automations/routing-warnings", strings.NewReader(body))
	req = req.WithContext(appctx.WithIdentity(req.Context(), appctx.IdentityContext{
		ID: "user-1", TenantID: "tenant-1", Type: appctx.ActorHuman,
	}))
	rec := httptest.NewRecorder()

	srv.handleAnalyzeAutomationRouting(rec, req)

	if rec.Code != 200 {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Data struct {
			Warnings []dautomation.RoutingWarning `json:"warnings"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Data.Warnings) == 0 {
		t.Fatal("expected warnings for a rule after a catch-all")
	}
	if out.Data.Warnings[0].Code != dautomation.WarningUnreachableRule {
		t.Fatalf("first warning = %q, want %q", out.Data.Warnings[0].Code, dautomation.WarningUnreachableRule)
	}
}

func TestAnalyzeAutomationRoutingHandlerRequiresIdentity(t *testing.T) {
	srv := routingWarningsServer()
	req := httptest.NewRequest("POST", "/api/v1/automations/routing-warnings", strings.NewReader(`{"alert_routing":[]}`))
	rec := httptest.NewRecorder()

	srv.handleAnalyzeAutomationRouting(rec, req)

	if rec.Code != 401 {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func (allowAutomationEnforcer) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}
