package errors

import (
	"encoding/json"
	"time"
)

// FieldDiff holds, by field name, the submitted values that differ from the
// stored ones, so that the client can show what its save would replace.
type FieldDiff map[string]FieldChange

// FieldChange is one differing field.
type FieldChange struct {
	Submitted any `json:"submitted"`
	Current   any `json:"current"`
}

// Add records the field if the two values differ as JSON. A missing list or
// object equals an empty one.
func (d FieldDiff) Add(name string, submitted, current any) {
	if normalJSON(submitted) != normalJSON(current) {
		d[name] = FieldChange{Submitted: submitted, Current: current}
	}
}

func normalJSON(v any) string {
	b, _ := json.Marshal(v)
	switch s := string(b); s {
	case "[]", "{}":
		return "null"
	default:
		return s
	}
}

// VersionConflict refuses a save that was based on an old version of a record.
func VersionConflict(what string, expected, current int, changedAt time.Time, diff FieldDiff) *AppError {
	return ConcurrencyConflict("%s was modified concurrently (expected version %d, current version %d)", what, expected, current).
		WithDetails(map[string]any{
			"expected_version": expected,
			"current_version":  current,
			"timestamp":        changedAt,
			"field_diff":       diff,
		})
}
