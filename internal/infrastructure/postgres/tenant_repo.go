package postgres

import (
	"context"
	"time"

	dtenant "github.com/kanbanos/platform/internal/domain/tenant"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// TenantRepo implements application/tenant.Repository.
type TenantRepo struct {
	store *Store
}

func NewTenantRepo(store *Store) *TenantRepo { return &TenantRepo{store: store} }

// InTx runs fn in one transaction that the repository joins through ctx.
func (r *TenantRepo) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return r.store.InTx(ctx, fn)
}

func (r *TenantRepo) CreateTenant(ctx context.Context, t *dtenant.Tenant) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO tenants (id, name, slug, description, status, config, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		t.ID, t.Name, t.Slug, t.Description, t.Status, jsonOrObject(mustJSON(t.Config)), t.CreatedAt, t.UpdatedAt)
	if uniqueViolation(err) {
		return apperrors.Conflict("tenant slug already exists")
	}
	return wrapQuery(err, "create tenant")
}

func (r *TenantRepo) GetTenant(ctx context.Context, tenantID string) (*dtenant.Tenant, error) {
	return r.scanTenant(r.store.db(ctx).QueryRow(ctx, `
		SELECT id, name, slug, description, status, config, created_at, updated_at, archived_at, version
		FROM tenants WHERE id = $1`, tenantID))
}

func (r *TenantRepo) GetTenantBySlug(ctx context.Context, slug string) (*dtenant.Tenant, error) {
	return r.scanTenant(r.store.db(ctx).QueryRow(ctx, `
		SELECT id, name, slug, description, status, config, created_at, updated_at, archived_at, version
		FROM tenants WHERE slug = $1`, slug))
}

func (r *TenantRepo) ListTenants(ctx context.Context, page pagination.PageRequest) ([]dtenant.Tenant, int64, error) {
	db := r.store.db(ctx)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE archived_at IS NULL`).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count tenants")
	}
	rows, err := db.Query(ctx, `
		SELECT id, name, slug, description, status, config, created_at, updated_at, archived_at, version
		FROM tenants WHERE archived_at IS NULL ORDER BY created_at LIMIT $1 OFFSET $2`, page.Limit, page.Offset)
	if err != nil {
		return nil, 0, wrapQuery(err, "list tenants")
	}
	defer rows.Close()
	var out []dtenant.Tenant
	for rows.Next() {
		t, err := scanTenantRow(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *t)
	}
	return out, total, wrapQuery(rows.Err(), "list tenants")
}

func (r *TenantRepo) UpdateTenant(ctx context.Context, t *dtenant.Tenant, expectedVersion int) error {
	err := r.store.db(ctx).QueryRow(ctx, `
		UPDATE tenants SET name=$2, description=$3, config=$4, updated_at=$5, version=version+1
		WHERE id=$1 AND ($6::int=0 OR version=$6) RETURNING version`,
		t.ID, t.Name, t.Description, jsonOrObject(mustJSON(t.Config)), t.UpdatedAt, expectedVersion).Scan(&t.Version)
	return wrapVersioned(err, expectedVersion, "tenant")
}

func (r *TenantRepo) ArchiveTenant(ctx context.Context, tenantID string, at time.Time) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `UPDATE tenants SET status='archived', archived_at=$2, updated_at=$2, version=version+1 WHERE id=$1`, tenantID, at)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("tenant")
	}
	return wrapQuery(err, "archive tenant")
}

func (r *TenantRepo) scanTenant(row pgxRow) (*dtenant.Tenant, error) {
	var t dtenant.Tenant
	var config []byte
	var archivedAt *time.Time
	if err := row.Scan(&t.ID, &t.Name, &t.Slug, &t.Description, &t.Status, &config, &t.CreatedAt, &t.UpdatedAt, &archivedAt, &t.Version); err != nil {
		return nil, wrapQuery(err, "tenant")
	}
	t.Config = scanTenantConfig(config)
	t.ArchivedAt = archivedAt
	return &t, nil
}

func scanTenantRow(rows pgxRows) (*dtenant.Tenant, error) {
	var t dtenant.Tenant
	var config []byte
	var archivedAt *time.Time
	if err := rows.Scan(&t.ID, &t.Name, &t.Slug, &t.Description, &t.Status, &config, &t.CreatedAt, &t.UpdatedAt, &archivedAt, &t.Version); err != nil {
		return nil, wrapQuery(err, "tenant row")
	}
	t.Config = scanTenantConfig(config)
	t.ArchivedAt = archivedAt
	return &t, nil
}

func scanTenantConfig(b []byte) dtenant.TenantConfig {
	var cfg dtenant.TenantConfig
	if len(b) == 0 {
		return cfg
	}
	_ = jsonUnmarshal(b, &cfg)
	return cfg
}

func (r *TenantRepo) CreateWorkspace(ctx context.Context, w *dtenant.Workspace) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO workspaces (id, tenant_id, name, slug, description, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		w.ID, w.TenantID, w.Name, w.Slug, w.Description, w.Status, w.CreatedAt, w.UpdatedAt)
	if uniqueViolation(err) {
		return apperrors.Conflict("workspace slug already exists")
	}
	return wrapQuery(err, "create workspace")
}

func (r *TenantRepo) GetWorkspace(ctx context.Context, tenantID, workspaceID string) (*dtenant.Workspace, error) {
	return r.scanWorkspace(r.store.db(ctx).QueryRow(ctx, `
		SELECT id, tenant_id, name, slug, description, status, created_at, updated_at, archived_at, version
		FROM workspaces WHERE tenant_id=$1 AND id=$2`, tenantID, workspaceID))
}

func (r *TenantRepo) GetWorkspaceBySlug(ctx context.Context, tenantID, slug string) (*dtenant.Workspace, error) {
	return r.scanWorkspace(r.store.db(ctx).QueryRow(ctx, `
		SELECT id, tenant_id, name, slug, description, status, created_at, updated_at, archived_at, version
		FROM workspaces WHERE tenant_id=$1 AND slug=$2`, tenantID, slug))
}

func (r *TenantRepo) ListWorkspaces(ctx context.Context, tenantID string, page pagination.PageRequest) ([]dtenant.Workspace, int64, error) {
	db := r.store.db(ctx)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM workspaces WHERE tenant_id=$1 AND archived_at IS NULL`, tenantID).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count workspaces")
	}
	rows, err := db.Query(ctx, `
		SELECT id, tenant_id, name, slug, description, status, created_at, updated_at, archived_at, version
		FROM workspaces WHERE tenant_id=$1 AND archived_at IS NULL ORDER BY created_at LIMIT $2 OFFSET $3`,
		tenantID, page.Limit, page.Offset)
	if err != nil {
		return nil, 0, wrapQuery(err, "list workspaces")
	}
	defer rows.Close()
	var out []dtenant.Workspace
	for rows.Next() {
		var w dtenant.Workspace
		var archivedAt *time.Time
		if err := rows.Scan(&w.ID, &w.TenantID, &w.Name, &w.Slug, &w.Description, &w.Status, &w.CreatedAt, &w.UpdatedAt, &archivedAt, &w.Version); err != nil {
			return nil, 0, wrapQuery(err, "workspace row")
		}
		w.ArchivedAt = archivedAt
		out = append(out, w)
	}
	return out, total, wrapQuery(rows.Err(), "workspace row")
}

func (r *TenantRepo) UpdateWorkspace(ctx context.Context, w *dtenant.Workspace, expectedVersion int) error {
	err := r.store.db(ctx).QueryRow(ctx, `
		UPDATE workspaces SET name=$2, description=$3, updated_at=$4, version=version+1
		WHERE id=$1 AND tenant_id=$5 AND ($6::int=0 OR version=$6) RETURNING version`,
		w.ID, w.Name, w.Description, w.UpdatedAt, w.TenantID, expectedVersion).Scan(&w.Version)
	return wrapVersioned(err, expectedVersion, "workspace")
}

func (r *TenantRepo) ArchiveWorkspace(ctx context.Context, tenantID, workspaceID string, at time.Time) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `UPDATE workspaces SET status='archived', archived_at=$3, updated_at=$3, version=version+1 WHERE id=$2 AND tenant_id=$1`, tenantID, workspaceID, at)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("workspace")
	}
	return wrapQuery(err, "archive workspace")
}

func (r *TenantRepo) scanWorkspace(row pgxRow) (*dtenant.Workspace, error) {
	var w dtenant.Workspace
	var archivedAt *time.Time
	if err := row.Scan(&w.ID, &w.TenantID, &w.Name, &w.Slug, &w.Description, &w.Status, &w.CreatedAt, &w.UpdatedAt, &archivedAt, &w.Version); err != nil {
		return nil, wrapQuery(err, "workspace")
	}
	w.ArchivedAt = archivedAt
	return &w, nil
}
