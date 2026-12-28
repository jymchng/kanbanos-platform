package policy

import "testing"

func TestEventAndLeftWith(t *testing.T) {
	scope := ReadScope{Nodes: []string{"n1"}, Boards: []string{"b1"}, Around: []string{"w"}}
	card := func(board string) EventPlace {
		return EventPlace{Type: "task", Found: true, WorkspaceID: "w", BoardID: board}
	}
	node := func(id string) EventPlace {
		return EventPlace{Type: "hierarchy_node", Found: true, WorkspaceID: "w", NodeID: id}
	}
	moved := func(at EventPlace, from string) EventPlace { at.Moved, at.From = true, from; return at }
	gone := moved(card("b1"), "b1")
	gone.Found = false
	for name, c := range map[string]struct {
		at          EventPlace
		shown, left bool
	}{
		"no record":                  {EventPlace{}, true, false},
		"card on own board":          {card("b1"), true, false},
		"card on no board":           {card(""), true, false},
		"hidden card":                {card("b2"), false, false},
		"missing card":               {gone, false, false},
		"card moved away":            {moved(card("b2"), "b1"), false, true},
		"card moved from no board":   {moved(card("b2"), ""), false, true},
		"card moved while hidden":    {moved(card("b2"), "b3"), false, false},
		"card moved in":              {moved(card("b1"), "b2"), true, false},
		"board":                      {EventPlace{Type: "board", Found: true, WorkspaceID: "w", BoardID: "b1"}, true, false},
		"hidden board":               {EventPlace{Type: "board", Found: true, WorkspaceID: "w", BoardID: "b2"}, false, false},
		"node":                       {node("n1"), true, false},
		"hidden node":                {node("n2"), false, false},
		"node moved away":            {moved(node("n2"), "n1"), false, true},
		"node moved from the top":    {moved(node("n2"), ""), false, false},
		"node moved while hidden":    {moved(node("n2"), "n3"), false, false},
		"node moved within the role": {moved(node("n1"), "n1"), true, false},
	} {
		if shown, left := scope.Event(c.at), scope.LeftWith(c.at); shown != c.shown || left != c.left {
			t.Errorf("%s: shown = %v, left = %v, want %v, %v", name, shown, left, c.shown, c.left)
		}
	}
	if all := (ReadScope{All: true}); !all.Event(gone) || all.LeftWith(gone) {
		t.Error("everything is shown without a limit")
	}
}
