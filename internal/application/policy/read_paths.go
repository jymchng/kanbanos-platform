package policy

import (
	"fmt"
	"slices"
	"strings"
)

// PendingReadPaths are the ways to read cards, boards and nodes that do not
// apply ReadScope yet. While the list has entries, no tenant can limit reading:
// a process refuses to start when one does. Remove an entry in the change that
// covers it; TestReadPaths fails when an entry here is covered already, and
// when a path that is not here shows something outside the caller's scope.
var PendingReadPaths = slices.Concat(pendingMessages)

// Messages about cards.
var pendingMessages = []string{
	"GET /inbox", "GET /inbox/counts", "GET /inbox/groups", "GET /notifications", "GET /agent/events", "GET /agent/executions",
	"GET /agent/presence", "GET /automations/{id}/runs", "GET /automations/{id}/runs/{runId}",
	"GET /email/deliveries", "GET /email/deliveries/{id}",
	// Subscriptions count the pending events of cards.
	"GET /agent/subscriptions", "GET /agent/subscriptions/{id}", "tool list_agent_subscriptions", "tool get_agent_subscription",
	"tool list_agent_presence",
	"tool list_inbox", "tool get_inbox_counts", "tool list_agent_events",
	"GET /ws", "GET /inbox/stream", "GET /agent/events/stream",
	"worker: email", "worker: digests", "worker: agent push",
}

// CheckReadPaths fails when tenants limit reading before every path applies it.
func CheckReadPaths(tenants []string) error {
	if len(tenants) == 0 || len(PendingReadPaths) == 0 {
		return nil
	}
	return fmt.Errorf("tenants.limit_reading is on for %s, but %d read paths do not apply it yet, so cards would be shown to people who may not see them; "+
		"set limit_reading to false for these tenants", strings.Join(tenants, ", "), len(PendingReadPaths))
}
