package task

import "strings"

// TriageState is the persisted intake decision for a card. New cards start
// pending; a human accepts, assigns, marks them duplicate or declines them.
// Accepted and assigned cards are the only ones a board shows.
type TriageState string

const (
	TriagePending   TriageState = "pending"
	TriageAccepted  TriageState = "accepted"
	TriageAssigned  TriageState = "assigned"
	TriageDuplicate TriageState = "duplicate"
	TriageDeclined  TriageState = "declined"
)

// TriageAction is what a triager does with one or more pending cards.
type TriageAction string

const (
	TriageActionAccept    TriageAction = "accept"
	TriageActionAssign    TriageAction = "assign"
	TriageActionDuplicate TriageAction = "duplicate"
	TriageActionDecline   TriageAction = "decline"
)

// Valid reports whether the action is one the triage service understands.
func (a TriageAction) Valid() bool {
	switch a {
	case TriageActionAccept, TriageActionAssign, TriageActionDuplicate, TriageActionDecline:
		return true
	default:
		return false
	}
}

// BoardTriageStates are the states a board renders: cards that were accepted
// or assigned. Pending cards stay in the inbox; duplicates and declines are
// not board work.
func BoardTriageStates() []string {
	return []string{string(TriageAccepted), string(TriageAssigned)}
}

// AwaitingTriage reports whether the card still needs a decision.
func (t *Task) AwaitingTriage() bool { return t.TriageState == TriagePending }

// BoardVisible reports whether a board should show the card. Untriaged cards
// live in the inbox; duplicate and declined cards are not board work.
func (t *Task) BoardVisible() bool {
	return t.TriageState == TriageAccepted || t.TriageState == TriageAssigned
}

// ParseTriageState normalizes and validates a state from a query or body.
func ParseTriageState(value string) (TriageState, bool) {
	switch state := TriageState(strings.TrimSpace(value)); state {
	case TriagePending, TriageAccepted, TriageAssigned, TriageDuplicate, TriageDeclined:
		return state, true
	default:
		return "", false
	}
}
