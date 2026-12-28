// Package tenant implements tenant and workspace management (PRD 7).
package tenant

import (
	"context"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtenant "github.com/kanbanos/platform/internal/domain/tenant"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// Repository abstracts tenant persistence.
type Repository interface {
	// InTx runs fn in one transaction that the repository joins through ctx.
	InTx(ctx context.Context, fn func(ctx context.Context) error) error

	CreateTenant(ctx context.Context, t *dtenant.Tenant) error
	GetTenant(ctx context.Context, tenantID string) (*dtenant.Tenant, error)
	GetTenantBySlug(ctx context.Context, slug string) (*dtenant.Tenant, error)
	ListTenants(ctx context.Context, page pagination.PageRequest) ([]dtenant.Tenant, int64, error)
	// UpdateTenant and UpdateWorkspace save the record, raise its version and
	// set it on the struct. They fail with a concurrency conflict unless the
	// stored version is expectedVersion; 0 saves over any version.
	UpdateTenant(ctx context.Context, t *dtenant.Tenant, expectedVersion int) error
	ArchiveTenant(ctx context.Context, tenantID string, at time.Time) error

	CreateWorkspace(ctx context.Context, w *dtenant.Workspace) error
	GetWorkspace(ctx context.Context, tenantID, workspaceID string) (*dtenant.Workspace, error)
	GetWorkspaceBySlug(ctx context.Context, tenantID, slug string) (*dtenant.Workspace, error)
	ListWorkspaces(ctx context.Context, tenantID string, page pagination.PageRequest) ([]dtenant.Workspace, int64, error)
	UpdateWorkspace(ctx context.Context, w *dtenant.Workspace, expectedVersion int) error
	ArchiveWorkspace(ctx context.Context, tenantID, workspaceID string, at time.Time) error
}

// Service implements tenant use cases. An identity only ever sees its own
// tenant (others are reported as not found); tenant and workspace writes need
// configure through a tenant-scoped membership.
type Service struct {
	repo     Repository
	enforcer apppolicy.Enforcer
}

func NewService(repo Repository, enforcer apppolicy.Enforcer) *Service {
	return &Service{repo: repo, enforcer: enforcer}
}

// requireOwnTenant hides every tenant but the caller's own.
func requireOwnTenant(ctx context.Context, tenantID string) error {
	if idn, _ := appctx.IdentityFrom(ctx); !appctx.IsSystem(ctx) && idn.TenantID != tenantID {
		return apperrors.NotFound("tenant not found")
	}
	return nil
}

// requireConfigure authorizes a write on a tenant or on one of its workspaces.
func requireConfigure(ctx context.Context, enforcer apppolicy.Enforcer, tenantID, resourceType string) error {
	if err := requireOwnTenant(ctx, tenantID); err != nil {
		return err
	}
	return apppolicy.RequireTenant(ctx, enforcer, dpolicy.ActionConfigure, resourceType, tenantID)
}

// CreateTenantInput is the validated input for tenant creation.
type CreateTenantInput struct {
	Name        string                `json:"name"`
	Slug        string                `json:"slug"`
	Description string                `json:"description"`
	Config      *dtenant.TenantConfig `json:"config,omitempty"`
	// ExpectedVersion is the version an update is based on; 0 (or not sent)
	// updates any version. Creation ignores it.
	ExpectedVersion int `json:"expected_version,omitempty"`
}

// CreateWorkspaceInput is the validated input for workspace creation.
type CreateWorkspaceInput struct {
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Description string `json:"description"`
	// ExpectedVersion works as in CreateTenantInput.
	ExpectedVersion int `json:"expected_version,omitempty"`
}

// CreateTenant provisions a tenant. It is a platform operation: no role inside
// a tenant grants it, so only the system actor may call it.
func (s *Service) CreateTenant(ctx context.Context, in CreateTenantInput) (*dtenant.Tenant, error) {
	if !appctx.IsSystem(ctx) {
		return nil, apperrors.Forbidden("forbidden: tenants are created by the platform operator")
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	if err := validate.StableKey("slug", in.Slug); err != nil {
		return nil, apperrors.Validation("slug must be a lowercase slug (2-64 chars)")
	}
	if existing, err := s.repo.GetTenantBySlug(ctx, in.Slug); err == nil && existing != nil {
		return nil, apperrors.Conflict("tenant slug %q already exists", in.Slug)
	}
	now := clock.Now()
	t := &dtenant.Tenant{
		ID:          id.NewID(),
		Name:        in.Name,
		Slug:        in.Slug,
		Description: in.Description,
		Status:      dtenant.StatusActive,
		Version:     1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if in.Config != nil {
		t.Config = *in.Config
	}
	if err := s.repo.CreateTenant(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

// ProvisionTenant creates a tenant with its default workspace.
func (s *Service) ProvisionTenant(ctx context.Context, in CreateTenantInput) (tenant *dtenant.Tenant, workspace *dtenant.Workspace, err error) {
	err = s.repo.InTx(ctx, func(ctx context.Context) (err error) {
		if tenant, err = s.CreateTenant(ctx, in); err != nil {
			return err
		}
		workspace, err = s.CreateWorkspace(ctx, tenant.ID, CreateWorkspaceInput{Name: "Default Workspace", Slug: "default"})
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return tenant, workspace, nil
}

func (s *Service) GetTenant(ctx context.Context, tenantID string) (*dtenant.Tenant, error) {
	if err := requireOwnTenant(ctx, tenantID); err != nil {
		return nil, err
	}
	return s.repo.GetTenant(ctx, tenantID)
}

// GetTenantBySlug resolves the tenant at login, before the caller is known. It
// is not tenant-scoped; do not expose it on an authenticated route.
func (s *Service) GetTenantBySlug(ctx context.Context, slug string) (*dtenant.Tenant, error) {
	return s.repo.GetTenantBySlug(ctx, slug)
}

// ListTenants returns the caller's own tenant; the system actor sees all.
func (s *Service) ListTenants(ctx context.Context, page pagination.PageRequest) (pagination.Page[dtenant.Tenant], error) {
	if !appctx.IsSystem(ctx) {
		idn, _ := appctx.IdentityFrom(ctx)
		t, err := s.repo.GetTenant(ctx, idn.TenantID)
		if err != nil {
			return pagination.Page[dtenant.Tenant]{}, err
		}
		var items []dtenant.Tenant
		if page.Normalize().Offset == 0 {
			items = append(items, *t)
		}
		return pagination.NewPage(items, 1, page), nil
	}
	items, total, err := s.repo.ListTenants(ctx, page.Normalize())
	if err != nil {
		return pagination.Page[dtenant.Tenant]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

func (s *Service) UpdateTenant(ctx context.Context, tenantID string, in CreateTenantInput) (*dtenant.Tenant, error) {
	if err := requireConfigure(ctx, s.enforcer, tenantID, "tenant"); err != nil {
		return nil, err
	}
	t, err := s.repo.GetTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if in.ExpectedVersion != 0 && t.Version != in.ExpectedVersion {
		return nil, tenantConflict(t, in)
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	t.Name = in.Name
	t.Description = in.Description
	t.UpdatedAt = clock.Now()
	if in.Config != nil {
		t.Config = *in.Config
	}
	err = s.repo.UpdateTenant(ctx, t, in.ExpectedVersion)
	if apperrors.Is(err, apperrors.CodeConcurrencyConflict) {
		// Another save came between the read and the write.
		if t, err = s.repo.GetTenant(ctx, tenantID); err == nil {
			err = tenantConflict(t, in)
		}
	}
	if err != nil {
		return nil, err
	}
	return t, nil
}

func tenantConflict(current *dtenant.Tenant, in CreateTenantInput) error {
	diff := apperrors.FieldDiff{}
	diff.Add("name", in.Name, current.Name)
	diff.Add("description", in.Description, current.Description)
	if in.Config != nil {
		diff.Add("config.terminology", in.Config.Terminology, current.Config.Terminology)
		diff.Add("config.locale", in.Config.Locale, current.Config.Locale)
		diff.Add("config.timezone", in.Config.Timezone, current.Config.Timezone)
		diff.Add("config.features", in.Config.Features, current.Config.Features)
	}
	return apperrors.VersionConflict("tenant", in.ExpectedVersion, current.Version, current.UpdatedAt, diff)
}

func (s *Service) ArchiveTenant(ctx context.Context, tenantID string) error {
	if err := requireConfigure(ctx, s.enforcer, tenantID, "tenant"); err != nil {
		return err
	}
	return s.repo.ArchiveTenant(ctx, tenantID, clock.Now())
}

func (s *Service) CreateWorkspace(ctx context.Context, tenantID string, in CreateWorkspaceInput) (*dtenant.Workspace, error) {
	if err := requireConfigure(ctx, s.enforcer, tenantID, "workspace"); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	if err := validate.StableKey("slug", in.Slug); err != nil {
		return nil, apperrors.Validation("slug must be a lowercase slug (2-64 chars)")
	}
	if existing, err := s.repo.GetWorkspaceBySlug(ctx, tenantID, in.Slug); err == nil && existing != nil {
		return nil, apperrors.Conflict("workspace slug %q already exists", in.Slug)
	}
	now := clock.Now()
	w := &dtenant.Workspace{
		ID:          id.NewID(),
		TenantID:    tenantID,
		Name:        in.Name,
		Slug:        in.Slug,
		Description: in.Description,
		Status:      dtenant.StatusActive,
		Version:     1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.repo.CreateWorkspace(ctx, w); err != nil {
		return nil, err
	}
	return w, nil
}

func (s *Service) GetWorkspace(ctx context.Context, tenantID, workspaceID string) (*dtenant.Workspace, error) {
	return s.repo.GetWorkspace(ctx, tenantID, workspaceID)
}

func (s *Service) ListWorkspaces(ctx context.Context, tenantID string, page pagination.PageRequest) (pagination.Page[dtenant.Workspace], error) {
	items, total, err := s.repo.ListWorkspaces(ctx, tenantID, page.Normalize())
	if err != nil {
		return pagination.Page[dtenant.Workspace]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

func (s *Service) UpdateWorkspace(ctx context.Context, tenantID, workspaceID string, in CreateWorkspaceInput) (*dtenant.Workspace, error) {
	if err := requireConfigure(ctx, s.enforcer, tenantID, "workspace"); err != nil {
		return nil, err
	}
	w, err := s.repo.GetWorkspace(ctx, tenantID, workspaceID)
	if err != nil {
		return nil, err
	}
	if in.ExpectedVersion != 0 && w.Version != in.ExpectedVersion {
		return nil, workspaceConflict(w, in)
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	w.Name = in.Name
	w.Description = in.Description
	w.UpdatedAt = clock.Now()
	err = s.repo.UpdateWorkspace(ctx, w, in.ExpectedVersion)
	if apperrors.Is(err, apperrors.CodeConcurrencyConflict) {
		if w, err = s.repo.GetWorkspace(ctx, tenantID, workspaceID); err == nil {
			err = workspaceConflict(w, in)
		}
	}
	if err != nil {
		return nil, err
	}
	return w, nil
}

func workspaceConflict(current *dtenant.Workspace, in CreateWorkspaceInput) error {
	diff := apperrors.FieldDiff{}
	diff.Add("name", in.Name, current.Name)
	diff.Add("description", in.Description, current.Description)
	return apperrors.VersionConflict("workspace", in.ExpectedVersion, current.Version, current.UpdatedAt, diff)
}

func (s *Service) ArchiveWorkspace(ctx context.Context, tenantID, workspaceID string) error {
	if err := requireConfigure(ctx, s.enforcer, tenantID, "workspace"); err != nil {
		return err
	}
	return s.repo.ArchiveWorkspace(ctx, tenantID, workspaceID, clock.Now())
}
