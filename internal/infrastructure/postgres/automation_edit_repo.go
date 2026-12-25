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
		if err := r.lockAtVersion(txCtx, a.TenantID, a.ID, expectedVersion); err != nil {
			return err
		}
		if entry == nil {
			return r.UpdateDefinition(txCtx, a)
		}
		return r.UpdateDefinitionWithRoutingAudit(txCtx, a, entry)
	})
}

// DeleteDefinitionIfUnchanged deletes the rule only while it is still at the
// expected version.
func (r *AutomationRepo) DeleteDefinitionIfUnchanged(ctx context.Context, tenantID, automationID string, expectedVersion int) error {
	return r.store.InTx(ctx, func(txCtx context.Context) error {
		if err := r.lockAtVersion(txCtx, tenantID, automationID, expectedVersion); err != nil {
			return err
		}
		return r.DeleteDefinition(txCtx, tenantID, automationID)
	})
}

// lockAtVersion locks the rule for the rest of the transaction, or returns a
// concurrency conflict when it is at another version.
func (r *AutomationRepo) lockAtVersion(txCtx context.Context, tenantID, automationID string, expectedVersion int) error {
	var version int
	var updatedAt time.Time
	if err := r.store.db(txCtx).QueryRow(txCtx,
		`SELECT version, updated_at FROM automation_definitions WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,
		tenantID, automationID).Scan(&version, &updatedAt); err != nil {
		return wrapQuery(err, "automation definition")
	}
	if version != expectedVersion {
		return apperrors.ConcurrencyConflict(
			"automation was modified concurrently (expected version %d, current version %d)", expectedVersion, version,
		).WithDetails(map[string]any{"expected_version": expectedVersion, "current_version": version, "timestamp": updatedAt})
	}
	return nil
}
