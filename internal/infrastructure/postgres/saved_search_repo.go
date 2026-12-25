package postgres

import (
	"context"

	dsearch "github.com/kanbanos/platform/internal/domain/search"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// SavedSearchRepo implements application/search.SavedRepository.
type SavedSearchRepo struct {
	store *Store
}

func NewSavedSearchRepo(store *Store) *SavedSearchRepo { return &SavedSearchRepo{store: store} }

const savedSearchCols = `id, tenant_id, owner_id, name, query, shared, created_at, updated_at`

func scanSavedSearch(row pgxRow) (*dsearch.SavedSearch, error) {
	var s dsearch.SavedSearch
	if err := row.Scan(&s.ID, &s.TenantID, &s.OwnerID, &s.Name, &s.Query, &s.Shared,
		&s.CreatedAt, &s.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "saved search")
	}
	return &s, nil
}

func (r *SavedSearchRepo) Create(ctx context.Context, s *dsearch.SavedSearch) error {
	_, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO saved_searches (`+savedSearchCols+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		s.ID, s.TenantID, s.OwnerID, s.Name, s.Query, s.Shared, s.CreatedAt, s.UpdatedAt)
	if uniqueViolation(err) {
		return apperrors.Conflict("a saved search with that name already exists")
	}
	return wrapQuery(err, "create saved search")
}

func (r *SavedSearchRepo) Get(ctx context.Context, tenantID, searchID string) (*dsearch.SavedSearch, error) {
	return scanSavedSearch(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+savedSearchCols+` FROM saved_searches WHERE tenant_id=$1 AND id=$2`,
		tenantID, searchID))
}

func (r *SavedSearchRepo) List(ctx context.Context, tenantID, ownerID string, page pagination.PageRequest) ([]dsearch.SavedSearch, int64, error) {
	db := r.store.db(ctx)
	const where = `tenant_id=$1 AND (owner_id=$2 OR shared)`
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM saved_searches WHERE `+where, tenantID, ownerID).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count saved searches")
	}
	rows, err := db.Query(ctx, `SELECT `+savedSearchCols+` FROM saved_searches WHERE `+where+
		` ORDER BY updated_at DESC, id LIMIT $3 OFFSET $4`, tenantID, ownerID, page.Limit, page.Offset)
	if err != nil {
		return nil, 0, wrapQuery(err, "list saved searches")
	}
	defer rows.Close()
	out := []dsearch.SavedSearch{}
	for rows.Next() {
		s, err := scanSavedSearch(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *s)
	}
	return out, total, wrapQuery(rows.Err(), "list saved searches")
}

func (r *SavedSearchRepo) Update(ctx context.Context, s *dsearch.SavedSearch) error {
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE saved_searches SET name=$3, query=$4, shared=$5, updated_at=$6
		WHERE tenant_id=$1 AND id=$2`,
		s.TenantID, s.ID, s.Name, s.Query, s.Shared, s.UpdatedAt)
	if err != nil {
		if uniqueViolation(err) {
			return apperrors.Conflict("a saved search with that name already exists")
		}
		return wrapQuery(err, "update saved search")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("saved search")
	}
	return nil
}

func (r *SavedSearchRepo) Delete(ctx context.Context, tenantID, searchID string) error {
	ct, err := r.store.db(ctx).Exec(ctx,
		`DELETE FROM saved_searches WHERE tenant_id=$1 AND id=$2`, tenantID, searchID)
	if err != nil {
		return wrapQuery(err, "delete saved search")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("saved search")
	}
	return nil
}
