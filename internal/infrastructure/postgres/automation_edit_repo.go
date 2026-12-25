package postgres

import (
	"context"
	"time"

	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// UpdateDefinitionIfUnchanged saves the rule only while it is still at the
// expected version. The row is locked for the comparison, so of two
// writers that read the same rule only the first one saves.
func (r *AutomationRepo) UpdateDefinitionIfUnchanged(ctx context.Context, a *dautomation.Definition, expectedVersion int, entry *dautomation.RoutingAudit) error {
	return r.store.InTx(ctx, func(txCtx context.Context) error {
		var version int
		var updatedAt time.Time
		if err := r.store.db(txCtx).QueryRow(txCtx,
			`SELECT version, updated_at FROM automation_definitions WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,
			a.TenantID, a.ID).Scan(&version, &updatedAt); err != nil {
			return wrapQuery(err, "automation definition")
		}
		if version != expectedVersion {
			return apperrors.ConcurrencyConflict(
				"automation was modified concurrently (expected version %d, current version %d)", expectedVersion, version,
			).
				WithDetails(map[string]any{"expected_version": expectedVersion, "current_version": version, "timestamp": updatedAt})
		}
		if entry == nil {
			return r.UpdateDefinition(txCtx, a)
		}
		return r.UpdateDefinitionWithRoutingAudit(txCtx, a, entry)
	})
}
