package task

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
