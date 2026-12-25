package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	dnotification "github.com/kanbanos/platform/internal/domain/notification"
)

// openTaskDue selects the open cards t that are due in [$1, $2).
const openTaskDue = `t.due_date >= $1 AND t.due_date < $2
	AND t.archived_at IS NULL AND t.cancelled_at IS NULL
	AND NOT ` + closedTaskExpr

// ListDueReminders serves the worker's scan, which covers every tenant.
// Assignees are matched to identities of the card's own tenant. The id is an
// md5 of the kind, card, assignee and due date in UUIDv4 form; a reminder whose
// id is already in the inbox is left out. That check is a scalar subquery so
// that it looks up each id: as NOT EXISTS, PostgreSQL read the whole table.
func (r *NotificationRepo) ListDueReminders(ctx context.Context, kind string, from, until time.Time) ([]dnotification.DueReminder, error) {
	idPrefix := kind
	if kind == dnotification.EventDueApproaching {
		// Reminders already sent have this prefix; another would repeat them.
		idPrefix = "due-reminder"
	}
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT due.id::text, due.tenant_id::text, due.task_id::text, due.title, due.recipient_id::text
		FROM (
			SELECT overlay(overlay(
			           md5(concat_ws(':', $3::text, t.id, i.id, extract(epoch FROM t.due_date)))
			           PLACING '4' FROM 13) PLACING '8' FROM 17)::uuid AS id,
			       t.tenant_id, t.id AS task_id, t.title, i.id AS recipient_id, t.due_date
			FROM tasks t
			CROSS JOIN LATERAL (
				SELECT DISTINCT jsonb_array_elements_text(
					CASE WHEN jsonb_typeof(t.assignee_ids) = 'array' THEN t.assignee_ids ELSE '[]'::jsonb END) AS id
			) assignee
			JOIN identities i ON i.tenant_id = t.tenant_id AND i.id::text = assignee.id
			WHERE `+openTaskDue+`
		) due
		WHERE (SELECT n.id FROM notifications n WHERE n.id = due.id) IS NULL
		ORDER BY due.due_date, due.id`, from, until, idPrefix)
	if err != nil {
		return nil, wrapQuery(err, "list due reminders")
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dnotification.DueReminder])
	return out, wrapQuery(err, "due reminder rows")
}
