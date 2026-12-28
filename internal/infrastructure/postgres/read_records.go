package postgres

import (
	"context"
	"strings"

	"github.com/kanbanos/platform/internal/domain/policy"
)

// Records that only refer to a card, board or node: notifications, emails,
// runs, executions and events. Each condition is empty when the scope is
// everything, so that such a query stays what it was. What refers to a record
// that is gone is hidden, because hidden and missing records look the same.

// existsReadable is a condition on a card, board or node of the row's tenant
// that is given by a UUID expression.
func existsReadable(table, tenant, id, readable string) string {
	return `EXISTS (SELECT 1 FROM ` + table + ` r WHERE r.tenant_id=` + tenant + ` AND r.id=` + id + readable + `)`
}

// readableTaskRef limits rows with a nullable task_id: those about no card stay.
func readableTaskRef(scope policy.ReadScope, alias string, args *[]any) string {
	if scope.All {
		return ""
	}
	return ` AND (` + alias + `.task_id IS NULL OR ` +
		existsReadable("tasks", alias+".tenant_id", alias+".task_id", ReadableCards(scope, "r", args)) + `)`
}

// readableResource limits rows with a resource_type and a resource_id. A type
// that is not listed is left out: it may name a card, board or node.
func readableResource(scope policy.ReadScope, alias string, args *[]any) string {
	if scope.All {
		return ""
	}
	tenant, id := alias+".tenant_id", uuidOrNull(alias+".resource_id")
	return ` AND CASE ` + alias + `.resource_type
                WHEN 'task' THEN ` + existsReadable("tasks", tenant, id, ReadableCards(scope, "r", args)) + `
                WHEN 'board' THEN ` + existsReadable("board_definitions", tenant, id, ReadableBoards(scope, "r", args)) + `
                WHEN 'hierarchy_node' THEN ` + existsReadable("hierarchy_nodes", tenant, id, ReadableNodes(scope, "r", args)) + `
                ELSE ` + alias + `.resource_type IN ('', 'automation') END`
}

// eventRef joins to a row of domain_events or agent_event_deliveries, as ref,
// the task_id or board_id the event concerns, as text and empty for none.
func eventRef(alias string) string {
	return strings.ReplaceAll(`
                LEFT JOIN agent_executions e ON d.aggregate_type='agent_execution' AND e.tenant_id=d.tenant_id
                        AND e.id=`+uuidOrNull("d.aggregate_id")+`
                CROSS JOIN LATERAL (SELECT
                        CASE d.aggregate_type WHEN 'task' THEN d.aggregate_id
                             ELSE COALESCE(e.task_id::text, d.payload->>'task_id', '') END AS task_id,
                        CASE d.aggregate_type WHEN 'board' THEN d.aggregate_id
                             ELSE COALESCE(d.payload->>'board_id', '') END AS board_id) ref`, "d.", alias+".")
}

// readableDeliveries limits agent_event_deliveries d to events the scope covers.
func readableDeliveries(scope policy.ReadScope, args *[]any) string {
	if scope.All {
		return ""
	}
	return ` AND (SELECT CASE
                WHEN ref.task_id <> '' THEN ` + existsReadable("tasks", "d.tenant_id", uuidOrNull("ref.task_id"), ReadableCards(scope, "r", args)) + `
                WHEN ref.board_id <> '' THEN ` + existsReadable("board_definitions", "d.tenant_id", uuidOrNull("ref.board_id"), ReadableBoards(scope, "r", args)) + `
                WHEN d.aggregate_type='hierarchy_node' THEN ` + existsReadable("hierarchy_nodes", "d.tenant_id", uuidOrNull("d.aggregate_id"), ReadableNodes(scope, "r", args)) + `
                ELSE TRUE END FROM (SELECT 1) one` + eventRef("d") + `)`
}

// readableDeliveryCols is deliveryColsD without the ids of hidden cards in an
// agent's presence report.
func readableDeliveryCols(scope policy.ReadScope, args *[]any) string {
	if scope.All {
		return deliveryColsD
	}
	return strings.Replace(deliveryColsD, "d.payload", `CASE WHEN jsonb_typeof(d.payload->'task_ids')='array'
                THEN jsonb_set(d.payload, '{task_ids}', `+readableTaskIDs(scope, "d.payload->'task_ids'", "d.tenant_id", args)+`)
                ELSE d.payload END`, 1)
}

// readableTaskIDs keeps, in their order, the ids of readable cards in a JSON
// array of text.
func readableTaskIDs(scope policy.ReadScope, array, tenant string, args *[]any) string {
	if scope.All {
		return array
	}
	return `(SELECT COALESCE(jsonb_agg(listed.id ORDER BY listed.n), '[]')
                FROM jsonb_array_elements_text(` + array + `) WITH ORDINALITY listed(id, n)
                WHERE ` + existsReadable("tasks", tenant, uuidOrNull("listed.id"), ReadableCards(scope, "r", args)) + `)`
}

// ReadableResource reports whether the scope covers one record that a
// notification names.
func (r *NotificationRepo) ReadableResource(ctx context.Context, tenantID string, scope policy.ReadScope, resourceType, resourceID string) (bool, error) {
	args := []any{tenantID, resourceType, resourceID}
	var ok bool
	err := r.store.db(ctx).QueryRow(ctx, `SELECT EXISTS (
                SELECT 1 FROM (VALUES ($1::uuid, $2::text, $3::text)) n(tenant_id, resource_type, resource_id)
                WHERE TRUE`+readableResource(scope, "n", &args)+`)`, args...).Scan(&ok)
	return ok, wrapQuery(err, "check notification resource")
}
