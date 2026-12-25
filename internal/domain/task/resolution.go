package task

import "time"

// Resolution records why a card left active work on a terminal transition.
type Resolution string

const (
	ResolutionCompleted Resolution = "completed"
	ResolutionDuplicate Resolution = "duplicate"
	ResolutionWontDo    Resolution = "wont_do"
	ResolutionCancelled Resolution = "cancelled"
)

// Resolutions lists every accepted value in display order.
var Resolutions = []Resolution{
	ResolutionCompleted,
	ResolutionDuplicate,
	ResolutionWontDo,
	ResolutionCancelled,
}

// ValidResolution reports whether a value is a known resolution.
func ValidResolution(value string) bool {
	for _, resolution := range Resolutions {
		if string(resolution) == value {
			return true
		}
	}
	return false
}

// DefaultResolutionFor maps a terminal state category to the resolution used
// when the caller does not choose one explicitly.
func DefaultResolutionFor(category string) Resolution {
	switch category {
	case "cancelled":
		return ResolutionCancelled
	case "duplicate":
		return ResolutionDuplicate
	default:
		return ResolutionCompleted
	}
}

// Resolve records how and when the card was closed, and the original it
// duplicates when duplicateOf is not empty. Set it before saving the task.
func (t *Task) Resolve(resolution Resolution, duplicateOf string, at time.Time) {
	t.Resolution = string(resolution)
	t.ResolvedAt = &at
	if duplicateOf != "" {
		t.DuplicateOfTaskID = &duplicateOf
	}
}

// ClearResolution removes what Resolve recorded, for a card that leaves its
// closed state. A duplicate link made by a triage decision stays.
func (t *Task) ClearResolution() {
	if t.ResolvedAt != nil && t.TriageState != TriageDuplicate {
		t.DuplicateOfTaskID = nil
	}
	t.Resolution = ""
	t.ResolvedAt = nil
}
