package task

import "time"

const (
	// dueSoonWindow is how long before its due date a card counts as due soon.
	dueSoonWindow = 24 * time.Hour
	// overdueLookBack is how long after its due date a card is still announced
	// and acted on. It keeps an upgrade, a new rule or a long worker outage
	// from working through every card that was ever overdue.
	overdueLookBack = 24 * time.Hour
)

// DueSoon returns the due dates [from, until) that are approaching at now.
func DueSoon(now time.Time) (from, until time.Time) { return now, now.Add(dueSoonWindow) }

// NewlyOverdue returns the due dates [from, until) that have recently passed
// at now.
func NewlyOverdue(now time.Time) (from, until time.Time) { return now.Add(-overdueLookBack), now }
