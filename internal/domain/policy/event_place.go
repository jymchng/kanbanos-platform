package policy

// EventPlace is where the record of an event is, as far as ReadScope asks.
type EventPlace struct {
	// Type is task, board or hierarchy_node, or empty when the event concerns
	// none of them. An execution counts as its card.
	Type string
	// Found is false when the record does not exist (any more).
	Found                        bool
	WorkspaceID, NodeID, BoardID string
	// Moved is set when the event moved the card to another board, or the node
	// below another parent. From is the old board or parent, empty for none.
	Moved bool
	From  string
}

// Event reports whether an event about a record at this place may be shown.
func (r ReadScope) Event(at EventPlace) bool {
	switch {
	case r.All || at.Type == "":
		return true
	case !at.Found:
		return false
	case at.Type == "task":
		return r.Card(at.WorkspaceID, at.NodeID, at.BoardID)
	case at.Type == "board":
		return r.Board(at.WorkspaceID, at.BoardID)
	default:
		return r.Node(at.WorkspaceID, at.NodeID)
	}
}

// LeftWith reports whether the event took the record out of the scope: it may
// not be read now and could be where it was before.
func (r ReadScope) LeftWith(at EventPlace) bool {
	if !at.Moved || !at.Found || r.Event(at) {
		return false
	}
	if at.Type == "task" {
		return r.Card(at.WorkspaceID, at.NodeID, at.From)
	}
	return at.From != "" && r.Node(at.WorkspaceID, at.From)
}
