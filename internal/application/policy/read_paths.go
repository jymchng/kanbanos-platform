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

// Messages about cards: all of them apply it.
var pendingMessages []string

// CheckReadPaths fails when tenants limit reading before every path applies it.
func CheckReadPaths(tenants []string) error {
	if len(tenants) == 0 || len(PendingReadPaths) == 0 {
		return nil
	}
	return fmt.Errorf("tenants.limit_reading is on for %s, but %d read paths do not apply it yet, so cards would be shown to people who may not see them; "+
		"set limit_reading to false for these tenants", strings.Join(tenants, ", "), len(PendingReadPaths))
}
