package postgres

import (
	"context"

	dtask "github.com/kanbanos/platform/internal/domain/task"
)

// Watch subscribes an identity to a card's notifications (idempotent).
func (r *TaskRepo) Watch(ctx context.Context, tenantID, taskID, identityID string) error {
	_, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO task_watchers (tenant_id, task_id, identity_id)
		VALUES ($1,$2,$3) ON CONFLICT (task_id, identity_id) DO NOTHING`,
		tenantID, taskID, identityID)
	return wrapQuery(err, "watch task")
}

// Unwatch removes an identity's subscription.
func (r *TaskRepo) Unwatch(ctx context.Context, tenantID, taskID, identityID string) error {
	_, err := r.store.db(ctx).Exec(ctx,
		`DELETE FROM task_watchers WHERE tenant_id=$1 AND task_id=$2 AND identity_id=$3`,
		tenantID, taskID, identityID)
	return wrapQuery(err, "unwatch task")
}

// Vote records an identity's vote (idempotent).
func (r *TaskRepo) Vote(ctx context.Context, tenantID, taskID, identityID string) error {
	_, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO task_votes (tenant_id, task_id, identity_id)
		VALUES ($1,$2,$3) ON CONFLICT (task_id, identity_id) DO NOTHING`,
		tenantID, taskID, identityID)
	return wrapQuery(err, "vote task")
}

// Unvote removes an identity's vote.
func (r *TaskRepo) Unvote(ctx context.Context, tenantID, taskID, identityID string) error {
	_, err := r.store.db(ctx).Exec(ctx,
		`DELETE FROM task_votes WHERE tenant_id=$1 AND task_id=$2 AND identity_id=$3`,
		tenantID, taskID, identityID)
	return wrapQuery(err, "unvote task")
}

// ListWatcherIDs returns the identities watching a card, oldest first. The
// notification engine uses it to fan task events out to watchers.
func (r *TaskRepo) ListWatcherIDs(ctx context.Context, tenantID, taskID string) ([]string, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT identity_id FROM task_watchers
		WHERE tenant_id=$1 AND task_id=$2 ORDER BY created_at ASC, identity_id ASC`,
		tenantID, taskID)
	if err != nil {
		return nil, wrapQuery(err, "list task watchers")
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var identityID string
		if err := rows.Scan(&identityID); err != nil {
			return nil, err
		}
		out = append(out, identityID)
	}
	return out, wrapQuery(rows.Err(), "list task watchers")
}

// Engagement reads one identity's watch/vote flags plus the aggregate counts.
func (r *TaskRepo) Engagement(ctx context.Context, tenantID, taskID, identityID string) (dtask.Engagement, error) {
	engagement := dtask.Engagement{WatcherIDs: []string{}}
	watchers, err := r.ListWatcherIDs(ctx, tenantID, taskID)
	if err != nil {
		return engagement, err
	}
	engagement.WatcherIDs = watchers
	for _, watcher := range watchers {
		if watcher == identityID {
			engagement.Watching = true
			break
		}
	}
	db := r.store.db(ctx)
	if err := db.QueryRow(ctx,
		`SELECT count(*) FROM task_votes WHERE tenant_id=$1 AND task_id=$2`,
		tenantID, taskID).Scan(&engagement.VoteCount); err != nil {
		return engagement, wrapQuery(err, "count task votes")
	}
	if err := db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM task_votes WHERE tenant_id=$1 AND task_id=$2 AND identity_id=$3)`,
		tenantID, taskID, identityID).Scan(&engagement.Voted); err != nil {
		return engagement, wrapQuery(err, "read task vote")
	}
	return engagement, nil
}
