package postgres

import (
	"context"

	dff "github.com/kanbanos/platform/internal/domain/featureflag"
)

// FeatureFlagRepo implements application/featureflag.Repository.
type FeatureFlagRepo struct {
	store *Store
}

func NewFeatureFlagRepo(store *Store) *FeatureFlagRepo { return &FeatureFlagRepo{store: store} }

const flagCols = `id, tenant_id, key, description, mode, percentage, updated_at`

func scanFlag(row pgxRow) (*dff.Flag, error) {
	var flag dff.Flag
	if err := row.Scan(&flag.ID, &flag.TenantID, &flag.Key, &flag.Description, &flag.Mode, &flag.Percentage, &flag.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "feature flag")
	}
	return &flag, nil
}

func (r *FeatureFlagRepo) List(ctx context.Context, tenantID string) ([]dff.Flag, error) {
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT `+flagCols+` FROM tenant_feature_flags WHERE tenant_id=$1 ORDER BY key`, tenantID)
	if err != nil {
		return nil, wrapQuery(err, "list feature flags")
	}
	defer rows.Close()
	out := []dff.Flag{}
	for rows.Next() {
		flag, err := scanFlag(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *flag)
	}
	return out, wrapQuery(rows.Err(), "list feature flags")
}

func (r *FeatureFlagRepo) Get(ctx context.Context, tenantID, key string) (*dff.Flag, error) {
	return scanFlag(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+flagCols+` FROM tenant_feature_flags WHERE tenant_id=$1 AND key=$2`, tenantID, key))
}

func (r *FeatureFlagRepo) Upsert(ctx context.Context, flag *dff.Flag) (*dff.Flag, error) {
	return scanFlag(r.store.db(ctx).QueryRow(ctx, `
		INSERT INTO tenant_feature_flags (id, tenant_id, key, description, mode, percentage, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,now())
		ON CONFLICT (tenant_id, key) DO UPDATE SET
			description = EXCLUDED.description,
			mode = EXCLUDED.mode,
			percentage = EXCLUDED.percentage,
			updated_at = now()
		RETURNING `+flagCols,
		flag.ID, flag.TenantID, flag.Key, flag.Description, flag.Mode, flag.Percentage))
}

func (r *FeatureFlagRepo) Delete(ctx context.Context, tenantID, key string) error {
	_, err := r.store.db(ctx).Exec(ctx,
		`DELETE FROM tenant_feature_flags WHERE tenant_id=$1 AND key=$2`, tenantID, key)
	return wrapQuery(err, "delete feature flag")
}
