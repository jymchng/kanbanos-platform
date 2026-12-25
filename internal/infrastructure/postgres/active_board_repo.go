package postgres

import "context"

// ActiveBoardWorkspace returns the workspace of a board that is not archived.
func (r *TaskRepo) ActiveBoardWorkspace(ctx context.Context, tenantID, boardID string) (string, error) {
	var workspaceID string
	err := r.store.db(ctx).QueryRow(ctx,
		`SELECT workspace_id FROM board_definitions WHERE tenant_id=$1 AND id=$2 AND archived_at IS NULL`,
		tenantID, boardID).Scan(&workspaceID)
	return workspaceID, wrapQuery(err, "board")
}
