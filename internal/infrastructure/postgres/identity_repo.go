package postgres

import (
	"context"
	"encoding/json"
	"time"

	didentity "github.com/kanbanos/platform/internal/domain/identity"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// IdentityRepo implements application/identity.Repository.
type IdentityRepo struct {
	store *Store
}

func NewIdentityRepo(store *Store) *IdentityRepo { return &IdentityRepo{store: store} }

// InTx runs fn in one transaction that the repository joins through ctx.
func (r *IdentityRepo) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return r.store.InTx(ctx, fn)
}

func (r *IdentityRepo) CreateIdentity(ctx context.Context, i *didentity.Identity) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO identities (id, tenant_id, type, username, display_name, email, avatar_url, description, status, metadata, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		i.ID, i.TenantID, i.Type, i.Username, i.DisplayName, i.Email, i.AvatarURL, i.Description, i.Status,
		jsonOrObject(mustJSON(i.Metadata)), i.CreatedAt, i.UpdatedAt)
	if uniqueViolation(err) {
		return apperrors.Conflict("username or email already taken")
	}
	return wrapQuery(err, "create identity")
}

const identityCols = `id, tenant_id, type, username, display_name, email, avatar_url, description, status, metadata, created_at, updated_at`

func scanIdentity(row pgxRow) (*didentity.Identity, error) {
	var i didentity.Identity
	var meta []byte
	if err := row.Scan(&i.ID, &i.TenantID, &i.Type, &i.Username, &i.DisplayName, &i.Email,
		&i.AvatarURL, &i.Description, &i.Status, &meta, &i.CreatedAt, &i.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "identity")
	}
	i.Metadata = scanMap(meta)
	return &i, nil
}

func (r *IdentityRepo) GetIdentity(ctx context.Context, tenantID, identityID string) (*didentity.Identity, error) {
	return scanIdentity(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+identityCols+` FROM identities WHERE tenant_id=$1 AND id=$2`, tenantID, identityID))
}

func (r *IdentityRepo) GetIdentityByUsername(ctx context.Context, tenantID, username string) (*didentity.Identity, error) {
	return scanIdentity(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+identityCols+` FROM identities WHERE tenant_id=$1 AND username=$2`, tenantID, username))
}

func (r *IdentityRepo) ListIdentities(ctx context.Context, tenantID string, identityType *didentity.IdentityType, search string, page pagination.PageRequest) ([]didentity.Identity, int64, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1`
	args := []any{tenantID}
	if identityType != nil {
		args = append(args, *identityType)
		where += ` AND type=$` + itoaArg(len(args))
	}
	if search != "" {
		args = append(args, "%"+search+"%")
		where += ` AND (username ILIKE $` + itoaArg(len(args)) + ` OR display_name ILIKE $` + itoaArg(len(args)) + `)`
	}
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM identities WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count identities")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx,
		`SELECT `+identityCols+` FROM identities WHERE `+where+` ORDER BY created_at LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list identities")
	}
	defer rows.Close()
	var out []didentity.Identity
	for rows.Next() {
		i, err := scanIdentity(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *i)
	}
	return out, total, wrapQuery(rows.Err(), "list identities")
}

// ListIdentitiesByIDs resolves a bounded id set in one tenant-scoped query.
func (r *IdentityRepo) ListIdentitiesByIDs(ctx context.Context, tenantID string, ids []string) ([]didentity.Identity, error) {
	if len(ids) == 0 {
		return []didentity.Identity{}, nil
	}
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT `+identityCols+` FROM identities WHERE tenant_id=$1 AND id = ANY($2::uuid[])
		 ORDER BY created_at, id`, tenantID, ids)
	if err != nil {
		return nil, wrapQuery(err, "list identities by id")
	}
	defer rows.Close()
	out := []didentity.Identity{}
	for rows.Next() {
		i, err := scanIdentity(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *i)
	}
	return out, wrapQuery(rows.Err(), "list identities by id")
}

// ListIdentitiesPage returns one keyset page of the identity directory,
// oldest first. The cursor is the (created_at, id) of the last row on the
// page, so a caller can keep paging while people are being added.
func (r *IdentityRepo) ListIdentitiesPage(ctx context.Context, tenantID string, identityType *didentity.IdentityType, search string, req pagination.CursorRequest) (pagination.CursorPage[didentity.Identity], error) {
	req = req.Normalize()
	db := r.store.db(ctx)
	where := `tenant_id=$1`
	args := []any{tenantID}
	if identityType != nil {
		args = append(args, *identityType)
		where += ` AND type=$` + itoaArg(len(args))
	}
	if search != "" {
		args = append(args, "%"+search+"%")
		n := itoaArg(len(args))
		where += ` AND (username ILIKE $` + n + ` OR display_name ILIKE $` + n + `)`
	}
	if cursor := req.Cursor; cursor != nil {
		atArg, idArg := itoaArg(len(args)+1), itoaArg(len(args)+2)
		args = append(args, cursor.At, cursor.ID)
		where += ` AND (created_at, id) > ($` + atArg + `, $` + idArg + `::uuid)`
	}
	args = append(args, req.Limit+1)
	rows, err := db.Query(ctx,
		`SELECT `+identityCols+` FROM identities WHERE `+where+
			` ORDER BY created_at ASC, id ASC LIMIT $`+itoaArg(len(args)), args...)
	if err != nil {
		return pagination.CursorPage[didentity.Identity]{}, wrapQuery(err, "list identities")
	}
	defer rows.Close()
	out := []didentity.Identity{}
	for rows.Next() {
		i, err := scanIdentity(rows)
		if err != nil {
			return pagination.CursorPage[didentity.Identity]{}, err
		}
		out = append(out, *i)
	}
	if err := rows.Err(); err != nil {
		return pagination.CursorPage[didentity.Identity]{}, wrapQuery(err, "list identities")
	}
	hasMore := len(out) > req.Limit
	if hasMore {
		out = out[:req.Limit]
	}
	var next *pagination.Cursor
	if hasMore {
		last := out[len(out)-1]
		next = &pagination.Cursor{At: last.CreatedAt, ID: last.ID}
	}
	return pagination.NewCursorPage(out, hasMore, next, req.Limit), nil
}

func (r *IdentityRepo) UpdateIdentity(ctx context.Context, i *didentity.Identity) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
		UPDATE identities SET username=$3, display_name=$4, email=$5, avatar_url=$6, description=$7, status=$8, metadata=$9, updated_at=$10
		WHERE tenant_id=$1 AND id=$2`,
		i.TenantID, i.ID, i.Username, i.DisplayName, i.Email, i.AvatarURL, i.Description, i.Status,
		jsonOrObject(mustJSON(i.Metadata)), i.UpdatedAt)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("identity")
	}
	return wrapQuery(err, "update identity")
}

func (r *IdentityRepo) CreateCredential(ctx context.Context, c *didentity.Credential) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO credentials (id, tenant_id, identity_id, type, name, prefix, secret_hash, status, expires_at, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		c.ID, c.TenantID, c.IdentityID, c.Type, c.Name, c.Prefix, c.SecretHash, c.Status, timePtr(c.ExpiresAt), c.CreatedAt)
	if uniqueViolation(err) {
		return apperrors.Conflict("credential prefix collision")
	}
	return wrapQuery(err, "create credential")
}

func scanCredential(row pgxRow) (*didentity.Credential, error) {
	var c didentity.Credential
	var expiresAt, lastUsed *time.Time
	if err := row.Scan(&c.ID, &c.TenantID, &c.IdentityID, &c.Type, &c.Name, &c.Prefix, &c.SecretHash,
		&c.Status, &expiresAt, &lastUsed, &c.CreatedAt); err != nil {
		return nil, wrapQuery(err, "credential")
	}
	c.ExpiresAt = expiresAt
	c.LastUsedAt = lastUsed
	return &c, nil
}

const credentialCols = `id, tenant_id, identity_id, type, name, prefix, secret_hash, status, expires_at, last_used_at, created_at`

func (r *IdentityRepo) GetCredential(ctx context.Context, credentialID string) (*didentity.Credential, error) {
	return scanCredential(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+credentialCols+` FROM credentials WHERE id=$1`, credentialID))
}

func (r *IdentityRepo) GetCredentialByPrefix(ctx context.Context, prefix string) (*didentity.Credential, error) {
	return scanCredential(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+credentialCols+` FROM credentials WHERE prefix=$1`, prefix))
}

func (r *IdentityRepo) ListCredentials(ctx context.Context, tenantID, identityID string) ([]didentity.Credential, int64, error) {
	db := r.store.db(ctx)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM credentials WHERE tenant_id=$1 AND identity_id=$2`, tenantID, identityID).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count credentials")
	}
	rows, err := db.Query(ctx,
		`SELECT `+credentialCols+` FROM credentials WHERE tenant_id=$1 AND identity_id=$2 ORDER BY created_at DESC`,
		tenantID, identityID)
	if err != nil {
		return nil, 0, wrapQuery(err, "list credentials")
	}
	defer rows.Close()
	var out []didentity.Credential
	for rows.Next() {
		c, err := scanCredential(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *c)
	}
	return out, total, wrapQuery(rows.Err(), "list credentials")
}

func (r *IdentityRepo) RevokeCredential(ctx context.Context, tenantID, credentialID string, at time.Time) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `UPDATE credentials SET status='revoked' WHERE tenant_id=$1 AND id=$2`, tenantID, credentialID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("credential")
	}
	return wrapQuery(err, "revoke credential")
}

func (r *IdentityRepo) TouchCredential(ctx context.Context, credentialID string, at time.Time) error {
	_, err := r.store.db(ctx).Exec(ctx, `UPDATE credentials SET last_used_at=$2 WHERE id=$1`, credentialID, at)
	return wrapQuery(err, "touch credential")
}

func (r *IdentityRepo) CreateMembership(ctx context.Context, m *didentity.Membership) error {
	refs := []reference{{aWorkspace, "workspace_id", m.WorkspaceID}}
	switch m.ResourceType {
	case didentity.ResourceWorkspace:
		refs = append(refs, reference{aWorkspace, "resource_id", m.ResourceID})
	case didentity.ResourceHierarchyNode:
		refs = append(refs, reference{aNode, "resource_id", m.ResourceID})
	case didentity.ResourceBoard:
		refs = append(refs, reference{aBoard, "resource_id", m.ResourceID})
	}
	if err := r.store.requireReferences(ctx, m.TenantID, refs...); err != nil {
		return err
	}
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO memberships (id, tenant_id, workspace_id, identity_id, resource_type, resource_id, role_keys, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		m.ID, m.TenantID, interfaceOrNil(m.WorkspaceID), m.IdentityID, m.ResourceType, interfaceOrNil(m.ResourceID),
		jsonArray(mustJSON(m.RoleKeys)), m.CreatedAt)
	return wrapQuery(err, "create membership")
}

// scanMembership reads membershipCols, and whatever follows them into extra.
func scanMembership(row pgxRow, extra ...any) (*didentity.Membership, error) {
	var m didentity.Membership
	var workspaceID, resourceID *string
	var roleKeys []byte
	dest := append([]any{&m.ID, &m.TenantID, &workspaceID, &m.IdentityID, &m.ResourceType, &resourceID, &roleKeys, &m.CreatedAt}, extra...)
	if err := row.Scan(dest...); err != nil {
		return nil, wrapQuery(err, "membership")
	}
	m.WorkspaceID = workspaceID
	m.ResourceID = resourceID
	m.RoleKeys = scanStrings(roleKeys)
	return &m, nil
}

// membershipWorkspace is the workspace a membership's scope lies in. A node or
// board has its own; the stored column is optional and entered by hand. It is
// NULL for a node that no longer exists: that membership grants nothing.
const membershipWorkspace = `CASE memberships.resource_type
	WHEN 'hierarchy_node' THEN (SELECT n.workspace_id FROM hierarchy_nodes n WHERE n.tenant_id=memberships.tenant_id AND n.id=memberships.resource_id)
	WHEN 'board' THEN COALESCE((SELECT b.workspace_id FROM board_definitions b WHERE b.tenant_id=memberships.tenant_id AND b.id=memberships.resource_id), memberships.workspace_id)
	WHEN 'workspace' THEN COALESCE(memberships.resource_id, memberships.workspace_id)
	ELSE memberships.workspace_id END`

const membershipCols = `id, tenant_id, ` + membershipWorkspace + ` AS workspace_id, identity_id, resource_type, resource_id, role_keys, created_at`

// membershipResource names what a membership is on, as MembershipResource. It
// is NULL for the tenant and for a resource that no longer exists or is outside
// the scope. The path leaves out the names of nodes outside the scope.
func membershipResource(scope dpolicy.ReadScope, args *[]any) string {
	return `CASE memberships.resource_type
	WHEN 'hierarchy_node' THEN (SELECT jsonb_build_object('name', n.name, 'archived', n.archived_at IS NOT NULL,
			'path', jsonb_build_array(w.name) || COALESCE((SELECT jsonb_agg(a.name ORDER BY a.depth) FROM hierarchy_nodes a
				WHERE a.tenant_id=n.tenant_id AND a.workspace_id=n.workspace_id AND a.id<>n.id
				AND a.id = ANY(string_to_array(trim(both '/' from n.path), '/')::uuid[])` + ReadableNodes(scope, "a", args) + `), '[]'::jsonb))
		FROM hierarchy_nodes n JOIN workspaces w ON w.id=n.workspace_id
		WHERE n.tenant_id=memberships.tenant_id AND n.id=memberships.resource_id` + ReadableNodes(scope, "n", args) + `)
	WHEN 'board' THEN (SELECT jsonb_build_object('name', b.name, 'archived', b.archived_at IS NOT NULL, 'path', jsonb_build_array(w.name))
		FROM board_definitions b JOIN workspaces w ON w.id=b.workspace_id
		WHERE b.tenant_id=memberships.tenant_id AND b.id=memberships.resource_id` + ReadableBoards(scope, "b", args) + `)
	WHEN 'workspace' THEN (SELECT jsonb_build_object('name', w.name, 'archived', w.status='archived', 'path', '[]'::jsonb)
		FROM workspaces w WHERE w.tenant_id=memberships.tenant_id AND w.id=memberships.resource_id)
	END`
}

func (r *IdentityRepo) GetMembership(ctx context.Context, tenantID, membershipID string) (*didentity.Membership, error) {
	return scanMembership(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+membershipCols+` FROM memberships WHERE tenant_id=$1 AND id=$2`, tenantID, membershipID))
}

func (r *IdentityRepo) DeleteMembership(ctx context.Context, tenantID, membershipID string) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `DELETE FROM memberships WHERE tenant_id=$1 AND id=$2`, tenantID, membershipID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("membership")
	}
	return wrapQuery(err, "delete membership")
}

func (r *IdentityRepo) ListMembershipsForIdentity(ctx context.Context, tenantID, identityID string) ([]didentity.Membership, error) {
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT `+membershipCols+` FROM memberships WHERE tenant_id=$1 AND identity_id=$2 ORDER BY created_at`, tenantID, identityID)
	if err != nil {
		return nil, wrapQuery(err, "list memberships")
	}
	defer rows.Close()
	var out []didentity.Membership
	for rows.Next() {
		m, err := scanMembership(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, wrapQuery(rows.Err(), "list memberships")
}

func (r *IdentityRepo) ListMembershipsForTenant(ctx context.Context, tenantID string, identityID *string, scope dpolicy.ReadScope, page pagination.PageRequest) ([]didentity.Membership, int64, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1`
	args := []any{tenantID}
	if identityID != nil {
		args = append(args, *identityID)
		where += ` AND identity_id=$` + itoaArg(len(args))
	}
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM memberships WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count memberships")
	}
	resource := membershipResource(scope, &args)
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `SELECT `+membershipCols+`, `+resource+` FROM memberships WHERE `+where+
		` ORDER BY created_at LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list tenant memberships")
	}
	defer rows.Close()
	var out []didentity.Membership
	for rows.Next() {
		var resource []byte
		m, err := scanMembership(rows, &resource)
		if err != nil {
			return nil, 0, err
		}
		if resource != nil {
			if err := json.Unmarshal(resource, &m.Resource); err != nil {
				return nil, 0, wrapQuery(err, "membership resource")
			}
		}
		out = append(out, *m)
	}
	return out, total, wrapQuery(rows.Err(), "list tenant memberships")
}

func itoaArg(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [8]byte
	pos := len(buf)
	for n > 0 {
		pos--
		buf[pos] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[pos:])
}

var _ dpolicy.Resource // keep dpolicy import for shared helpers (no-op)
