package automation_test

import (
	"context"
	"encoding/json"
	"testing"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

type writeCountingRepo struct {
	*fakeAutoRepo
	writes int
}

func (r *writeCountingRepo) CreateDefinition(context.Context, *dautomation.Definition) error {
	r.writes++
	return nil
}
func (r *writeCountingRepo) UpdateDefinition(context.Context, *dautomation.Definition) error {
	r.writes++
	return nil
}
func (r *writeCountingRepo) DeleteDefinition(context.Context, string, string) error {
	r.writes++
	return nil
}

func TestAutomationWritesNeedConfigure(t *testing.T) {
	in := appautomation.CreateInput{
		Key: "auto", Name: "Auto",
		Trigger: dautomation.TriggerSpec{Type: dautomation.TriggerWorkflowTransition},
		Actions: []dautomation.Action{{Type: dautomation.ActionAddTag, Config: json.RawMessage(`{"tag_key":"bug"}`)}},
	}
	for name, write := range map[string]func(*appautomation.Service, context.Context) error{
		"Create": func(s *appautomation.Service, ctx context.Context) error { _, err := s.Create(ctx, in); return err },
		"Update": func(s *appautomation.Service, ctx context.Context) error {
			_, err := s.Update(ctx, "t1", "a1", in)
			return err
		},
		"Delete": func(s *appautomation.Service, ctx context.Context) error { return s.Delete(ctx, "t1", "a1", 0) },
	} {
		t.Run(name, func(t *testing.T) {
			repo := &writeCountingRepo{fakeAutoRepo: &fakeAutoRepo{enabled: []dautomation.Definition{{ID: "a1", TenantID: "t1", Key: "auto"}}}}
			svc := appautomation.NewService(repo, policytest.New(nil), &fakeExecutor{})
			for _, who := range []string{"viewer", "member", "agent_worker", "tenant_admin@n1"} {
				if err := write(svc, policytest.Context(who)); !apperrors.Is(err, apperrors.CodeForbidden) {
					t.Errorf("%s: err = %v, want forbidden", who, err)
				}
			}
			if repo.writes != 0 {
				t.Fatalf("refused calls wrote %d times", repo.writes)
			}
			if err := write(svc, policytest.Context("tenant_admin")); err != nil || repo.writes != 1 {
				t.Errorf("tenant_admin: err = %v, writes = %d", err, repo.writes)
			}
		})
	}
}
