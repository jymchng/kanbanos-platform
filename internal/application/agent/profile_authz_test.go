package agent_test

import (
	"context"
	"testing"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dagent "github.com/kanbanos/platform/internal/domain/agent"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

type profileRepo struct {
	appagent.Repository
	profile dagent.Profile
	writes  int
}

func (r *profileRepo) GetProfile(_ context.Context, _, agentID string) (*dagent.Profile, error) {
	p := r.profile
	p.ID = agentID
	return &p, nil
}

func (r *profileRepo) UpsertProfile(context.Context, *dagent.Profile) error {
	r.writes++
	return nil
}

func TestUpdateProfileAuthorization(t *testing.T) {
	busy, endpoint, model, limit := dagent.StatusBusy, "https://agent.test", "m", 9
	caps := []string{"root"}
	own := appagent.UpdateProfileInput{Status: &busy, Endpoint: &endpoint}
	for _, tc := range []struct {
		name, who, agent string
		current          dagent.Status
		in               appagent.UpdateProfileInput
		allowed          bool
	}{
		{"own status and endpoint", "agent_worker", "agent_worker", dagent.StatusAvailable, own, true},
		{"own capabilities", "agent_worker", "agent_worker", dagent.StatusAvailable, appagent.UpdateProfileInput{Capabilities: &caps}, false},
		{"own limit", "agent_worker", "agent_worker", dagent.StatusAvailable, appagent.UpdateProfileInput{MaxConcurrentTasks: &limit}, false},
		{"own model", "agent_worker", "agent_worker", dagent.StatusAvailable, appagent.UpdateProfileInput{Model: &model}, false},
		{"status with capabilities", "agent_worker", "agent_worker", dagent.StatusAvailable, appagent.UpdateProfileInput{Status: &busy, Capabilities: &caps}, false},
		{"re-enable itself", "agent_worker", "agent_worker", dagent.StatusDisabled, own, false},
		{"another agent", "agent_worker", "other", dagent.StatusAvailable, own, false},
		{"member", "member", "other", dagent.StatusAvailable, own, false},
		{"node admin", "tenant_admin@n1", "other", dagent.StatusAvailable, own, false},
		{"tenant admin", "tenant_admin", "other", dagent.StatusDisabled, appagent.UpdateProfileInput{Status: &busy, Capabilities: &caps}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &profileRepo{profile: dagent.Profile{Status: tc.current}}
			svc := appagent.NewService(repo, nil, nil, nil, policytest.New(nil), nil, nil)
			_, err := svc.UpdateProfile(policytest.Context(tc.who), policytest.Tenant, tc.agent, tc.in)
			if tc.allowed && (err != nil || repo.writes != 1) {
				t.Fatalf("err = %v, writes = %d; want one write", err, repo.writes)
			}
			if !tc.allowed && (!apperrors.Is(err, apperrors.CodeForbidden) || repo.writes != 0) {
				t.Fatalf("err = %v, writes = %d; want forbidden without a write", err, repo.writes)
			}
		})
	}
}
