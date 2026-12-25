package postgres

import (
	"context"

	dautomation "github.com/kanbanos/platform/internal/domain/automation"
)

// MarkWIPOver notes that the rule has seen the column over its limit. It
// reports false when that was noted before, also by another worker.
func (r *AutomationRepo) MarkWIPOver(ctx context.Context, tenantID, automationID string, column dautomation.WIPColumn) (bool, error) {
	tag, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO automation_wip_over (tenant_id, automation_id, board_id, column_key)
		SELECT tenant_id, id, $3, $4 FROM automation_definitions WHERE tenant_id=$1 AND id=$2
		ON CONFLICT DO NOTHING`, tenantID, automationID, column.BoardID, column.ColumnKey)
	return tag.RowsAffected() > 0, wrapQuery(err, "note a column over its limit")
}

// ClearWIPOver forgets the board's columns except those named.
func (r *AutomationRepo) ClearWIPOver(ctx context.Context, tenantID, automationID, boardID string, except []string) error {
	_, err := r.store.db(ctx).Exec(ctx, `
		DELETE FROM automation_wip_over
		WHERE tenant_id=$1 AND automation_id=$2 AND board_id=$3 AND column_key <> ALL($4::text[])`,
		tenantID, automationID, boardID, append([]string{}, except...))
	return wrapQuery(err, "forget columns within their limit")
}

// ListWIPOver returns the columns noted for the rule.
func (r *AutomationRepo) ListWIPOver(ctx context.Context, tenantID, automationID string) ([]dautomation.WIPColumn, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT board_id::text, column_key FROM automation_wip_over
		WHERE tenant_id=$1 AND automation_id=$2 ORDER BY board_id, column_key`, tenantID, automationID)
	if err != nil {
		return nil, wrapQuery(err, "list columns over their limit")
	}
	defer rows.Close()
	var out []dautomation.WIPColumn
	for rows.Next() {
		var c dautomation.WIPColumn
		if err := rows.Scan(&c.BoardID, &c.ColumnKey); err != nil {
			return nil, wrapQuery(err, "list columns over their limit")
		}
		out = append(out, c)
	}
	return out, wrapQuery(rows.Err(), "list columns over their limit")
}

// ReplaceWIPOver saves the rule with save and notes over as the only columns it
// has seen over their limit, both or neither.
func (r *AutomationRepo) ReplaceWIPOver(ctx context.Context, tenantID, automationID string, over []dautomation.WIPColumn, save func(ctx context.Context) error) error {
	return r.store.InTx(ctx, func(ctx context.Context) error {
		if err := save(ctx); err != nil {
			return err
		}
		if _, err := r.store.db(ctx).Exec(ctx,
			`DELETE FROM automation_wip_over WHERE tenant_id=$1 AND automation_id=$2`, tenantID, automationID); err != nil {
			return wrapQuery(err, "forget columns over their limit")
		}
		for _, column := range over {
			if _, err := r.MarkWIPOver(ctx, tenantID, automationID, column); err != nil {
				return err
			}
		}
		return nil
	})
}
