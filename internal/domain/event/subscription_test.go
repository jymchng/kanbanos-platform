package event_test

import (
	"encoding/json"
	"testing"
	"time"

	devent "github.com/kanbanos/platform/internal/domain/event"
)

func TestMatchesEventType(t *testing.T) {
	cases := []struct {
		name   string
		filter []string
		typ    string
		want   bool
	}{
		{"empty filter matches all", nil, "task.created", true},
		{"exact match", []string{"task.created"}, "task.created", true},
		{"exact mismatch", []string{"task.created"}, "task.updated", false},
		{"prefix wildcard", []string{"task.*"}, "task.transitioned", true},
		{"prefix wildcard mismatch", []string{"task.*"}, "board.created", false},
		{"global wildcard", []string{"*"}, "anything.happened", true},
		{"one of several", []string{"board.created", "agent.presence"}, "agent.presence", true},
		{"blank entries ignored", []string{" ", ""}, "task.created", false},
		{"board activity alias covers task work", []string{"board.activity"}, "task.created", true},
		{"board activity alias covers comments", []string{"board.activity"}, "comment.created", true},
		{"board activity alias covers presence", []string{"board.activity"}, "agent.presence", true},
		{"board activity alias excludes automations", []string{"board.activity"}, "automation.executed", false},
		{"reviewed alias", []string{"task.reviewed"}, "task.review.verdict", true},
		{"commented alias", []string{"task.commented"}, "comment.created", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := devent.MatchesEventType(tc.filter, tc.typ); got != tc.want {
				t.Fatalf("MatchesEventType(%v, %q) = %v, want %v", tc.filter, tc.typ, got, tc.want)
			}
		})
	}
}

func baseSubscription() devent.Subscription {
	return devent.Subscription{
		ID: "s1", TenantID: "t1", IdentityID: "i1",
		EventTypes: []string{"task.*"},
		Status:     devent.SubscriptionActive,
	}
}

func taskEvent(t *testing.T, aggregateID string, payload map[string]any) devent.Event {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return devent.Event{
		ID: "e1", TenantID: "t1", Type: "task.created",
		AggregateType: "task", AggregateID: aggregateID, Payload: raw,
	}
}

func TestSubscriptionMatches(t *testing.T) {
	now := time.Now().UTC()
	evt := taskEvent(t, "task-1", nil)

	if !baseSubscription().Matches(evt, "", now) {
		t.Fatal("active subscription with a matching type should match")
	}

	other := evt
	other.TenantID = "t2"
	if baseSubscription().Matches(other, "", now) {
		t.Fatal("events from another tenant must not match")
	}

	paused := baseSubscription()
	paused.Status = devent.SubscriptionPaused
	if paused.Matches(evt, "", now) {
		t.Fatal("paused subscriptions must not match")
	}

	expired := baseSubscription()
	past := now.Add(-time.Minute)
	expired.ExpiresAt = &past
	if expired.Matches(evt, "", now) {
		t.Fatal("expired subscriptions must not match")
	}

	nonMatchingType := baseSubscription()
	nonMatchingType.EventTypes = []string{"board.created"}
	if nonMatchingType.Matches(evt, "", now) {
		t.Fatal("event type filter must exclude non-matching events")
	}
}

func TestSubscriptionFilters(t *testing.T) {
	now := time.Now().UTC()
	sub := baseSubscription()

	taskID := "task-1"
	sub.TaskID = &taskID
	if !sub.Matches(taskEvent(t, "task-1", nil), "", now) {
		t.Fatal("task filter should match the task aggregate")
	}
	if sub.Matches(taskEvent(t, "task-2", nil), "", now) {
		t.Fatal("task filter should reject another task")
	}
	if !sub.Matches(taskEvent(t, "comment-1", map[string]any{"task_id": "task-1"}), "", now) {
		t.Fatal("task filter should match a payload task_id")
	}

	boardID := "board-1"
	boardSub := baseSubscription()
	boardSub.EventTypes = []string{"task.*", "board.*"}
	boardSub.BoardID = &boardID
	if !boardSub.Matches(taskEvent(t, "task-1", nil), "board-1", now) {
		t.Fatal("board filter should match the resolved board of a task event")
	}
	if boardSub.Matches(taskEvent(t, "task-1", nil), "board-2", now) {
		t.Fatal("board filter should reject a task on another board")
	}
	boardEvent := devent.Event{ID: "e2", TenantID: "t1", Type: "board.created", AggregateType: "board", AggregateID: "board-1"}
	if !boardSub.Matches(boardEvent, "", now) {
		t.Fatal("board filter should match a board aggregate event")
	}
	if !boardSub.Matches(taskEvent(t, "task-1", map[string]any{"board_id": "board-1"}), "", now) {
		t.Fatal("board filter should match a payload board_id")
	}
}

func TestSubscriptionActive(t *testing.T) {
	now := time.Now().UTC()
	sub := baseSubscription()
	if !sub.Active(now) {
		t.Fatal("new subscription should be active")
	}
	future := now.Add(time.Hour)
	sub.ExpiresAt = &future
	if !sub.Active(now) {
		t.Fatal("subscription before expiry should be active")
	}
	sub.ExpiresAt = &now
	if sub.Active(now) {
		t.Fatal("subscription at its expiry instant should be expired")
	}
	if devent.SubscriptionStatus("bogus").Valid() {
		t.Fatal("unknown status must be invalid")
	}
}
