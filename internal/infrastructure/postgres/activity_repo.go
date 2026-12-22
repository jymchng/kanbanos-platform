package postgres

import (
	"context"

	dactivity "github.com/kanbanos/platform/internal/domain/activity"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// ActivityRepo implements application/activity.Repository. One UNION ALL
// query merges the newest task events, comments, workflow transitions and
// presence heartbeats into a chronological stream, scoped to a board.
type ActivityRepo struct {
	store *Store
}

func NewActivityRepo(store *Store) *ActivityRepo { return &ActivityRepo{store: store} }

// $1 = tenant id and $2 = board id throughout. $2 is cast at every use because
// presence events compare it as text and everything else as a uuid.
const (
	feedBoardTasks = `
        WHERE t.tenant_id=$1::uuid AND t.board_id=$2::uuid`
	// aggregate_id is text, so the task id is cast: that keeps
	// domain_events_aggregate_idx usable from the board's tasks.
	feedEventsOfTask = `
                WHERE tenant_id=t.tenant_id AND aggregate_id=t.id::text AND aggregate_type='task'
                  AND type NOT IN ('comment.created','comment.resolved','comment.unresolved','task.transitioned')`
	feedRowsOfTask = `
                WHERE tenant_id=t.tenant_id AND task_id=t.id`
	feedPresence = `
        FROM agent_presence_events pe
        LEFT JOIN identities i ON i.id=pe.agent_id AND i.tenant_id=pe.tenant_id
        WHERE pe.tenant_id=$1::uuid AND pe.board_ids ? ($2::uuid)::text`
)

const boardFeedCount = `
SELECT (SELECT COALESCE(sum(e.n + c.n + h.n), 0) FROM tasks t
        CROSS JOIN LATERAL (SELECT count(*) AS n FROM domain_events` + feedEventsOfTask + `) e
        CROSS JOIN LATERAL (SELECT count(*) + count(resolved_at) AS n FROM task_comments` + feedRowsOfTask + `) c
        CROSS JOIN LATERAL (SELECT count(*) AS n FROM workflow_transition_history` + feedRowsOfTask + `) h` +
	feedBoardTasks + `)::bigint
     + (SELECT count(*)` + feedPresence + `)`

// feedTop ends each branch. A page needs at most its $3 = offset + limit
// newest rows from any one source, and from any one task within it (the inner
// limits); all of them must order rows the same way as the outer query.
const feedTop = `
        ORDER BY occurred_at DESC, id DESC LIMIT $3)`

const boardFeedPage = `
WITH feed AS (
        (SELECT de.id::text AS id, 'task_event'::text AS kind, de.type AS action,
               t.id::text AS task_id, t.title AS task_title,
               de.actor_id AS actor_id, de.actor_type AS actor_type, ''::text AS actor_name,
               de.type AS summary, de.payload AS payload, de.occurred_at AS occurred_at
        FROM tasks t CROSS JOIN LATERAL (
                SELECT * FROM domain_events` + feedEventsOfTask + `
                ORDER BY domain_events.occurred_at DESC, domain_events.id::text DESC LIMIT $3) de` +
	feedBoardTasks + feedTop + `
        UNION ALL
        (SELECT c.id::text || ':created' AS id, 'comment', 'comment.created', t.id::text AS task_id, t.title,
               c.author_id, c.author_type, '',
               left(c.body, 280),
               jsonb_build_object('comment_id', c.id, 'parent_id', c.parent_id, 'internal', c.internal),
               c.created_at AS occurred_at
        FROM tasks t CROSS JOIN LATERAL (
                SELECT * FROM task_comments` + feedRowsOfTask + `
                ORDER BY task_comments.created_at DESC, task_comments.id::text DESC LIMIT $3) c` +
	feedBoardTasks + feedTop + `
        UNION ALL
        (SELECT c.id::text || ':resolved' AS id, 'comment', 'comment.resolved', t.id::text AS task_id, t.title,
               c.resolved_by, 'human', '',
               'resolved: ' || COALESCE(NULLIF(c.resolution_note,''), left(c.body,120)),
               jsonb_build_object('comment_id', c.id, 'resolution_note', c.resolution_note),
               c.resolved_at AS occurred_at
        FROM tasks t CROSS JOIN LATERAL (
                SELECT * FROM task_comments` + feedRowsOfTask + ` AND resolved_at IS NOT NULL
                ORDER BY task_comments.resolved_at DESC, task_comments.id::text DESC LIMIT $3) c` +
	feedBoardTasks + feedTop + `
        UNION ALL
        (SELECT h.id::text AS id, 'transition', 'task.transitioned', t.id::text AS task_id, t.title,
               h.actor_id, h.actor_type, '',
               h.from_state || ' -> ' || h.to_state,
               jsonb_build_object('from_state', h.from_state, 'to_state', h.to_state,
                                  'transition_key', h.transition_key, 'note', h.note),
               h.at AS occurred_at
        FROM tasks t CROSS JOIN LATERAL (
                SELECT * FROM workflow_transition_history w` + feedRowsOfTask + `
                ORDER BY w.at DESC, w.id::text DESC LIMIT $3) h` +
	feedBoardTasks + feedTop + `
        UNION ALL
        (SELECT pe.id::text AS id, 'presence', 'agent.presence', '', '',
               pe.agent_id::text, 'agent', COALESCE(i.display_name, i.username, ''),
               pe.status || ' (' || pe.active_task_count::text || ' active)',
               jsonb_build_object('status', pe.status, 'active_task_count', pe.active_task_count,
                                  'task_ids', pe.task_ids),
               pe.at AS occurred_at` +
	feedPresence + feedTop + `
)
SELECT id, kind, action, task_id, task_title, actor_id, actor_type, actor_name,
       summary, payload, occurred_at
FROM feed ORDER BY occurred_at DESC, id DESC LIMIT $4 OFFSET $5`

// BoardFeed returns one page of the merged feed. skipCount trades the exact
// COUNT(*) for a lower-bound total: the page itself proves offset+len rows
// exist, and a full page proves there may be one more, which keeps offset
// pagination moving. A short page is the end, so its total is exact.
func (r *ActivityRepo) BoardFeed(ctx context.Context, tenantID, boardID string, page pagination.PageRequest, skipCount bool) ([]dactivity.Entry, int64, error) {
	db := r.store.db(ctx)
	var total int64
	if !skipCount {
		if err := db.QueryRow(ctx, boardFeedCount, tenantID, boardID).Scan(&total); err != nil {
			return nil, 0, wrapQuery(err, "count board activity")
		}
	}
	rows, err := db.Query(ctx, boardFeedPage,
		tenantID, boardID, page.Offset+page.Limit, page.Limit, page.Offset)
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
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if skipCount {
		total = int64(page.Offset + len(out))
		if len(out) == page.Limit {
			total++ // a full page cannot prove the feed ends here
		}
	}
	return out, total, nil
}
