package policy

import (
	"context"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// ResolveSubject returns the caller as seen from res: the roles held through
// memberships that cover res (its tenant, workspace, board, node or a node
// above it) and the caller's capabilities. A role held somewhere else is not
// reported. Everything is read in res's tenant. An error means the subject is
// unknown, and callers must deny.
func (s *Service) ResolveSubject(ctx context.Context, res dpolicy.Resource) (dpolicy.Subject, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return dpolicy.Subject{}, apperrors.Unauthorized("authentication required")
	}
	rows, err := s.repo.MembershipsForIdentity(ctx, res.TenantID, idn.ID)
	if err != nil {
		return dpolicy.Subject{}, err
	}
	nodes := map[string]bool{}
	if res.NodeID != nil {
		nodes[*res.NodeID] = true
		ancestors, err := s.repo.AncestorIDs(ctx, res.TenantID, *res.NodeID)
		if err != nil {
			return dpolicy.Subject{}, err
		}
		for _, a := range ancestors {
			nodes[a] = true
		}
	}
	workspaceID, _ := res.Attributes["workspace_id"].(string)
	held := []string{}
	for _, m := range rows {
		covers := false
		switch m.ResourceType {
		case "tenant", "":
			covers = true
		case "workspace":
			id := m.ResourceID
			if id == "" {
				id = m.WorkspaceID
			}
			covers = id != "" && id == workspaceID
		case "hierarchy_node":
			covers = nodes[m.ResourceID]
		case "board":
			covers = res.BoardID != nil && m.ResourceID == *res.BoardID
		}
		if covers {
			held = append(held, m.RoleKeys...)
		}
	}
	// Memberships may still name a deleted role; only existing roles count.
	roles, err := s.repo.RolesByKeys(ctx, res.TenantID, held)
	if err != nil {
		return dpolicy.Subject{}, err
	}
	caps, err := s.repo.ProfileCapabilities(ctx, res.TenantID, idn.ID)
	if err != nil {
		return dpolicy.Subject{}, err
	}
	subject := dpolicy.Subject{ID: idn.ID, Type: string(idn.Type), TenantID: res.TenantID, Capabilities: caps}
	for _, role := range roles {
		subject.RoleKeys = append(subject.RoleKeys, role.Key)
	}
	return subject, nil
}
