package postgres

import (
	"strings"

	"github.com/kanbanos/platform/internal/application/policy"
)

// The conditions below are policy.ReadScope in SQL. Each is empty, or starts
// with AND and refers to the row as alias. It belongs in the WHERE that a list,
// its total and its cursor share, before any LIMIT.

// ReadableCards limits rows of tasks to the cards in the scope.
func ReadableCards(scope policy.ReadScope, alias string, args *[]any) string {
	return readable(scope, args, []column{
		{alias + ".workspace_id", scope.Workspaces, ""},
		{alias + ".node_id", scope.Nodes, ""},
		{alias + ".board_id", scope.Boards, ""},
		{alias + ".workspace_id", scope.Around, " AND " + alias + ".node_id IS NULL AND " + alias + ".board_id IS NULL"},
	})
}

// ReadableBoards limits rows of board_definitions to the boards in the scope.
func ReadableBoards(scope policy.ReadScope, alias string, args *[]any) string {
	return readable(scope, args, []column{{alias + ".workspace_id", scope.Workspaces, ""}, {alias + ".id", scope.Boards, ""}})
}

// ReadableNodes limits rows of hierarchy_nodes to the nodes in the scope.
func ReadableNodes(scope policy.ReadScope, alias string, args *[]any) string {
	return readable(scope, args, []column{{alias + ".workspace_id", scope.Workspaces, ""}, {alias + ".id", scope.Nodes, ""}})
}

type column struct {
	name string
	ids  []string
	and  string
}

func readable(scope policy.ReadScope, args *[]any, columns []column) string {
	if scope.All {
		return ""
	}
	var either []string
	for _, c := range columns {
		if len(c.ids) > 0 {
			*args = append(*args, c.ids)
			either = append(either, "("+c.name+" = ANY($"+itoaArg(len(*args))+"::uuid[])"+c.and+")")
		}
	}
	if len(either) == 0 {
		return " AND FALSE"
	}
	return " AND (" + strings.Join(either, " OR ") + ")"
}
