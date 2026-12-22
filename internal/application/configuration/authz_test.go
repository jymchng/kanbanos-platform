package configuration_test

import (
	"context"
	"encoding/json"
	"testing"

	appconfig "github.com/kanbanos/platform/internal/application/configuration"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dconfig "github.com/kanbanos/platform/internal/domain/configuration"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func TestConfigurationWritesNeedConfigure(t *testing.T) {
	doc := json.RawMessage(`{"name":"n"}`)
	draft := appconfig.CreateDraftInput{Domain: dconfig.DomainTemplate, Key: "tpl", Name: "Template", Document: doc}
	writes := map[string]func(*appconfig.Service, context.Context, string) error{
		"CreateDraft": func(s *appconfig.Service, ctx context.Context, _ string) error {
			in := draft
			in.Key = "other"
			_, err := s.CreateDraft(ctx, "t1", "u", in)
			return err
		},
		"UpdateDraft": func(s *appconfig.Service, ctx context.Context, id string) error {
			_, err := s.UpdateDraft(ctx, "t1", "u", id, json.RawMessage(`{"name":"changed"}`), "")
			return err
		},
		"Publish": func(s *appconfig.Service, ctx context.Context, id string) error {
			_, err := s.Publish(ctx, "t1", "u", id, "")
			return err
		},
		"DeprecateDefinition": func(s *appconfig.Service, ctx context.Context, id string) error {
			return s.DeprecateDefinition(ctx, "t1", id)
		},
		"ArchiveDefinition": func(s *appconfig.Service, ctx context.Context, id string) error {
			return s.ArchiveDefinition(ctx, "t1", id)
		},
		"Import": func(s *appconfig.Service, ctx context.Context, _ string) error {
			_, _, err := s.Import(ctx, "t1", "u", &dconfig.ImportDocument{Format: "kanbanos.config/v1", Definitions: []dconfig.ExportedDefinition{{
				Domain: dconfig.DomainTemplate, Key: "imported", Name: "Imported", Versions: []dconfig.ExportedVersion{{Version: 1, Document: doc}},
			}}})
			return err
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			repo := newFakeConfigRepo()
			svc := appconfig.NewService(repo, policytest.New(nil))
			hooks := 0
			svc.RegisterHook(dconfig.DomainTemplate, func(context.Context, *dconfig.Definition, int, json.RawMessage) error {
				hooks++
				return nil
			})
			// No identity: the platform itself, as in seeding.
			def, err := svc.CreateDraft(context.Background(), "t1", "system", draft)
			if err != nil {
				t.Fatalf("system CreateDraft: %v", err)
			}
			before, _ := json.Marshal([]any{repo.defs, repo.versions})
			for _, who := range []string{"viewer", "member", "agent_worker", "tenant_admin@n1"} {
				if err := write(svc, policytest.Context(who), def.ID); !apperrors.Is(err, apperrors.CodeForbidden) {
					t.Errorf("%s: err = %v, want forbidden", who, err)
				}
			}
			if after, _ := json.Marshal([]any{repo.defs, repo.versions}); string(after) != string(before) || hooks != 0 {
				t.Fatalf("a refused write changed the configuration:\n%s\n%s", before, after)
			}
			if err := write(svc, policytest.Context("tenant_admin"), def.ID); err != nil {
				t.Errorf("tenant_admin: %v", err)
			}
			if name == "Publish" && hooks != 1 {
				t.Errorf("publication hooks ran %d times, want 1", hooks)
			}
		})
	}
}
