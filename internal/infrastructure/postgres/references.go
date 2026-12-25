package postgres

import (
	"context"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// referenced is a kind of record that a request can name by id.
type referenced struct{ table, noun string }

var (
	aWorkspace = referenced{"workspaces", "a workspace"}
	aBoard     = referenced{"board_definitions", "a board"}
	aNode      = referenced{"hierarchy_nodes", "a node"}
	aTask      = referenced{"tasks", "a task"}
)

// reference is an id from a request that is about to be stored. field is the
// caller's name for it. A nil id is no reference.
type reference struct {
	kind  referenced
	field string
	id    *string
}

// requireReferences rejects ids of records that the tenant does not have.
// Foreign keys do not do that: they accept the records of every tenant. The
// answer is the same for an id that does not exist and for one that belongs to
// another tenant.
//
// Every create or update that stores a workspace, board or node id calls this,
// unless its service has already read the record in the tenant.
func (s *Store) requireReferences(ctx context.Context, tenantID string, refs ...reference) error {
	for _, ref := range refs {
		if ref.id == nil {
			continue
		}
		var ok bool
		if err := s.db(ctx).QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM `+ref.kind.table+` WHERE tenant_id=$1 AND id=$2)`, tenantID, *ref.id).Scan(&ok); err != nil {
			return wrapQuery(err, "check "+ref.field)
		}
		if !ok {
			return apperrors.Validation("%s does not reference %s in this tenant", ref.field, ref.kind.noun)
		}
	}
	return nil
}

func (s *Store) requireWorkspace(ctx context.Context, tenantID string, workspaceID *string) error {
	return s.requireReferences(ctx, tenantID, reference{aWorkspace, "workspace_id", workspaceID})
}
