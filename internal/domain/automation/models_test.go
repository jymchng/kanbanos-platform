package automation

import (
	"testing"
	"time"
)

func TestAlertStateMutedHonorsExpiry(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)
	past := now.Add(-time.Minute)

	if !(AlertState{MutedUntil: &future}).Muted(now) {
		t.Error("a future snooze must mute")
	}
	if (AlertState{MutedUntil: &past}).Muted(now) {
		t.Error("an expired snooze must not mute")
	}
	if (AlertState{MutedUntil: &now}).Muted(now) {
		t.Error("a snooze ending exactly now must not mute")
	}
	if (AlertState{}).Muted(now) {
		t.Error("no snooze must not mute")
	}
}
