package http

import (
	"net/http"
	"time"

	appidentity "github.com/kanbanos/platform/internal/application/identity"
	apptenant "github.com/kanbanos/platform/internal/application/tenant"
	daudit "github.com/kanbanos/platform/internal/domain/audit"
	dtenant "github.com/kanbanos/platform/internal/domain/tenant"
	"github.com/kanbanos/platform/internal/shared/authx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// Login issues an HS256 session token bound to a credential (PRD 29.1).
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TenantSlug string `json:"tenant_slug"`
		Username   string `json:"username"`
		Password   string `json:"password"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	tenant, err := s.tenants.GetTenantBySlug(r.Context(), in.TenantSlug)
	if err != nil {
		writeError(w, apperrors.Unauthorized("invalid tenant, username, or password"))
		return
	}
	// The token is bound to the password credential that was just verified so
	// revocation is immediate (PRD 29.2).
	identity, credID, err := s.identities.Login(r.Context(), tenant.ID, in.Username, in.Password)
	if err != nil {
		writeError(w, err)
		return
	}
	token, err := authx.IssueToken([]byte(s.config.AuthSecret), map[string]any{
		authx.ClaimSub:    identity.ID,
		authx.ClaimTenant: tenant.ID,
		authx.ClaimType:   string(identity.Type),
		authx.ClaimCred:   credID,
	}, 24*time.Hour)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), daudit.Event{
		TenantID: tenant.ID, ActorID: identity.ID, ActorType: daudit.ActorHuman,
		Action: "auth_event", ResourceType: "identity", ResourceID: identity.ID,
		Source: "rest", IP: r.RemoteAddr,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"token": token,
		"identity": map[string]any{
			"id": identity.ID, "type": identity.Type, "username": identity.Username,
			"display_name": identity.DisplayName, "tenant_id": tenant.ID, "tenant_slug": tenant.Slug,
		},
	})
}

// Tenants and workspaces.

func (s *Server) handleListTenants(w http.ResponseWriter, r *http.Request) {
	page, err := s.tenants.ListTenants(r.Context(), pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleCreateTenant(w http.ResponseWriter, r *http.Request) {
	var in apptenant.CreateTenantInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	tenant, err := s.tenants.CreateTenant(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	workspace, err := s.tenants.CreateWorkspace(r.Context(), tenant.ID, apptenant.CreateWorkspaceInput{
		Name: "Default Workspace", Slug: "default",
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, map[string]any{"tenant": tenant, "workspace": workspace})
}

func (s *Server) handleGetTenant(w http.ResponseWriter, r *http.Request) {
	tenant, err := s.tenants.GetTenant(r.Context(), pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tenant)
}

func (s *Server) handleUpdateTenant(w http.ResponseWriter, r *http.Request) {
	var in apptenant.CreateTenantInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	tenant, err := s.tenants.UpdateTenant(r.Context(), pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tenant)
}

func (s *Server) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	page, err := s.tenants.ListWorkspaces(r.Context(), tenantID, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apptenant.CreateWorkspaceInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	workspace, err := s.tenants.CreateWorkspace(r.Context(), tenantID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, workspace)
}

func (s *Server) handleGetWorkspace(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	workspace, err := s.tenants.GetWorkspace(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, workspace)
}

var _ = dtenant.StatusActive

// Identities.

func (s *Server) handleListIdentities(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var identityType *string
	if t := r.URL.Query().Get("type"); t != "" {
		identityType = &t
	}
	search := r.URL.Query().Get("q")
	// `cursor` opts into keyset pagination (the picker sends it on every page,
	// empty for the first). Plain calls keep the offset contract.
	if r.URL.Query().Has("cursor") {
		req, err := cursorFromRequest(r)
		if err != nil {
			writeError(w, err)
			return
		}
		page, err := s.identities.ListIdentitiesPageTyped(r.Context(), tenantID, identityType, search, req)
		if err != nil {
			writeError(w, err)
			return
		}
		writeCursorPage(w, page)
		return
	}
	page, err := s.identities.ListIdentitiesTyped(r.Context(), tenantID, identityType, search, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleCreateIdentity(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in struct {
		Type        string `json:"type"`
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		Description string `json:"description"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	switch in.Type {
	case "human", "":
		identity, err := s.identities.RegisterUser(r.Context(), tenantID, appidentity.RegisterUserInput{
			Username: in.Username, DisplayName: in.DisplayName, Email: in.Email,
			Password: in.Password, Description: in.Description,
		})
		if err != nil {
			writeError(w, err)
			return
		}
		writeCreated(w, identity)
	case "agent":
		identity, err := s.identities.CreateAgentIdentity(r.Context(), tenantID, appidentity.RegisterUserInput{
			Username: in.Username, DisplayName: in.DisplayName, Email: in.Email, Description: in.Description,
		})
		if err != nil {
			writeError(w, err)
			return
		}
		writeCreated(w, identity)
	default:
		writeError(w, apperrors.Validation("type must be human or agent"))
	}
}

func (s *Server) handleGetIdentity(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	identity, err := s.identities.GetIdentity(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	body := map[string]any{"identity": identity}
	// The directory entry is readable by every member; the memberships of
	// another identity are not, so they are left out for those callers.
	memberships, err := s.identities.ListMemberships(r.Context(), tenantID, identity.ID)
	switch {
	case err == nil:
		body["memberships"] = memberships
	case !apperrors.Is(err, apperrors.CodeForbidden):
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Server) handleUpdateIdentity(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appidentity.RegisterUserInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	identity, err := s.identities.UpdateIdentity(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, identity)
}

func (s *Server) handleCreateCredential(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in struct {
		Type string `json:"type"`
		Name string `json:"name"`
		TTL  int    `json:"ttl_hours"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	var ttl *time.Duration
	if in.TTL > 0 {
		t := time.Duration(in.TTL) * time.Hour
		ttl = &t
	}
	result, err := s.identities.CreateCredential(r.Context(), tenantID, pathValue(r, "id"),
		didentityCredentialType(in.Type), in.Name, ttl)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, result)
}

func (s *Server) handleListCredentials(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	page, err := s.identities.ListCredentials(r.Context(), tenantID, pathValue(r, "id"), pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleRevokeCredential(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.identities.RevokeCredential(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

// Memberships.

func (s *Server) handleListMemberships(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var identityID *string
	if v := r.URL.Query().Get("identity_id"); v != "" {
		identityID = &v
	}
	page, err := s.identities.ListTenantMemberships(r.Context(), tenantID, identityID, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleGrantMembership(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appidentity.GrantMembershipInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	membership, err := s.identities.GrantMembership(r.Context(), tenantID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), daudit.Event{
		TenantID: tenantID, Action: "permission_change", ResourceType: "membership", ResourceID: membership.ID,
		Source: "rest",
	})
	writeCreated(w, membership)
}

func (s *Server) handleRevokeMembership(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.identities.RevokeMembership(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}
