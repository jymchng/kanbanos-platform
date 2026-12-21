package postgres

import (
	"context"

	dactivity "github.com/kanbanos/platform/internal/domain/activity"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// ActivityRepo implements application/activity.Repository. One UNION ALL
// query merges task events, comments, workflow transitions and presence
// heartbeats into a single chronological stream, scoped to a board.
type ActivityRepo struct {
	store *Store
}

func NewActivityRepo(store *Store) *ActivityRepo { return &ActivityRepo{store: store} }

// boardFeedCTE takes $1 = tenant id and $2 = board id.
const boardFeedCTE = `
WITH feed AS (
        SELECT de.id::text AS id, 'task_event'::text AS kind, de.type AS action,
               de.aggregate_id AS task_id, COALESCE(t.title,'') AS task_title,
               de.actor_id, de.actor_type, ''::text AS actor_name,
               de.type AS summary, de.payload, de.occurred_at
        FROM domain_events de
        LEFT JOIN tasks t ON t.id::text = de.aggregate_id AND t.tenant_id = de.tenant_id
        WHERE de.tenant_id=$1 AND de.aggregate_type='task' AND t.board_id=$2
          AND de.type NOT IN ('comment.created','comment.resolved','comment.unresolved','task.transitioned')

        UNION ALL
        SELECT c.id::text || ':created', 'comment', 'comment.created', c.task_id::text, t.title,
               c.author_id, c.author_type, '',
               left(c.body, 280),
               jsonb_build_object('comment_id', c.id, 'parent_id', c.parent_id, 'internal', c.internal),
               c.created_at
        FROM task_comments c JOIN tasks t ON t.id=c.task_id AND t.tenant_id=c.tenant_id
        WHERE c.tenant_id=$1 AND t.board_id=$2

        UNION ALL
        SELECT c.id::text || ':resolved', 'comment', 'comment.resolved', c.task_id::text, t.title,
               c.resolved_by, 'human', '',
               'resolved: ' || COALESCE(NULLIF(c.resolution_note,''), left(c.body,120)),
               jsonb_build_object('comment_id', c.id, 'resolution_note', c.resolution_note),
               c.resolved_at
        FROM task_comments c JOIN tasks t ON t.id=c.task_id AND t.tenant_id=c.tenant_id
        WHERE c.tenant_id=$1 AND t.board_id=$2 AND c.resolved_at IS NOT NULL

        UNION ALL
        SELECT h.id::text, 'transition', 'task.transitioned', h.task_id::text, t.title,
               h.actor_id, h.actor_type, '',
               h.from_state || ' -> ' || h.to_state,
               jsonb_build_object('from_state', h.from_state, 'to_state', h.to_state,
                                  'transition_key', h.transition_key, 'note', h.note),
               h.at
        FROM workflow_transition_history h JOIN tasks t ON t.id=h.task_id AND t.tenant_id=h.tenant_id
        WHERE h.tenant_id=$1 AND t.board_id=$2

        UNION ALL
        SELECT pe.id::text, 'presence', 'agent.presence', '', '',
               pe.agent_id::text, 'agent', COALESCE(i.display_name, i.username, ''),
               pe.status || ' (' || pe.active_task_count::text || ' active)',
               jsonb_build_object('status', pe.status, 'active_task_count', pe.active_task_count,
                                  'task_ids', pe.task_ids),
               pe.at
        FROM agent_presence_events pe
        LEFT JOIN identities i ON i.id=pe.agent_id AND i.tenant_id=pe.tenant_id
        WHERE pe.tenant_id=$1 AND pe.board_ids ? $2
)`

func (r *ActivityRepo) BoardFeed(ctx context.Context, tenantID, boardID string, page pagination.PageRequest) ([]dactivity.Entry, int64, error) {
	db := r.store.db(ctx)
	var total int64
	if err := db.QueryRow(ctx, boardFeedCTE+` SELECT count(*) FROM feed`, tenantID, boardID).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count board activity")
	}
	rows, err := db.Query(ctx, boardFeedCTE+`
                SELECT id, kind, action, task_id, task_title, actor_id, actor_type, actor_name,
                       summary, payload, occurred_at
                FROM feed ORDER BY occurred_at DESC, id DESC LIMIT $3 OFFSET $4`,
		tenantID, boardID, page.Limit, page.Offset)
	if err != nil {
		return nil, 0, wrapQuery(err, "list board activity")
	}
	defer rows.Close()
	out := []dactivity.Entry{}
	for rows.Next() {
		var e dactivity.Entry
		var payload []byte
		if err := rows.Scan(&e.ID, &e.Kind, &e.Action, &e.TaskID, &e.TaskTitle, &e.ActorID,
			&e.ActorType, &e.ActorName, &e.Summary, &payload, &e.OccurredAt); err != nil {
			return nil, 0, wrapQuery(err, "board activity row")
		}
		e.Payload = rawOrNull(payload)
		out = append(out, e)
	}
	return out, total, rows.Err()
}
