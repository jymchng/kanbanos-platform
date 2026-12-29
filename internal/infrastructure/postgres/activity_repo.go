package postgres

import (
	"context"

	dactivity "github.com/kanbanos/platform/internal/domain/activity"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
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
	// Per card, so that no plan can walk the tenant's whole history by time.
	feedEachCard   = `unnest((SELECT ids FROM board_cards)::uuid[]) card CROSS JOIN LATERAL (`
	feedRowsOfCard = `
                WHERE tenant_id=$1::uuid AND task_id = card`
	// The same rows above the quick floor, found by time instead of by card.
	feedRowsSinceQuick = `
                WHERE tenant_id=$1::uuid
                  AND EXISTS (SELECT 1 FROM tasks t WHERE t.id=task_id AND t.tenant_id=$1::uuid AND t.board_id=$2::uuid)`
	// The rows are the board's already; only their card's title is missing.
	feedTaskOfRow = `
        WHERE t.tenant_id=$1::uuid`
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

// feedFloor finds a time below which no entry can be on the page: once
// $3 = offset + limit task events are at least that new, the $3 newest entries
// of the merged feed are too. Every source then reads only its rows from that
// time on, instead of the newest rows of every card the board ever had. The
// steps, in the order they are tried:
//
//   - recent holds the board's cards among the tenant's newest 2,000 task
//     events, a fixed amount of work. quick is the floor when that window holds
//     enough of them. It must be newer than the window's oldest row, which may
//     share its time with events the window cut off.
//   - Otherwise latest probes each card of the board for its newest event, and
//     the $3-th newest of those is the floor. Its cost follows the board, never
//     the tenant.
//   - A board with fewer than $3 cards with events has no floor and reads
//     everything.
//
// event_cards are the cards with a task event on or above the floor, so the
// event branch visits those alone. The comment and transition branches read the
// tenant's rows since the quick floor and keep the board's. Without a quick
// floor that could be the whole history, so they look up all board_cards then.
const feedFloor = `
newest_events AS MATERIALIZED (
        SELECT aggregate_id, occurred_at FROM domain_events
        WHERE tenant_id=$1::uuid AND aggregate_type='task'
          AND type NOT IN ('comment.created','comment.resolved','comment.unresolved','task.transitioned')
        ORDER BY occurred_at DESC LIMIT 2000
), recent AS MATERIALIZED (
        SELECT t.id, n.occurred_at FROM newest_events n JOIN tasks t ON t.id::text=n.aggregate_id` + feedBoardTasks + `
          AND n.occurred_at > (SELECT min(occurred_at) FROM newest_events)
), quick AS MATERIALIZED (
        SELECT (SELECT occurred_at FROM recent ORDER BY occurred_at DESC OFFSET $3::bigint - 1 LIMIT 1) AS at
), board_cards AS MATERIALIZED (
        SELECT ARRAY(SELECT t.id FROM tasks t` + feedBoardTasks + `
          AND (SELECT at FROM quick) IS NULL) AS ids
), latest AS MATERIALIZED (
        SELECT t.id, e.occurred_at FROM tasks t CROSS JOIN LATERAL (
                SELECT occurred_at FROM domain_events` + feedEventsOfTask + `
                ORDER BY occurred_at DESC LIMIT 1) e` + feedBoardTasks + `
          AND (SELECT at FROM quick) IS NULL
), page_floor AS MATERIALIZED (
        SELECT COALESCE(
                (SELECT at FROM quick),
                (SELECT occurred_at FROM latest ORDER BY occurred_at DESC OFFSET $3::bigint - 1 LIMIT 1),
                '-infinity') AS at
), event_cards AS MATERIALIZED (
        SELECT ARRAY(
                SELECT id::text FROM recent WHERE occurred_at >= (SELECT at FROM quick)
                UNION
                SELECT id::text FROM latest WHERE occurred_at >= (SELECT at FROM page_floor)) AS ids
)`

// feedTop ends each branch. A page needs at most its $3 = offset + limit
// newest rows from any one source; the inner limits must order rows the same way
// as the outer query.
const feedTop = `
        ORDER BY occurred_at DESC, id DESC LIMIT $3)`

// boardFeedPage takes the condition that limits the cards an agent is said to
// be busy with, which can be on other boards.
func boardFeedPage(readable string) string {
	presenceTasks := `pe.task_ids`
	if readable != "" {
		presenceTasks = `(SELECT COALESCE(jsonb_agg(b.id), '[]') FROM jsonb_array_elements_text(pe.task_ids) b(id)
                WHERE EXISTS (SELECT 1 FROM tasks r WHERE r.tenant_id=pe.tenant_id AND r.id::text=b.id` + readable + `))`
	}
	return `
WITH ` + feedFloor + `, feed AS (
        (SELECT de.id::text AS id, 'task_event'::text AS kind, de.type AS action,
               t.id::text AS task_id, t.title AS task_title,
               de.actor_id AS actor_id, de.actor_type AS actor_type, ''::text AS actor_name,
               de.type AS summary, de.payload AS payload, de.occurred_at AS occurred_at
        FROM tasks t JOIN (
                SELECT * FROM domain_events
                WHERE tenant_id=$1::uuid AND aggregate_id = ANY((SELECT ids FROM event_cards)::text[]) AND aggregate_type='task'
                  AND type NOT IN ('comment.created','comment.resolved','comment.unresolved','task.transitioned')
                  AND occurred_at >= (SELECT at FROM page_floor)
                ORDER BY domain_events.occurred_at DESC, domain_events.id::text DESC LIMIT $3) de ON t.id=de.aggregate_id::uuid` +
		feedTaskOfRow + feedTop + `
        UNION ALL
        (SELECT c.id::text || ':created' AS id, 'comment', 'comment.created', t.id::text AS task_id, t.title,
               c.author_id, c.author_type, COALESCE(c.automation_name, ''),
               left(c.body, 280),
               jsonb_build_object('comment_id', c.id, 'parent_id', c.parent_id, 'internal', c.internal),
               c.created_at AS occurred_at
        FROM tasks t JOIN (
                (SELECT r.* FROM ` + feedEachCard + `
                SELECT * FROM task_comments` + feedRowsOfCard + `
                  AND created_at >= (SELECT at FROM page_floor)
                ORDER BY task_comments.created_at DESC, task_comments.id::text DESC LIMIT $3) r
                ORDER BY r.created_at DESC, r.id::text DESC LIMIT $3)
                UNION ALL
                (SELECT * FROM task_comments` + feedRowsSinceQuick + `
                  AND created_at >= (SELECT at FROM quick)
                ORDER BY task_comments.created_at DESC, task_comments.id::text DESC LIMIT $3)) c ON t.id=c.task_id` +
		feedTaskOfRow + feedTop + `
        UNION ALL
        (SELECT c.id::text || ':resolved' AS id, 'comment', 'comment.resolved', t.id::text AS task_id, t.title,
               c.resolved_by, 'human', '',
               'resolved: ' || COALESCE(NULLIF(c.resolution_note,''), left(c.body,120)),
               jsonb_build_object('comment_id', c.id, 'resolution_note', c.resolution_note),
               c.resolved_at AS occurred_at
        FROM tasks t JOIN (
                (SELECT r.* FROM ` + feedEachCard + `
                SELECT * FROM task_comments` + feedRowsOfCard + `
                  AND resolved_at >= (SELECT at FROM page_floor)
                ORDER BY task_comments.resolved_at DESC, task_comments.id::text DESC LIMIT $3) r
                ORDER BY r.resolved_at DESC, r.id::text DESC LIMIT $3)
                UNION ALL
                (SELECT * FROM task_comments` + feedRowsSinceQuick + `
                  AND resolved_at >= (SELECT at FROM quick)
                ORDER BY task_comments.resolved_at DESC, task_comments.id::text DESC LIMIT $3)) c ON t.id=c.task_id` +
		feedTaskOfRow + feedTop + `
        UNION ALL
        (SELECT h.id::text AS id, 'transition', 'task.transitioned', t.id::text AS task_id, t.title,
               h.actor_id, h.actor_type, '',
               h.from_state || ' -> ' || h.to_state,
               jsonb_build_object('from_state', h.from_state, 'to_state', h.to_state,
                                  'transition_key', h.transition_key, 'note', h.note),
               h.at AS occurred_at
        FROM tasks t JOIN (
                (SELECT r.* FROM ` + feedEachCard + `
                SELECT * FROM workflow_transition_history w` + feedRowsOfCard + `
                  AND w.at >= (SELECT at FROM page_floor)
                ORDER BY w.at DESC, w.id::text DESC LIMIT $3) r
                ORDER BY r.at DESC, r.id::text DESC LIMIT $3)
                UNION ALL
                (SELECT * FROM workflow_transition_history w` + feedRowsSinceQuick + `
                  AND w.at >= (SELECT at FROM quick)
                ORDER BY w.at DESC, w.id::text DESC LIMIT $3)) h ON t.id=h.task_id` +
		feedTaskOfRow + feedTop + `
        UNION ALL
        (SELECT pe.id::text AS id, 'presence', 'agent.presence', '', '',
               pe.agent_id::text, 'agent', COALESCE(i.display_name, i.username, ''),
               pe.status || ' (' || pe.active_task_count::text || ' active)',
               jsonb_build_object('status', pe.status, 'active_task_count', pe.active_task_count,
                                  'task_ids', ` + presenceTasks + `),
               pe.at AS occurred_at` +
		feedPresence + `
          AND pe.at >= (SELECT at FROM page_floor)` + feedTop + `
)
SELECT id, kind, action, task_id, task_title, actor_id, actor_type, actor_name,
       summary, payload, occurred_at
FROM feed ORDER BY occurred_at DESC, id DESC LIMIT $4 OFFSET $5`
}

// BoardFeed returns one page of the merged feed. skipCount trades the exact
// COUNT(*) for a lower-bound total: the page itself proves offset+len rows
// exist, and a full page proves there may be one more, which keeps offset
// pagination moving. A short page is the end, so its total is exact.
func (r *ActivityRepo) BoardFeed(ctx context.Context, tenantID, boardID string, scope dpolicy.ReadScope, page pagination.PageRequest, skipCount bool) ([]dactivity.Entry, int64, error) {
	db := r.store.db(ctx)
	var total int64
	if !skipCount {
		if err := db.QueryRow(ctx, boardFeedCount, tenantID, boardID).Scan(&total); err != nil {
			return nil, 0, wrapQuery(err, "count board activity")
		}
	}
	args := []any{tenantID, boardID, page.Offset + page.Limit, page.Limit, page.Offset}
	readable := ReadableCards(scope, "r", &args)
	rows, err := db.Query(ctx, boardFeedPage(readable), args...)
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
		return nil, 0, wrapQuery(err, "list activity")
	}
	if skipCount {
		total = int64(page.Offset + len(out))
		if len(out) == page.Limit {
			total++ // a full page cannot prove the feed ends here
		}
	}
	return out, total, nil
}
