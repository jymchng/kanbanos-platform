package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	dconfig "github.com/kanbanos/platform/internal/domain/configuration"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// ConfigRepo implements application/configuration.Repository.
type ConfigRepo struct {
	store *Store
}

func NewConfigRepo(store *Store) *ConfigRepo { return &ConfigRepo{store: store} }

const defCols = `id, tenant_id, workspace_id, domain, key, name, description, parent_id, parent_version, scope_type, scope_id, latest_version, status, created_by, created_at, updated_at`

func scanDefinition(row pgxRow) (*dconfig.Definition, error) {
	var d dconfig.Definition
	var workspaceID, parentID, scopeID *string
	if err := row.Scan(&d.ID, &d.TenantID, &workspaceID, &d.Domain, &d.Key, &d.Name, &d.Description,
		&parentID, &d.ParentVersion, &d.ScopeType, &scopeID, &d.LatestVersion, &d.Status,
		&d.CreatedBy, &d.CreatedAt, &d.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "configuration definition")
	}
	d.WorkspaceID = workspaceID
	d.ParentID = parentID
	d.ScopeID = scopeID
	return &d, nil
}

// InTx runs fn in one transaction that the repository joins through ctx.
func (r *ConfigRepo) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return r.store.InTx(ctx, fn)
}

// CreateDefinition stores a definition, or takes over one with the same key that
// has no version: earlier versions could leave that behind, and it is of no use
// to anyone. def then gets the id of the stored row.
func (r *ConfigRepo) CreateDefinition(ctx context.Context, def *dconfig.Definition) error {
	refs := []reference{{aWorkspace, "workspace_id", def.WorkspaceID}}
	switch def.ScopeType {
	case dconfig.ScopeWorkspace:
		refs = append(refs, reference{aWorkspace, "scope_id", def.ScopeID})
	case dconfig.ScopeNode:
		refs = append(refs, reference{aNode, "scope_id", def.ScopeID})
	case dconfig.ScopeBoard:
		refs = append(refs, reference{aBoard, "scope_id", def.ScopeID})
	case dconfig.ScopeTenant:
		if def.ScopeID != nil && *def.ScopeID != def.TenantID {
			return apperrors.Validation("scope_id must be left out for a tenant scope")
		}
	}
	if err := r.store.requireReferences(ctx, def.TenantID, refs...); err != nil {
		return err
	}
	err := r.store.db(ctx).QueryRow(ctx, `
		INSERT INTO configuration_definitions
		(id, tenant_id, workspace_id, domain, key, name, description, parent_id, parent_version, scope_type, scope_id, latest_version, status, created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		ON CONFLICT (tenant_id, domain, key) DO UPDATE SET
			workspace_id=EXCLUDED.workspace_id, name=EXCLUDED.name, description=EXCLUDED.description,
			parent_id=EXCLUDED.parent_id, parent_version=EXCLUDED.parent_version,
			scope_type=EXCLUDED.scope_type, scope_id=EXCLUDED.scope_id, latest_version=EXCLUDED.latest_version,
			status=EXCLUDED.status, created_by=EXCLUDED.created_by, created_at=EXCLUDED.created_at, updated_at=EXCLUDED.updated_at
		WHERE NOT EXISTS (SELECT 1 FROM configuration_versions v WHERE v.definition_id = configuration_definitions.id)
		RETURNING id`,
		def.ID, def.TenantID, interfaceOrNil(def.WorkspaceID), def.Domain, def.Key, def.Name, def.Description,
		interfaceOrNil(def.ParentID), intPtrAny(def.ParentVersion), def.ScopeType, interfaceOrNil(def.ScopeID),
		def.LatestVersion, def.Status, def.CreatedBy, def.CreatedAt, def.UpdatedAt).Scan(&def.ID)
	if err == pgx.ErrNoRows {
		return apperrors.Conflict("configuration key already exists in this tenant").OnField("key")
	}
	return wrapQuery(err, "create configuration definition")
}

func intPtrAny(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func (r *ConfigRepo) GetDefinition(ctx context.Context, tenantID, definitionID string) (*dconfig.Definition, error) {
	return scanDefinition(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+defCols+` FROM configuration_definitions WHERE tenant_id=$1 AND id=$2`, tenantID, definitionID))
}

func (r *ConfigRepo) GetDefinitionByKey(ctx context.Context, tenantID string, domain dconfig.Domain, key string) (*dconfig.Definition, error) {
	return scanDefinition(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+defCols+` FROM configuration_definitions WHERE tenant_id=$1 AND domain=$2 AND key=$3`, tenantID, domain, key))
}

func (r *ConfigRepo) ListDefinitions(ctx context.Context, tenantID string, domain *dconfig.Domain, workspaceID *string, page pagination.PageRequest) ([]dconfig.Definition, int64, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1`
	args := []any{tenantID}
	if domain != nil {
		args = append(args, *domain)
		where += ` AND domain=$` + itoaArg(len(args))
	}
	if workspaceID != nil {
		args = append(args, *workspaceID)
		where += ` AND workspace_id=$` + itoaArg(len(args))
	}
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM configuration_definitions WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count configurations")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `SELECT `+defCols+` FROM configuration_definitions WHERE `+where+
		` ORDER BY domain, key LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list configurations")
	}
	defer rows.Close()
	var out []dconfig.Definition
	for rows.Next() {
		d, err := scanDefinition(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *d)
	}
	return out, total, wrapQuery(rows.Err(), "list configurations")
}

func (r *ConfigRepo) UpdateDefinition(ctx context.Context, def *dconfig.Definition) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
		UPDATE configuration_definitions
		SET name=$3, description=$4, parent_id=$5, parent_version=$6, scope_type=$7, scope_id=$8,
		    latest_version=$9, status=$10, updated_at=$11
		WHERE tenant_id=$1 AND id=$2`,
		def.TenantID, def.ID, def.Name, def.Description, interfaceOrNil(def.ParentID), intPtrAny(def.ParentVersion),
		def.ScopeType, interfaceOrNil(def.ScopeID), def.LatestVersion, def.Status, def.UpdatedAt)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("configuration definition")
	}
	return wrapQuery(err, "update configuration definition")
}

func (r *ConfigRepo) SetDefinitionStatus(ctx context.Context, tenantID, definitionID string, status dconfig.DefinitionStatus) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx,
		`UPDATE configuration_definitions SET status=$3, updated_at=now() WHERE tenant_id=$1 AND id=$2`,
		tenantID, definitionID, status)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("configuration definition")
	}
	return wrapQuery(err, "set configuration status")
}

const verCols = `id, definition_id, tenant_id, version, status, document, change_summary, created_by, created_at, published_by, published_at`

func scanVersion(row pgxRow) (*dconfig.Version, error) {
	var v dconfig.Version
	var document []byte
	var publishedBy *string
	var publishedAt *time.Time
	if err := row.Scan(&v.ID, &v.DefinitionID, &v.TenantID, &v.Version, &v.Status, &document,
		&v.ChangeSummary, &v.CreatedBy, &v.CreatedAt, &publishedBy, &publishedAt); err != nil {
		return nil, wrapQuery(err, "configuration version")
	}
	v.Document = json.RawMessage(document)
	v.PublishedBy = ""
	if publishedBy != nil {
		v.PublishedBy = *publishedBy
	}
	v.PublishedAt = publishedAt
	return &v, nil
}

func (r *ConfigRepo) CreateVersion(ctx context.Context, v *dconfig.Version) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO configuration_versions (id, definition_id, tenant_id, version, status, document, change_summary, created_by, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		v.ID, v.DefinitionID, v.TenantID, v.Version, v.Status, jsonOrObject(v.Document), v.ChangeSummary, v.CreatedBy, v.CreatedAt)
	return wrapQuery(err, "create configuration version")
}

func (r *ConfigRepo) GetVersion(ctx context.Context, tenantID, definitionID string, version int) (*dconfig.Version, error) {
	return scanVersion(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+verCols+` FROM configuration_versions WHERE tenant_id=$1 AND definition_id=$2 AND version=$3`,
		tenantID, definitionID, version))
}

func (r *ConfigRepo) LatestVersion(ctx context.Context, tenantID, definitionID string) (*dconfig.Version, error) {
	return scanVersion(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+verCols+` FROM configuration_versions WHERE tenant_id=$1 AND definition_id=$2 ORDER BY version DESC LIMIT 1`,
		tenantID, definitionID))
}

func (r *ConfigRepo) DraftVersion(ctx context.Context, tenantID, definitionID string) (*dconfig.Version, error) {
	v, err := scanVersion(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+verCols+` FROM configuration_versions WHERE tenant_id=$1 AND definition_id=$2 AND status='draft' ORDER BY version DESC LIMIT 1`,
		tenantID, definitionID))
	if err != nil && apperrors.Is(err, apperrors.CodeNotFound) {
		return nil, nil
	}
	return v, err
}

func (r *ConfigRepo) PublishedVersion(ctx context.Context, tenantID, definitionID string) (*dconfig.Version, error) {
	return scanVersion(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+verCols+` FROM configuration_versions WHERE tenant_id=$1 AND definition_id=$2 AND status='published' ORDER BY version DESC LIMIT 1`,
		tenantID, definitionID))
}

func (r *ConfigRepo) ListVersions(ctx context.Context, tenantID, definitionID string) ([]dconfig.Version, error) {
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT `+verCols+` FROM configuration_versions WHERE tenant_id=$1 AND definition_id=$2 ORDER BY version DESC`,
		tenantID, definitionID)
	if err != nil {
		return nil, wrapQuery(err, "list configuration versions")
	}
	defer rows.Close()
	var out []dconfig.Version
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, wrapQuery(rows.Err(), "list configuration versions")
}

func (r *ConfigRepo) UpdateVersionDocument(ctx context.Context, tenantID, versionID string, document json.RawMessage) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx,
		`UPDATE configuration_versions SET document=$3 WHERE tenant_id=$1 AND id=$2 AND status='draft'`,
		tenantID, versionID, jsonOrObject(document))
	if err == nil && ct.RowsAffected() == 0 {
		return apperrors.Conflict("only draft versions can be modified")
	}
	return wrapQuery(err, "update configuration draft")
}

// PublishVersionCAS atomically transitions draft->published (immutability,
// PRD 8.3). Returns false when the version is not a draft.
func (r *ConfigRepo) PublishVersionCAS(ctx context.Context, tenantID, versionID, publishedBy string) (bool, error) {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
		UPDATE configuration_versions SET status='published', published_by=$3, published_at=now()
		WHERE tenant_id=$1 AND id=$2 AND status='draft'`, tenantID, versionID, publishedBy)
	if err != nil {
		return false, wrapQuery(err, "publish configuration version")
	}
	return ct.RowsAffected() > 0, nil
}
