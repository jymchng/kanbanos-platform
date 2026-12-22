package automation_test

import (
	"context"
	"testing"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func TestSimulateRoutingExplainsMatchAndFallback(t *testing.T) {
	def := alertDef(dautomation.ExecutionPolicy{
		AlertChannels:           []string{"in_app", "email"},
		AlertFallbackRecipients: []string{"a1000000-0000-4000-8000-000000000003"},
		AlertRouting: []dautomation.AlertRoute{
			{Priorities: []string{"critical"}, Recipients: []string{"a1000000-0000-4000-8000-000000000002"}},
			{Enabled: boolPtr(false), TypeKeys: []string{"bug"}, Recipients: []string{"a1000000-0000-4000-8000-000000000004"}},
		},
	})
	repo := &fakeAutoRepo{enabled: []dautomation.Definition{def}}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, &fakeExecutor{})
	ctx := context.Background()

	sim, err := svc.SimulateRouting(ctx, "t1", def.ID,
		dautomation.AlertTaskContext{Priority: "critical", TypeKey: "bug"})
	if err != nil {
		t.Fatalf("SimulateRouting: %v", err)
	}
	if sim.MatchedRule != 0 || len(sim.Recipients) != 1 || sim.Recipients[0] != "a1000000-0000-4000-8000-000000000002" {
		t.Errorf("simulation = %+v, want rule 0 and its recipient", sim)
	}
	if len(sim.Channels) != 2 {
		t.Errorf("channels = %v, want the configured two", sim.Channels)
	}
	if len(sim.FallbackChain) < 2 || !sim.FallbackChain[0].Used || sim.FallbackChain[0].Reason != "first match" {
		t.Errorf("chain = %+v, want the matched rule marked", sim.FallbackChain)
	}
	if sim.FallbackChain[1].Reason != "disabled" {
		t.Errorf("disabled rule reason = %q", sim.FallbackChain[1].Reason)
	}

	sim, err = svc.SimulateRouting(ctx, "t1", def.ID, dautomation.AlertTaskContext{Priority: "low"})
	if err != nil {
		t.Fatalf("SimulateRouting: %v", err)
	}
	if sim.MatchedRule != -1 || sim.Recipients[0] != "a1000000-0000-4000-8000-000000000003" {
		t.Errorf("fallback simulation = %+v", sim)
	}
	foundFallback := false
	for _, candidate := range sim.FallbackChain {
		if candidate.Source == "fallback recipients" && candidate.Used {
			foundFallback = true
		}
	}
	if !foundFallback {
		t.Errorf("fallback chain does not mark the fallback: %+v", sim.FallbackChain)
	}
}

func TestSimulateRoutingRequiresConfigure(t *testing.T) {
	def := alertDef(dautomation.ExecutionPolicy{
		AlertRouting: []dautomation.AlertRoute{{Recipients: []string{"a1000000-0000-4000-8000-000000000002"}}},
	})
	repo := &fakeAutoRepo{enabled: []dautomation.Definition{def}}
	svc := appautomation.NewService(repo, policytest.New(nil), &fakeExecutor{})

	_, err := svc.SimulateRouting(policytest.Context("viewer"), "t1", def.ID,
		dautomation.AlertTaskContext{Priority: "critical"})
	if !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("err = %v, want forbidden for an identity without configure", err)
	}
}

func boolPtr(value bool) *bool { return &value }
