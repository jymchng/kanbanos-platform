// Package identity implements human, agent, and service account identity
// management with credentials and memberships (PRD 16).
package identity

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	didentity "github.com/kanbanos/platform/internal/domain/identity"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/hash"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
	"github.com/kanbanos/platform/internal/shared/validate"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)

// Repository abstracts identity persistence.
type Repository interface {
	// InTx runs fn in one transaction that the repository joins through ctx.
	InTx(ctx context.Context, fn func(ctx context.Context) error) error

	CreateIdentity(ctx context.Context, i *didentity.Identity) error
	GetIdentity(ctx context.Context, tenantID, identityID string) (*didentity.Identity, error)
	GetIdentityByUsername(ctx context.Context, tenantID, username string) (*didentity.Identity, error)
	ListIdentities(ctx context.Context, tenantID string, identityType *didentity.IdentityType, search string, page pagination.PageRequest) ([]didentity.Identity, int64, error)
	ListIdentitiesByIDs(ctx context.Context, tenantID string, ids []string) ([]didentity.Identity, error)
	ListIdentitiesPage(ctx context.Context, tenantID string, identityType *didentity.IdentityType, search string, req pagination.CursorRequest) (pagination.CursorPage[didentity.Identity], error)
	UpdateIdentity(ctx context.Context, i *didentity.Identity) error

	CreateCredential(ctx context.Context, c *didentity.Credential) error
	GetCredential(ctx context.Context, credentialID string) (*didentity.Credential, error)
	GetCredentialByPrefix(ctx context.Context, prefix string) (*didentity.Credential, error)
	ListCredentials(ctx context.Context, tenantID, identityID string) ([]didentity.Credential, int64, error)
	RevokeCredential(ctx context.Context, tenantID, credentialID string, at time.Time) error
	TouchCredential(ctx context.Context, credentialID string, at time.Time) error

	CreateMembership(ctx context.Context, m *didentity.Membership) error
	GetMembership(ctx context.Context, tenantID, membershipID string) (*didentity.Membership, error)
	DeleteMembership(ctx context.Context, tenantID, membershipID string) error
	ListMembershipsForIdentity(ctx context.Context, tenantID, identityID string) ([]didentity.Membership, error)
	ListMembershipsForTenant(ctx context.Context, tenantID string, identityID *string, scope dpolicy.ReadScope, page pagination.PageRequest) ([]didentity.Membership, int64, error)
}

// Enforcer is the authorization boundary (implemented by the policy service).
type Enforcer interface {
	apppolicy.Reader
	// AuthorizeRoleGrant rejects unknown role keys and roles that carry
	// permissions the caller does not hold tenant-wide.
	AuthorizeRoleGrant(ctx context.Context, tenantID string, roleKeys []string) error
}

// Resource types named in authorization decisions and policy rules.
const (
	resourceIdentity   = "identity"
	resourceCredential = "credential"
	resourceMembership = "membership"
)

// Service implements identity use cases. Identities, credentials and
// memberships are tenant administration: writes, and reads of another
// identity's credentials or memberships, need manage_permissions through a
// tenant-scoped membership. Callers keep self-service over their own record.
type Service struct {
	repo     Repository
	enforcer Enforcer
}

func NewService(repo Repository, enforcer Enforcer) *Service {
	return &Service{repo: repo, enforcer: enforcer}
}

func (s *Service) requireAdmin(ctx context.Context, tenantID, resourceType string) error {
	return apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionManagePerms, resourceType, tenantID)
}

// requireSelfOrAdmin lets an identity act on its own record; anyone else
// needs manage_permissions.
func (s *Service) requireSelfOrAdmin(ctx context.Context, tenantID, ownerID, resourceType string) error {
	if idn, ok := appctx.IdentityFrom(ctx); ok && idn.TenantID == tenantID && idn.ID == ownerID {
		return nil
	}
	return s.requireAdmin(ctx, tenantID, resourceType)
}

// RegisterUserInput is the validated input for human registration.
type RegisterUserInput struct {
	Username    string         `json:"username"`
	DisplayName string         `json:"display_name"`
	Email       string         `json:"email"`
	Password    string         `json:"password"`
	Description string         `json:"description"`
	Metadata    map[string]any `json:"metadata"`
}

// RegisterUser creates a human identity plus a password credential.
func (s *Service) RegisterUser(ctx context.Context, tenantID string, in RegisterUserInput) (*didentity.Identity, error) {
	if err := s.requireAdmin(ctx, tenantID, resourceIdentity); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("display_name", in.DisplayName, 120); err != nil {
		return nil, err
	}
	if !usernamePattern.MatchString(in.Username) {
		return nil, apperrors.Validation("username must match %s", usernamePattern.String()).OnField("username")
	}
	if len(in.Password) < 8 {
		return nil, apperrors.Validation("password must be at least 8 characters")
	}
	if existing, err := s.repo.GetIdentityByUsername(ctx, tenantID, in.Username); err == nil && existing != nil {
		return nil, apperrors.Conflict("username %q already taken", in.Username)
	}
	now := clock.Now()
	idn := &didentity.Identity{
		ID:          id.NewID(),
		TenantID:    tenantID,
		Type:        didentity.TypeHuman,
		Username:    in.Username,
		DisplayName: in.DisplayName,
		Email:       in.Email,
		Description: in.Description,
		Status:      didentity.StatusActive,
		Metadata:    in.Metadata,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	password, err := newCredential(tenantID, idn.ID, didentity.CredentialPassword, "login password", in.Password, nil)
	if err != nil {
		return nil, err
	}
	err = s.repo.InTx(ctx, func(ctx context.Context) error {
		if err := s.repo.CreateIdentity(ctx, idn); err != nil {
			return err
		}
		return s.repo.CreateCredential(ctx, password)
	})
	if err != nil {
		return nil, err
	}
	return idn, nil
}

// CreateAgentIdentity creates an agent identity record (the profile and
// token are handled by the agent engine, PRD 18).
func (s *Service) CreateAgentIdentity(ctx context.Context, tenantID string, in RegisterUserInput) (*didentity.Identity, error) {
	if err := s.requireAdmin(ctx, tenantID, resourceIdentity); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("display_name", in.DisplayName, 120); err != nil {
		return nil, err
	}
	if !usernamePattern.MatchString(in.Username) {
		return nil, apperrors.Validation("username must match %s", usernamePattern.String()).OnField("username")
	}
	now := clock.Now()
	idn := &didentity.Identity{
		ID:          id.NewID(),
		TenantID:    tenantID,
		Type:        didentity.TypeAgent,
		Username:    in.Username,
		DisplayName: in.DisplayName,
		Email:       in.Email,
		Description: in.Description,
		Status:      didentity.StatusActive,
		Metadata:    in.Metadata,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.repo.CreateIdentity(ctx, idn); err != nil {
		return nil, err
	}
	return idn, nil
}

// Login verifies credentials and returns the identity together with the ID of
// the password credential that matched, which the session token is bound to
// (PRD 29.1). It reads through the repository because the request is not
// authenticated yet, or may carry an unrelated identity's token.
func (s *Service) Login(ctx context.Context, tenantID, username, password string) (*didentity.Identity, string, error) {
	idn, err := s.repo.GetIdentityByUsername(ctx, tenantID, username)
	if err != nil {
		return nil, "", apperrors.Unauthorized("invalid username or password")
	}
	if idn.Status != didentity.StatusActive {
		return nil, "", apperrors.Unauthorized("identity is not active")
	}
	creds, _, err := s.repo.ListCredentials(ctx, tenantID, idn.ID)
	if err != nil {
		return nil, "", err
	}
	for _, c := range creds {
		if c.Type != didentity.CredentialPassword || c.Status != didentity.StatusActive {
			continue
		}
		if hash.VerifySecret(password, c.SecretHash) {
			_ = s.repo.TouchCredential(ctx, c.ID, clock.Now())
			return idn, c.ID, nil
		}
	}
	return nil, "", apperrors.Unauthorized("invalid username or password")
}

// CreateCredentialResult returns the plaintext secret exactly once.
type CreateCredentialResult struct {
	Credential didentity.Credential `json:"credential"`
	Secret     string               `json:"secret"` // shown once, never stored in plaintext
}

// CreateCredential issues an API key or agent token; passwords are handled
// by RegisterUser. The plaintext secret is returned once and only its hash
// is persisted (PRD 29.2).
func (s *Service) CreateCredential(ctx context.Context, tenantID, identityID string, credType didentity.CredentialType, name string, ttl *time.Duration) (*CreateCredentialResult, error) {
	if err := s.requireAdmin(ctx, tenantID, resourceCredential); err != nil {
		return nil, err
	}
	if _, err := s.repo.GetIdentity(ctx, tenantID, identityID); err != nil {
		return nil, err
	}
	switch credType {
	case didentity.CredentialPassword:
		return nil, apperrors.Validation("use RegisterUser/UpdatePassword for password credentials")
	case didentity.CredentialAPIKey, didentity.CredentialAgentToken:
	default:
		return nil, apperrors.Validation("unknown credential type %q", string(credType))
	}
	secret := generateSecret()
	cred, err := newCredential(tenantID, identityID, credType, name, secret, ttl)
	if err != nil {
		return nil, err
	}
	if err := s.repo.CreateCredential(ctx, cred); err != nil {
		return nil, err
	}
	return &CreateCredentialResult{Credential: *cred, Secret: secret}, nil
}

// newCredential hashes the secret, which is slow: call it outside a transaction.
func newCredential(tenantID, identityID string, credType didentity.CredentialType, name, secret string, ttl *time.Duration) (*didentity.Credential, error) {
	hashed, err := hash.HashSecret(secret)
	if err != nil {
		return nil, err
	}
	prefix := credentialPrefix(credType)
	now := clock.Now()
	var expiresAt *time.Time
	if ttl != nil {
		t := now.Add(*ttl)
		expiresAt = &t
	}
	return &didentity.Credential{
		ID:         id.NewID(),
		TenantID:   tenantID,
		IdentityID: identityID,
		Type:       credType,
		Name:       name,
		Prefix:     prefix,
		SecretHash: hashed,
		Status:     didentity.StatusActive,
		ExpiresAt:  expiresAt,
		CreatedAt:  now,
	}, nil
}

// CheckCredentialActive verifies a credential referenced by a token is
// present, active, and unexpired (revocation support, PRD 29.1).
func (s *Service) CheckCredentialActive(ctx context.Context, credentialID string) error {
	cred, err := s.repo.GetCredential(ctx, credentialID)
	if err != nil {
		return apperrors.Unauthorized("credential not found")
	}
	if cred.Status != didentity.StatusActive {
		return apperrors.Unauthorized("credential revoked")
	}
	if cred.ExpiresAt != nil && clock.Now().After(*cred.ExpiresAt) {
		return apperrors.Unauthorized("credential expired")
	}
	return nil
}

// RevokeCredential revokes a credential; an identity may revoke its own.
func (s *Service) RevokeCredential(ctx context.Context, tenantID, credentialID string) error {
	cred, err := s.repo.GetCredential(ctx, credentialID)
	if err != nil {
		return err
	}
	if cred.TenantID != tenantID {
		return apperrors.NotFound("credential not found")
	}
	if err := s.requireSelfOrAdmin(ctx, tenantID, cred.IdentityID, resourceCredential); err != nil {
		return err
	}
	return s.repo.RevokeCredential(ctx, tenantID, credentialID, clock.Now())
}

func (s *Service) ListCredentials(ctx context.Context, tenantID, identityID string, page pagination.PageRequest) (pagination.Page[didentity.Credential], error) {
	if err := s.requireSelfOrAdmin(ctx, tenantID, identityID, resourceCredential); err != nil {
		return pagination.Page[didentity.Credential]{}, err
	}
	items, total, err := s.repo.ListCredentials(ctx, tenantID, identityID)
	if err != nil {
		return pagination.Page[didentity.Credential]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// Membership inputs.

type GrantMembershipInput struct {
	IdentityID   string   `json:"identity_id"`
	WorkspaceID  *string  `json:"workspace_id"`
	ResourceType string   `json:"resource_type"`
	ResourceID   *string  `json:"resource_id"`
	RoleKeys     []string `json:"role_keys"`
}

// GrantMembership binds an identity to a resource scope with roles (PRD 16.2).
// Whatever the scope, a caller can only grant roles whose permissions it
// holds itself tenant-wide.
func (s *Service) GrantMembership(ctx context.Context, tenantID string, in GrantMembershipInput) (*didentity.Membership, error) {
	if err := s.requireAdmin(ctx, tenantID, resourceMembership); err != nil {
		return nil, err
	}
	if _, err := s.repo.GetIdentity(ctx, tenantID, in.IdentityID); err != nil {
		return nil, err
	}
	if len(in.RoleKeys) == 0 {
		return nil, apperrors.Validation("at least one role key is required")
	}
	switch in.ResourceType {
	case didentity.ResourceTenant, didentity.ResourceWorkspace,
		didentity.ResourceHierarchyNode, didentity.ResourceBoard:
	default:
		return nil, apperrors.Validation("resource_type must be tenant|workspace|hierarchy_node|board")
	}
	if in.ResourceType == didentity.ResourceTenant && in.ResourceID != nil {
		return nil, apperrors.Validation("tenant membership must not carry a resource_id")
	}
	if in.ResourceType != didentity.ResourceTenant && in.ResourceID == nil {
		return nil, apperrors.Validation("resource_id is required for %s membership", in.ResourceType)
	}
	if err := s.enforcer.AuthorizeRoleGrant(ctx, tenantID, in.RoleKeys); err != nil {
		return nil, err
	}
	m := &didentity.Membership{
		ID:           id.NewID(),
		TenantID:     tenantID,
		WorkspaceID:  in.WorkspaceID,
		IdentityID:   in.IdentityID,
		ResourceType: in.ResourceType,
		ResourceID:   in.ResourceID,
		RoleKeys:     in.RoleKeys,
		CreatedAt:    clock.Now(),
	}
	if err := s.repo.CreateMembership(ctx, m); err != nil {
		return nil, err
	}
	return m, nil
}

func (s *Service) RevokeMembership(ctx context.Context, tenantID, membershipID string) error {
	if err := s.requireAdmin(ctx, tenantID, resourceMembership); err != nil {
		return err
	}
	return s.repo.DeleteMembership(ctx, tenantID, membershipID)
}

// ListMemberships returns one identity's memberships.
func (s *Service) ListMemberships(ctx context.Context, tenantID, identityID string) ([]didentity.Membership, error) {
	if err := s.requireSelfOrAdmin(ctx, tenantID, identityID, resourceMembership); err != nil {
		return nil, err
	}
	return s.repo.ListMembershipsForIdentity(ctx, tenantID, identityID)
}

// ListTenantMemberships returns the tenant's memberships, optionally of one
// identity. Without that filter it always needs manage_permissions.
func (s *Service) ListTenantMemberships(ctx context.Context, tenantID string, identityID *string, page pagination.PageRequest) (pagination.Page[didentity.Membership], error) {
	owner := ""
	if identityID != nil {
		owner = *identityID
	}
	if err := s.requireSelfOrAdmin(ctx, tenantID, owner, resourceMembership); err != nil {
		return pagination.Page[didentity.Membership]{}, err
	}
	scope, err := s.enforcer.ReadScope(ctx, tenantID) // for the names of boards and nodes
	if err != nil {
		return pagination.Page[didentity.Membership]{}, err
	}
	items, total, err := s.repo.ListMembershipsForTenant(ctx, tenantID, identityID, scope, page.Normalize())
	if err != nil {
		return pagination.Page[didentity.Membership]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// Identities.

// GetIdentity and ListIdentities stay readable by every tenant identity:
// assignee pickers and mentions depend on the directory.
func (s *Service) GetIdentity(ctx context.Context, tenantID, identityID string) (*didentity.Identity, error) {
	return s.repo.GetIdentity(ctx, tenantID, identityID)
}

// ResolveUsernames maps @usernames to identity IDs within one tenant,
// preserving input order and skipping names that do not exist. It is the
// directory lookup the task engine uses for comment mentions.
func (s *Service) ResolveUsernames(ctx context.Context, tenantID string, usernames []string) ([]string, error) {
	if len(usernames) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(usernames))
	for _, username := range usernames {
		idn, err := s.repo.GetIdentityByUsername(ctx, tenantID, username)
		if err != nil {
			if apperrors.Is(err, apperrors.CodeNotFound) {
				continue // unknown mention: ignore rather than fail the comment
			}
			return nil, err
		}
		ids = append(ids, idn.ID)
	}
	return ids, nil
}

// UpdateIdentity edits display name, email, description and metadata. An
// identity may edit its own record; username and password are not editable
// here and are ignored.
func (s *Service) UpdateIdentity(ctx context.Context, tenantID, identityID string, in RegisterUserInput) (*didentity.Identity, error) {
	if err := s.requireSelfOrAdmin(ctx, tenantID, identityID, resourceIdentity); err != nil {
		return nil, err
	}
	idn, err := s.repo.GetIdentity(ctx, tenantID, identityID)
	if err != nil {
		return nil, err
	}
	if in.DisplayName != "" {
		idn.DisplayName = in.DisplayName
	}
	if in.Email != "" {
		idn.Email = in.Email
	}
	if in.Description != "" {
		idn.Description = in.Description
	}
	if in.Metadata != nil {
		idn.Metadata = in.Metadata
	}
	idn.UpdatedAt = clock.Now()
	if err := s.repo.UpdateIdentity(ctx, idn); err != nil {
		return nil, err
	}
	return idn, nil
}

func (s *Service) ListIdentities(ctx context.Context, tenantID string, identityType *didentity.IdentityType, search string, page pagination.PageRequest) (pagination.Page[didentity.Identity], error) {
	items, total, err := s.repo.ListIdentities(ctx, tenantID, identityType, search, page.Normalize())
	if err != nil {
		return pagination.Page[didentity.Identity]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// ListIdentitiesTyped accepts the identity type as a plain string.
func (s *Service) ListIdentitiesTyped(ctx context.Context, tenantID string, identityType *string, search string, page pagination.PageRequest) (pagination.Page[didentity.Identity], error) {
	return s.ListIdentities(ctx, tenantID, identityTypeOf(identityType), search, page)
}

// ListIdentitiesByIDs resolves a bounded set of identity ids in one query.
func (s *Service) ListIdentitiesByIDs(ctx context.Context, tenantID string, ids []string) ([]didentity.Identity, error) {
	if len(ids) == 0 {
		return []didentity.Identity{}, nil
	}
	return s.repo.ListIdentitiesByIDs(ctx, tenantID, ids)
}

// ListIdentitiesPage is the keyset-paginated directory listing used by
// on-demand pickers: q narrows the directory and the cursor walks it without
// paying for an exact COUNT or skipping rows.
func (s *Service) ListIdentitiesPage(ctx context.Context, tenantID string, identityType *didentity.IdentityType, search string, req pagination.CursorRequest) (pagination.CursorPage[didentity.Identity], error) {
	return s.repo.ListIdentitiesPage(ctx, tenantID, identityType, search, req.Normalize())
}

// ListIdentitiesPageTyped accepts the identity type as a plain string.
func (s *Service) ListIdentitiesPageTyped(ctx context.Context, tenantID string, identityType *string, search string, req pagination.CursorRequest) (pagination.CursorPage[didentity.Identity], error) {
	return s.ListIdentitiesPage(ctx, tenantID, identityTypeOf(identityType), search, req)
}

func identityTypeOf(identityType *string) *didentity.IdentityType {
	if identityType == nil {
		return nil
	}
	v := didentity.IdentityType(*identityType)
	return &v
}

func generateSecret() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic("identity: crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(b)
}

func credentialPrefix(t didentity.CredentialType) string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic("identity: crypto/rand unavailable: " + err.Error())
	}
	base := "cred"
	switch t {
	case didentity.CredentialAPIKey:
		base = "key"
	case didentity.CredentialAgentToken:
		base = "agtk"
	case didentity.CredentialPassword:
		base = "pw"
	}
	return fmt.Sprintf("%s_%s", base, strings.ToLower(hex.EncodeToString(b)))
}
