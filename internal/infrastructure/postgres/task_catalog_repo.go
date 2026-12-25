package postgres

import (
	"context"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

const componentCols = `id, tenant_id, workspace_id, key, name, owner_id, created_at, updated_at`

func scanComponent(row pgxRow) (*dtask.Component, error) {
	var component dtask.Component
	if err := row.Scan(&component.ID, &component.TenantID, &component.WorkspaceID, &component.Key,
		&component.Name, &component.OwnerID, &component.CreatedAt, &component.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "component")
	}
	return &component, nil
}

func (r *TaskRepo) ListComponents(ctx context.Context, tenantID, workspaceID string) ([]dtask.Component, error) {
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT `+componentCols+` FROM components WHERE tenant_id=$1 AND workspace_id=$2 ORDER BY name`, tenantID, workspaceID)
	if err != nil {
		return nil, wrapQuery(err, "list components")
	}
	defer rows.Close()
	out := []dtask.Component{}
	for rows.Next() {
		component, err := scanComponent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *component)
	}
	return out, wrapQuery(rows.Err(), "list components")
}

func (r *TaskRepo) GetComponent(ctx context.Context, tenantID, componentID string) (*dtask.Component, error) {
	return scanComponent(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+componentCols+` FROM components WHERE tenant_id=$1 AND id=$2`, tenantID, componentID))
}

func (r *TaskRepo) CreateComponent(ctx context.Context, component *dtask.Component) error {
	if err := r.store.requireWorkspace(ctx, component.TenantID, &component.WorkspaceID); err != nil {
		return err
	}
	_, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO components (id, tenant_id, workspace_id, key, name, owner_id, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		component.ID, component.TenantID, component.WorkspaceID, component.Key, component.Name,
		component.OwnerID, component.CreatedAt, component.UpdatedAt)
	if uniqueViolation(err) {
		return apperrors.Conflict("a component with that key already exists in the workspace")
	}
	return wrapQuery(err, "create component")
}

func (r *TaskRepo) UpdateComponent(ctx context.Context, component *dtask.Component) error {
	ct, err := r.store.db(ctx).Exec(ctx,
		`UPDATE components SET name=$3, owner_id=$4, updated_at=$5 WHERE tenant_id=$1 AND id=$2`,
		component.TenantID, component.ID, component.Name, component.OwnerID, component.UpdatedAt)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("component")
	}
	return wrapQuery(err, "update component")
}

func (r *TaskRepo) DeleteComponent(ctx context.Context, tenantID, componentID string) error {
	ct, err := r.store.db(ctx).Exec(ctx, `DELETE FROM components WHERE tenant_id=$1 AND id=$2`, tenantID, componentID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("component")
	}
	return wrapQuery(err, "delete component")
}

const releaseVersionCols = `id, tenant_id, workspace_id, name, released, release_date, created_at, updated_at`

func scanReleaseVersion(row pgxRow) (*dtask.Version, error) {
	var version dtask.Version
	if err := row.Scan(&version.ID, &version.TenantID, &version.WorkspaceID, &version.Name,
		&version.Released, &version.ReleaseDate, &version.CreatedAt, &version.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "version")
	}
	return &version, nil
}

func (r *TaskRepo) ListReleaseVersions(ctx context.Context, tenantID, workspaceID string) ([]dtask.Version, error) {
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT `+releaseVersionCols+` FROM versions WHERE tenant_id=$1 AND workspace_id=$2 ORDER BY name`, tenantID, workspaceID)
	if err != nil {
		return nil, wrapQuery(err, "list versions")
	}
	defer rows.Close()
	out := []dtask.Version{}
	for rows.Next() {
		version, err := scanReleaseVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *version)
	}
	return out, wrapQuery(rows.Err(), "list versions")
}

func (r *TaskRepo) GetReleaseVersion(ctx context.Context, tenantID, versionID string) (*dtask.Version, error) {
	return scanReleaseVersion(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+releaseVersionCols+` FROM versions WHERE tenant_id=$1 AND id=$2`, tenantID, versionID))
}

func versionNameTaken() error {
	return apperrors.Conflict("a version with that name already exists in the workspace")
}

func (r *TaskRepo) CreateReleaseVersion(ctx context.Context, version *dtask.Version) error {
	if err := r.store.requireWorkspace(ctx, version.TenantID, &version.WorkspaceID); err != nil {
		return err
	}
	_, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO versions (id, tenant_id, workspace_id, name, released, release_date, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		version.ID, version.TenantID, version.WorkspaceID, version.Name, version.Released,
		version.ReleaseDate, version.CreatedAt, version.UpdatedAt)
	if uniqueViolation(err) {
		return versionNameTaken()
	}
	return wrapQuery(err, "create version")
}

func (r *TaskRepo) UpdateReleaseVersion(ctx context.Context, version *dtask.Version) error {
	ct, err := r.store.db(ctx).Exec(ctx,
		`UPDATE versions SET name=$3, released=$4, release_date=$5, updated_at=$6 WHERE tenant_id=$1 AND id=$2`,
		version.TenantID, version.ID, version.Name, version.Released, version.ReleaseDate, version.UpdatedAt)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("version")
	}
	if uniqueViolation(err) {
		return versionNameTaken()
	}
	return wrapQuery(err, "update version")
}

func (r *TaskRepo) DeleteReleaseVersion(ctx context.Context, tenantID, versionID string) error {
	ct, err := r.store.db(ctx).Exec(ctx, `DELETE FROM versions WHERE tenant_id=$1 AND id=$2`, tenantID, versionID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("version")
	}
	return wrapQuery(err, "delete version")
}

// SetClassification replaces the three link sets in one transaction.
func (r *TaskRepo) SetClassification(ctx context.Context, tenantID, taskID string, classification dtask.Classification) error {
	return r.store.InTx(ctx, func(txCtx context.Context) error {
		db := r.store.db(txCtx)
		var owned bool
		if err := db.QueryRow(txCtx, `SELECT TRUE FROM tasks WHERE tenant_id=$1 AND id=$2`, tenantID, taskID).Scan(&owned); err != nil {
			return wrapQuery(err, "task")
		}
		for _, query := range []string{
			`DELETE FROM task_components WHERE task_id=$1`,
			`DELETE FROM task_affects_versions WHERE task_id=$1`,
			`DELETE FROM task_fix_versions WHERE task_id=$1`,
		} {
			if _, err := db.Exec(txCtx, query, taskID); err != nil {
				return wrapQuery(err, "clear classification")
			}
		}
		for _, componentID := range classification.ComponentIDs {
			if _, err := db.Exec(txCtx,
				`INSERT INTO task_components (task_id, component_id) SELECT $1, id FROM components WHERE tenant_id=$3 AND id=$2 ON CONFLICT DO NOTHING`,
				taskID, componentID, tenantID); err != nil {
				return wrapQuery(err, "link component")
			}
		}
		for _, versionID := range classification.AffectsVersionIDs {
			if _, err := db.Exec(txCtx,
				`INSERT INTO task_affects_versions (task_id, version_id) SELECT $1, id FROM versions WHERE tenant_id=$3 AND id=$2 ON CONFLICT DO NOTHING`,
				taskID, versionID, tenantID); err != nil {
				return wrapQuery(err, "link affects version")
			}
		}
		for _, versionID := range classification.FixVersionIDs {
			if _, err := db.Exec(txCtx,
				`INSERT INTO task_fix_versions (task_id, version_id) SELECT $1, id FROM versions WHERE tenant_id=$3 AND id=$2 ON CONFLICT DO NOTHING`,
				taskID, versionID, tenantID); err != nil {
				return wrapQuery(err, "link fix version")
			}
		}
		return nil
	})
}
