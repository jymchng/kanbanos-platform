package policy

import (
	"fmt"
	"strings"
)

// PendingReadPaths are the ways to read cards, boards and nodes that do not
// apply ReadScope yet. While the list has entries, no tenant can limit reading:
// a process refuses to start when one does. Remove an entry in the change that
// covers it; TestReadPaths fails when an entry here is covered already, and
// when a path that is not here shows something outside the caller's scope.
var PendingReadPaths = []string{
	// Cards.
	"GET /tasks", "GET /tasks/{id}", "GET /tasks/{id}/attachments", "GET /attachments/{id}/content",
	"GET /tasks/{id}/comments", "GET /tasks/{id}/engagement", "GET /tasks/{id}/handoffs", "GET /tasks/{id}/history",
	"GET /tasks/{id}/reactions", "GET /tasks/{id}/relationships", "GET /tasks/{id}/reviews", "GET /tasks/{id}/timeline",
	"GET /tasks/{id}/transitions", "GET /tasks/{id}/versions", "GET /tasks/{id}/worklogs", "GET /agent/tasks",
	"GET /agent/tasks/filed", "GET /agent/tasks/{id}/transitions", "GET /search", "GET /triage", "GET /review-queue",
	"GET /tags/for-target",
	"tool list_my_tasks", "tool list_available_tasks", "tool search_tasks", "tool get_task", "tool get_available_transitions",
	"tool list_task_comments", "tool list_task_relationships", "tool search_everything", "tool list_reviews",
	"tool get_review_queue", "tool list_handoffs", "tool list_filed_cards",
	"resource platform://tasks/{task_id}", "resource platform://tasks/{task_id}/activity",
	// Boards, nodes and what sums them up.
	"GET /boards", "GET /boards/{id}", "GET /boards/{id}/activity", "GET /boards/{id}/cycles", "GET /boards/{id}/export",
	"GET /boards/{id}/snapshot", "GET /boards/{id}/velocity", "GET /cycles/{id}/burndown", "GET /cycles/{id}/tasks",
	"GET /hierarchy-nodes/{id}", "GET /hierarchy-nodes/{id}/ancestors", "GET /hierarchy-nodes/{id}/children",
	"GET /hierarchy-nodes/{id}/descendants", "GET /hierarchy-nodes/{id}/relationships", "GET /hierarchy/search",
	"GET /activity",
	// They name the boards and nodes of rules and roles.
	"GET /automations", "GET /automations/{id}", "GET /memberships",
	"GET /card-templates", "GET /card-templates/{id}", "GET /views",
	"tool list_boards", "tool get_board", "tool list_hierarchy_children", "tool get_hierarchy_ancestors",
	"tool get_hierarchy_descendants", "tool get_hierarchy_node", "tool search_hierarchy",
	"resource platform://hierarchy/{node_id}", "resource platform://boards/{board_id}",
	// Messages about cards.
	"GET /inbox", "GET /inbox/counts", "GET /inbox/groups", "GET /notifications", "GET /agent/events", "GET /agent/executions",
	"GET /agent/presence", "GET /automations/{id}/runs", "GET /automations/{id}/runs/{runId}",
	"GET /email/deliveries", "GET /email/deliveries/{id}",
	// Subscriptions count the pending events of cards.
	"GET /agent/subscriptions", "GET /agent/subscriptions/{id}", "tool list_agent_subscriptions", "tool get_agent_subscription",
	"tool list_agent_presence",
	"tool list_inbox", "tool get_inbox_counts", "tool list_agent_events",
	"GET /ws", "GET /inbox/stream", "GET /agent/events/stream",
	"worker: email", "worker: digests", "worker: agent push",
	// A refused change of a card outside the scope still answers 403, not 404.
	"refused changes",
}

// CheckReadPaths fails when tenants limit reading before every path applies it.
func CheckReadPaths(tenants []string) error {
	if len(tenants) == 0 || len(PendingReadPaths) == 0 {
		return nil
	}
	return fmt.Errorf("tenants.limit_reading is on for %s, but %d read paths do not apply it yet, so cards would be shown to people who may not see them; "+
		"set limit_reading to false for these tenants", strings.Join(tenants, ", "), len(PendingReadPaths))
}
