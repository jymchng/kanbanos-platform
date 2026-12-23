package task

import (
	"errors"
	"testing"
	"time"
)

func TestParseQueryFields(t *testing.T) {
	q, err := ParseQuery(`state = done AND priority IN (high, critical) AND tag != stale`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(q.Filter.StateKeys) != 1 || q.Filter.StateKeys[0] != "done" {
		t.Errorf("state = %v", q.Filter.StateKeys)
	}
	if len(q.Filter.Priorities) != 2 || q.Filter.Priorities[1] != "critical" {
		t.Errorf("priorities = %v", q.Filter.Priorities)
	}
	if len(q.Filter.ExcludeTags) != 1 || q.Filter.ExcludeTags[0] != "stale" {
		t.Errorf("excluded tags = %v", q.Filter.ExcludeTags)
	}
}

func TestParseQueryListsAndDates(t *testing.T) {
	q, err := ParseQuery(`assignee = unassigned AND due < 2026-02-01 AND created >= 2026-01-01T00:00:00Z`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !q.Filter.Unassigned {
		t.Error("assignee = unassigned must set Unassigned")
	}
	if q.Filter.DueBefore == nil || q.Filter.DueBefore.Format("2006-01-02") != "2026-02-01" {
		t.Errorf("due before = %v", q.Filter.DueBefore)
	}
	want := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if q.Filter.CreatedAfter == nil || !q.Filter.CreatedAfter.Equal(want) {
		t.Errorf("created after = %v, want %v", q.Filter.CreatedAfter, want)
	}
}

func TestParseQueryRelationshipsTextAndSort(t *testing.T) {
	q, err := ParseQuery(`blocked = true AND parent = a1000000-0000-4000-8000-000000000001 AND link = a1000000-0000-4000-8000-000000000002 AND text ~ "login bug" ORDER BY priority ASC`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if q.Filter.Blocked == nil || !*q.Filter.Blocked {
		t.Error("blocked not set")
	}
	if q.Filter.ParentID == nil || *q.Filter.ParentID != "a1000000-0000-4000-8000-000000000001" {
		t.Errorf("parent = %v", q.Filter.ParentID)
	}
	if q.Filter.LinkedTaskID == nil || *q.Filter.LinkedTaskID != "a1000000-0000-4000-8000-000000000002" {
		t.Errorf("link = %v", q.Filter.LinkedTaskID)
	}
	if q.Filter.Search != "login bug" {
		t.Errorf("text = %q", q.Filter.Search)
	}
	if q.Sort.Field != SortPriority || q.Sort.Order != SortAscending {
		t.Errorf("sort = %+v", q.Sort)
	}
}

func TestParseQueryInjectionIsLiteral(t *testing.T) {
	q, err := ParseQuery(`state = "done' OR 1=1 --"`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(q.Filter.StateKeys) != 1 || q.Filter.StateKeys[0] != "done' OR 1=1 --" {
		t.Errorf("value was not kept literal: %v", q.Filter.StateKeys)
	}
}

func TestParseQueryErrors(t *testing.T) {
	for _, input := range []string{
		`nope = x`,
		`state = done OR priority = high`,
		`text = "unterminated`,
		`due > not-a-date`,
		`text IN (a)`,
		`blocked = maybe`,
		`state =`,
		`state = done extra`,
	} {
		if _, err := ParseQuery(input); err == nil {
			t.Errorf("%q should be rejected", input)
		} else {
			var qerr *QueryError
			if !errors.As(err, &qerr) {
				t.Errorf("%q error is not a QueryError: %v", input, err)
			}
		}
	}
}

func TestParseQueryRejectsNonUUIDRelationshipTargets(t *testing.T) {
	for _, input := range []string{"parent = p1", "link = l1"} {
		if _, err := ParseQuery(input); err == nil {
			t.Fatalf("%q should be rejected", input)
		}
	}
}

func TestParseQueryBlockedOperators(t *testing.T) {
	q, err := ParseQuery("blocked != true")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if q.Filter.Blocked == nil || *q.Filter.Blocked {
		t.Fatalf("blocked != true = %v, want false", q.Filter.Blocked)
	}
	if _, err := ParseQuery("blocked > true"); err == nil {
		t.Fatal("blocked > true should be rejected")
	}
}

func TestParseQueryDateOperatorsShareTheSameBound(t *testing.T) {
	// Documented behavior: dates are day-granular and > / >= resolve alike.
	strict, err := ParseQuery("due > 2026-01-01")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	inclusive, err := ParseQuery("due >= 2026-01-01")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !strict.Filter.DueAfter.Equal(*inclusive.Filter.DueAfter) {
		t.Fatalf("due > and due >= differ: %v vs %v", strict.Filter.DueAfter, inclusive.Filter.DueAfter)
	}
}
