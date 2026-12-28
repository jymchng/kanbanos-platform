package tenant_test

import (
	"context"
	"testing"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptenant "github.com/kanbanos/platform/internal/application/tenant"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtenant "github.com/kanbanos/platform/internal/domain/tenant"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

type memRepo struct {
	tenants map[string]*dtenant.Tenant
	writes  int
}

func (*memRepo) InTx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (r *memRepo) write() error { r.writes++; return nil }

func (r *memRepo) CreateTenant(context.Context, *dtenant.Tenant) error { return r.write() }
func (r *memRepo) GetTenant(_ context.Context, id string) (*dtenant.Tenant, error) {
	if t, ok := r.tenants[id]; ok {
		c := *t
		return &c, nil
	}
	return nil, apperrors.NotFound("tenant not found")
}
func (r *memRepo) GetTenantBySlug(_ context.Context, slug string) (*dtenant.Tenant, error) {
	for _, t := range r.tenants {
		if t.Slug == slug {
			return t, nil
		}
	}
	return nil, apperrors.NotFound("tenant not found")
}
func (r *memRepo) ListTenants(context.Context, pagination.PageRequest) ([]dtenant.Tenant, int64, error) {
	var out []dtenant.Tenant
	for _, t := range r.tenants {
		out = append(out, *t)
	}
	return out, int64(len(out)), nil
}
func (r *memRepo) UpdateTenant(context.Context, *dtenant.Tenant, int) error       { return r.write() }
func (r *memRepo) ArchiveTenant(context.Context, string, time.Time) error         { return r.write() }
func (r *memRepo) CreateWorkspace(context.Context, *dtenant.Workspace) error      { return r.write() }
func (r *memRepo) UpdateWorkspace(context.Context, *dtenant.Workspace, int) error { return r.write() }
func (r *memRepo) ArchiveWorkspace(context.Context, string, string, time.Time) error {
	return r.write()
}
func (r *memRepo) GetWorkspace(_ context.Context, tenantID, id string) (*dtenant.Workspace, error) {
	return &dtenant.Workspace{ID: id, TenantID: tenantID}, nil
}
func (r *memRepo) GetWorkspaceBySlug(context.Context, string, string) (*dtenant.Workspace, error) {
	return nil, apperrors.NotFound("workspace not found")
}
func (r *memRepo) ListWorkspaces(context.Context, string, pagination.PageRequest) ([]dtenant.Workspace, int64, error) {
	return nil, 0, nil
}

// policyRepo grants each identity the role of the same name.
type policyRepo struct{ apppolicy.Repository }

func (policyRepo) MembershipsForIdentity(_ context.Context, tenantID, id string) ([]apppolicy.MembershipRow, error) {
	if tenantID != "t1" {
		return nil, nil
	}
	if id == "nodeadmin" {
		return []apppolicy.MembershipRow{
			{ResourceType: "hierarchy_node", ResourceID: "n1", RoleKeys: []string{"admin"}},
			{ResourceType: "workspace", ResourceID: "w1", RoleKeys: []string{"admin"}},
			{ResourceType: "tenant", RoleKeys: []string{"viewer"}},
		}, nil
	}
	return []apppolicy.MembershipRow{{ResourceType: "tenant", RoleKeys: []string{id}}}, nil
}
func (policyRepo) RolesByKeys(_ context.Context, _ string, keys []string) ([]dpolicy.Role, error) {
	perms := map[string][]string{"admin": {"view", "configure"}, "member": {"view", "edit"}, "viewer": {"view"}}
	var out []dpolicy.Role
	for _, k := range keys {
		out = append(out, dpolicy.Role{Key: k, Permissions: perms[k]})
	}
	return out, nil
}
func (policyRepo) ListRules(context.Context, string) ([]dpolicy.Rule, error) { return nil, nil }
func (policyRepo) Placement(_ context.Context, _ string, ref apppolicy.PlaceRef) (apppolicy.Placement, error) {
	return apppolicy.Placement{NodePath: []string{ref.NodeID}, BoardID: ref.BoardID}, nil
}

func fixture() (*apptenant.Service, *memRepo) {
	repo := &memRepo{tenants: map[string]*dtenant.Tenant{
		"t1": {ID: "t1", Name: "Acme", Slug: "acme"},
		"t2": {ID: "t2", Name: "Helix", Slug: "helix"},
	}}
	return apptenant.NewService(repo, apppolicy.NewService(policyRepo{})), repo
}

func as(id string) context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: id, TenantID: "t1", Type: appctx.ActorHuman})
}

func writesOn(s *apptenant.Service, tenantID string) map[string]func(context.Context) error {
	ws := apptenant.CreateWorkspaceInput{Name: "Ops", Slug: "ops"}
	return map[string]func(context.Context) error{
		"UpdateTenant": func(ctx context.Context) error {
			_, err := s.UpdateTenant(ctx, tenantID, apptenant.CreateTenantInput{Name: "Renamed"})
			return err
		},
		"ArchiveTenant": func(ctx context.Context) error { return s.ArchiveTenant(ctx, tenantID) },
		"CreateWorkspace": func(ctx context.Context) error {
			_, err := s.CreateWorkspace(ctx, tenantID, ws)
			return err
		},
		"UpdateWorkspace": func(ctx context.Context) error {
			_, err := s.UpdateWorkspace(ctx, tenantID, "w1", ws)
			return err
		},
		"ArchiveWorkspace": func(ctx context.Context) error { return s.ArchiveWorkspace(ctx, tenantID, "w1") },
	}
}

func TestWritesNeedConfigure(t *testing.T) {
	svc, repo := fixture()
	for name, call := range writesOn(svc, "t1") {
		repo.writes = 0
		for _, who := range []string{"viewer", "member", "nodeadmin"} {
			if err := call(as(who)); !apperrors.Is(err, apperrors.CodeForbidden) {
				t.Errorf("%s as %s: err = %v, want forbidden", name, who, err)
			}
		}
		if repo.writes != 0 {
			t.Errorf("%s: a refused call was written", name)
		}
		if err := call(as("admin")); err != nil || repo.writes != 1 {
			t.Errorf("%s as admin: err = %v, writes = %d", name, err, repo.writes)
		}
	}
}

func TestOtherTenantsAreNotFound(t *testing.T) {
	svc, repo := fixture()
	if _, err := svc.GetTenant(as("admin"), "t2"); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("GetTenant: err = %v, want not found", err)
	}
	for name, call := range writesOn(svc, "t2") {
		if err := call(as("admin")); !apperrors.Is(err, apperrors.CodeNotFound) {
			t.Errorf("%s: err = %v, want not found", name, err)
		}
	}
	if repo.writes != 0 {
		t.Error("another tenant was written")
	}
}

func TestTenantReadsAreLimitedToOwnTenant(t *testing.T) {
	svc, _ := fixture()
	if got, err := svc.GetTenant(as("viewer"), "t1"); err != nil || got.ID != "t1" {
		t.Errorf("own tenant: %+v, %v", got, err)
	}
	page, err := svc.ListTenants(as("viewer"), pagination.PageRequest{})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "t1" || page.Total != 1 {
		t.Errorf("list: %+v, %v; want only t1", page, err)
	}
	page, err = svc.ListTenants(as("viewer"), pagination.PageRequest{Offset: 1})
	if err != nil || len(page.Items) != 0 {
		t.Errorf("second page: %+v, %v; want empty", page, err)
	}
	page, err = svc.ListTenants(context.Background(), pagination.PageRequest{})
	if err != nil || len(page.Items) != 2 {
		t.Errorf("system list: %+v, %v; want both", page, err)
	}
}

func TestCreateTenantIsReservedForTheSystemActor(t *testing.T) {
	svc, repo := fixture()
	in := apptenant.CreateTenantInput{Name: "New", Slug: "new_tenant"}
	if _, err := svc.CreateTenant(as("admin"), in); !apperrors.Is(err, apperrors.CodeForbidden) || repo.writes != 0 {
		t.Errorf("as admin: err = %v, writes = %d; want forbidden", err, repo.writes)
	}
	if _, err := svc.CreateTenant(context.Background(), in); err != nil || repo.writes != 1 {
		t.Errorf("as system: err = %v, writes = %d", err, repo.writes)
	}
}
