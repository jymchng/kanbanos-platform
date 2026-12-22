package cycle

import (
	"testing"
	"time"
)

func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func TestEffectiveStatus(t *testing.T) {
	c := Cycle{Status: StatusPlanned, StartsAt: day(2026, 1, 1), EndsAt: day(2026, 1, 10)}
	if got := c.EffectiveStatus(day(2025, 12, 31)); got != StatusPlanned {
		t.Errorf("before start = %q, want planned", got)
	}
	if got := c.EffectiveStatus(day(2026, 1, 5)); got != StatusActive {
		t.Errorf("inside window = %q, want active", got)
	}
	if got := c.EffectiveStatus(day(2026, 1, 10)); got != StatusCompleted {
		t.Errorf("after end = %q, want completed", got)
	}
	c.Status = StatusCompleted
	if got := c.EffectiveStatus(day(2026, 1, 5)); got != StatusCompleted {
		t.Errorf("explicit completion = %q, want completed", got)
	}
}

func TestDatesValid(t *testing.T) {
	c := Cycle{StartsAt: day(2026, 1, 1), EndsAt: day(2026, 1, 2)}
	if !c.DatesValid() {
		t.Error("a positive window must be valid")
	}
	c.EndsAt = c.StartsAt
	if c.DatesValid() {
		t.Error("an empty window must be invalid")
	}
}

func TestComputeBurndown(t *testing.T) {
	c := Cycle{
		ID: "c1", StartsAt: day(2026, 1, 1), EndsAt: day(2026, 1, 5),
	}
	tasks := []Task{
		{ID: "t1", UpdatedAt: day(2026, 1, 2)},
		{ID: "t2", UpdatedAt: day(2026, 1, 4)},
		{ID: "t3", UpdatedAt: day(2026, 1, 4)},
		{ID: "t4", UpdatedAt: day(2026, 1, 4)},
	}
	done := map[string]bool{"t1": true, "t2": true}
	now := time.Date(2026, 1, 4, 12, 0, 0, 0, time.UTC)

	bd := ComputeBurndown(c, tasks, done, now)
	if bd.Committed != 4 || bd.Completed != 2 {
		t.Fatalf("committed/completed = %d/%d, want 4/2", bd.Committed, bd.Completed)
	}
	if len(bd.Points) != 4 {
		t.Fatalf("points = %d, want one per elapsed day (4): %+v", len(bd.Points), bd.Points)
	}
	wantRemaining := []int{4, 3, 3, 2}
	wantIdeal := []float64{4, 3, 2, 1}
	for i, p := range bd.Points {
		if p.Remaining != wantRemaining[i] {
			t.Errorf("day %d remaining = %d, want %d", i, p.Remaining, wantRemaining[i])
		}
		if p.Ideal != wantIdeal[i] {
			t.Errorf("day %d ideal = %v, want %v", i, p.Ideal, wantIdeal[i])
		}
	}
	if bd.Points[0].Date != "2026-01-01" || bd.Points[3].Date != "2026-01-04" {
		t.Errorf("dates = %q..%q", bd.Points[0].Date, bd.Points[3].Date)
	}
}

func TestComputeBurndownBeforeStartAndAfterEnd(t *testing.T) {
	c := Cycle{ID: "c1", StartsAt: day(2026, 1, 5), EndsAt: day(2026, 1, 7)}
	bd := ComputeBurndown(c, []Task{{ID: "t1"}}, nil, day(2026, 1, 1))
	if len(bd.Points) != 0 {
		t.Errorf("before the start there are no points, got %+v", bd.Points)
	}
	bd = ComputeBurndown(c, []Task{{ID: "t1"}}, nil, day(2026, 2, 1))
	if len(bd.Points) != 3 {
		t.Errorf("after the end points stop at the end (3), got %d", len(bd.Points))
	}
}

func TestComputeVelocity(t *testing.T) {
	cycles := []Cycle{
		{ID: "c1", Name: "Sprint 1"},
		{ID: "c2", Name: "Sprint 2"},
		{ID: "c3", Name: "Sprint 3"},
	}
	tasks := map[string][]Task{
		"c1": {{ID: "a"}, {ID: "b"}, {ID: "c"}},
		"c2": {{ID: "d"}, {ID: "e"}},
		"c3": {},
	}
	done := map[string]bool{"a": true, "b": true, "d": true, "e": true}
	v := ComputeVelocity("board-1", cycles, tasks, done)
	if len(v.Cycles) != 3 {
		t.Fatalf("cycles = %d, want 3", len(v.Cycles))
	}
	if v.Cycles[0].Velocity != 2 || v.Cycles[1].Velocity != 2 || v.Cycles[2].Velocity != 0 {
		t.Errorf("velocities = %v, %v, %v", v.Cycles[0].Velocity, v.Cycles[1].Velocity, v.Cycles[2].Velocity)
	}
	if v.Average != 2 {
		t.Errorf("average = %v, want 2 (empty cycles do not count)", v.Average)
	}
}
