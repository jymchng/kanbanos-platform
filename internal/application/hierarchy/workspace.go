package hierarchy

import (
	"strings"

	dhierarchy "github.com/kanbanos/platform/internal/domain/hierarchy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// requireParentWorkspace rejects a parent outside the node's workspace. Paths,
// inherited roles and board lists all follow the parent.
func requireParentWorkspace(parent *dhierarchy.Node, workspaceID string) error {
	if !strings.EqualFold(parent.WorkspaceID, workspaceID) {
		return apperrors.Validation("the parent node belongs to another workspace; a node is in the same workspace as its parent")
	}
	return nil
}
