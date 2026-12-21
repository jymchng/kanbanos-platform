package http

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	appaudit "github.com/kanbanos/platform/internal/application/audit"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	daudit "github.com/kanbanos/platform/internal/domain/audit"
	didentity "github.com/kanbanos/platform/internal/domain/identity"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func apperrorsValidation(msg string) error {
	return apperrors.Validation("%s", msg)
}

// didentityCredentialType aliases the credential type for handlers.
type didentityCredentialType = didentity.CredentialType

const didentityTypeAgent = didentity.CredentialAgentToken

// appAuditFilter aliases the audit filter.
type appAuditFilter = appaudit.Filter

// appnotificationUpsert aliases the notification rule input.
type appnotificationUpsert = appnotification.UpsertRuleInput

func notificationRuleInput(in appnotificationUpsert) appnotificationUpsert { return in }

// auditEventFor builds an audit event for handler actions.
func auditEventFor(tenantID, action, resourceType, resourceID string) daudit.Event {
	return daudit.Event{
		TenantID: tenantID, Action: action, ResourceType: resourceType, ResourceID: resourceID, Source: "rest",
	}
}

// auditEventWithAfter builds an audit event carrying a JSON "after" payload
// (e.g. the cancellation reason) without leaking it into the URL or logs.
func auditEventWithAfter(tenantID, action, resourceType, resourceID string, after map[string]any) daudit.Event {
	return auditEventWithChanges(tenantID, action, resourceType, resourceID, nil, after)
}

// auditEventWithChanges builds an audit event carrying optional JSON
// "before"/"after" payloads (e.g. the cancellation record a reopen clears).
func auditEventWithChanges(tenantID, action, resourceType, resourceID string, before, after map[string]any) daudit.Event {
	evt := auditEventFor(tenantID, action, resourceType, resourceID)
	if before != nil {
		if b, err := json.Marshal(before); err == nil {
			evt.Before = b
		}
	}
	if after != nil {
		if b, err := json.Marshal(after); err == nil {
			evt.After = b
		}
	}
	return evt
}

func identityFrom(r *http.Request) (appctx.IdentityContext, bool) {
	return appctx.IdentityFrom(r.Context())
}

func errUnauthorized() error {
	return apperrors.Unauthorized("authentication required")
}

func contextWithTimeout(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 10*time.Second)
}

// tenantIDFrom returns the caller's tenant or the ?tenant_id override for
// platform-level listings (tenants are listed platform-wide only when the
// caller is authenticated; creation is tenant-scoped by token otherwise).
func tenantIDFrom(r *http.Request) (string, error) {
	idn, ok := appctx.IdentityFrom(r.Context())
	if !ok {
		return "", apperrors.Unauthorized("authentication required")
	}
	return idn.TenantID, nil
}

func actorFrom(r *http.Request) string {
	return appctx.ActorID(r.Context())
}

// rolesList reads the tenant role catalogue (read-only projection).
func (s *Server) rolesList(ctx context.Context, tenantID string) ([]map[string]any, error) {
	rows, err := s.store.Query(ctx, "SELECT key, name, description, permissions FROM roles WHERE tenant_id=$1 ORDER BY key", tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var key, name, description string
		var perms []byte
		if err := rows.Scan(&key, &name, &description, &perms); err != nil {
			return nil, err
		}
		var permissions []string
		_ = jsonUnmarshal(perms, &permissions)
		out = append(out, map[string]any{"key": key, "name": name, "description": description, "permissions": permissions})
	}
	return out, rows.Err()
}

func jsonUnmarshal(b []byte, v any) error {
	return json.Unmarshal(b, v)
}
