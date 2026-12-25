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

// ApplyBoardTriageDefault narrows a board listing that names no triage state
// to BoardTriageStates and remembers that the caller did not ask for it, so
// the listing can say how many pending cards the default left out. Listings
// without a board, or with an explicit triage state, are unchanged.
func (f *Filter) ApplyBoardTriageDefault() {
	if f.BoardID == nil || len(f.TriageStates) > 0 {
		return
	}
	f.TriageStates = BoardTriageStates()
	f.TriageDefaulted = true
}

// HiddenPendingFilter selects the pending cards that the implicit board
// default removed from this listing. Every other filter still applies, so the
// count answers "how many more cards would match if pending ones were
// included". Archived cards are never counted, even when the listing keeps
// cancelled ones: they are not in the triage inbox either. ok is false when
// the default was not applied and nothing is implicitly hidden.
func (f Filter) HiddenPendingFilter() (hidden Filter, ok bool) {
	if !f.TriageDefaulted {
		return Filter{}, false
	}
	f.TriageStates = []string{string(TriagePending)}
	f.TriageDefaulted = false
	f.IncludeCancelledArchived = false
	return f, true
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
