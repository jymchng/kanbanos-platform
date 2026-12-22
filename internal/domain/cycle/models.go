// Package cycle implements cycle (sprint) planning over a board (PRD 11/13):
// time-boxed groups of cards with a burndown and a velocity history.
package cycle

import (
	"math"
	"time"
)

// Status is the lifecycle of a cycle. It is explicit so closing a cycle by
// rolling its incomplete cards forward is recorded, not inferred.
type Status string

const (
	StatusPlanned   Status = "planned"
	StatusActive    Status = "active"
	StatusCompleted Status = "completed"
)

// Cycle is one time box on a board.
type Cycle struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	BoardID   string    `json:"board_id"`
	Name      string    `json:"name"`
	Goal      string    `json:"goal,omitempty"`
	StartsAt  time.Time `json:"starts_at"`
	EndsAt    time.Time `json:"ends_at"`
	Status    Status    `json:"status"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// EffectiveStatus reports the status the dates imply, except that an
// explicitly completed cycle stays completed.
func (c Cycle) EffectiveStatus(now time.Time) Status {
	if c.Status == StatusCompleted {
		return StatusCompleted
	}
	switch {
	case now.Before(c.StartsAt):
		return StatusPlanned
	case now.Before(c.EndsAt):
		return StatusActive
	default:
		return StatusCompleted
	}
}

// DatesValid reports whether the cycle is a positive time box.
func (c Cycle) DatesValid() bool { return c.EndsAt.After(c.StartsAt) }

// Task is the card projection a cycle needs. UpdatedAt doubles as the
// completion timestamp for cards that are currently done; history is not
// rewritten when a card is reopened, so the burndown is a best-effort view.
type Task struct {
	ID              string    `json:"id"`
	Number          int64     `json:"number"`
	Title           string    `json:"title"`
	StateKey        string    `json:"state_key"`
	WorkflowKey     string    `json:"workflow_key"`
	WorkflowVersion int       `json:"workflow_version"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// BurndownPoint is one day of a cycle's burndown.
type BurndownPoint struct {
	Date      string  `json:"date"` // YYYY-MM-DD
	Remaining int     `json:"remaining"`
	Completed int     `json:"completed"`
	Ideal     float64 `json:"ideal"`
}

// Burndown is the committed/completed summary plus one point per elapsed day.
type Burndown struct {
	CycleID   string          `json:"cycle_id"`
	Committed int             `json:"committed"`
	Completed int             `json:"completed"`
	Points    []BurndownPoint `json:"points"`
}

// VelocityEntry is the outcome of one cycle.
type VelocityEntry struct {
	CycleID   string  `json:"cycle_id"`
	Name      string  `json:"name"`
	Committed int     `json:"committed"`
	Completed int     `json:"completed"`
	Velocity  float64 `json:"velocity"`
}

// Velocity is the per-cycle history of a board and its average.
type Velocity struct {
	BoardID string          `json:"board_id"`
	Average float64         `json:"average"`
	Cycles  []VelocityEntry `json:"cycles"`
}

// ComputeBurndown builds the daily burndown for a cycle. done says which
// tasks are currently complete; their UpdatedAt is treated as the completion
// time. Only days up to now (or the cycle end) are emitted.
func ComputeBurndown(c Cycle, tasks []Task, done map[string]bool, now time.Time) Burndown {
	committed := len(tasks)
	out := Burndown{CycleID: c.ID, Committed: committed, Points: []BurndownPoint{}}
	for _, task := range tasks {
		if done[task.ID] {
			out.Completed++
		}
	}
	start := dayStart(c.StartsAt)
	end := dayStart(c.EndsAt)
	if now.Before(c.EndsAt) {
		end = dayStart(now)
	}
	if end.Before(start) {
		return out
	}
	totalDays := int(dayStart(c.EndsAt).Sub(start).Hours()/24) + 1
	if totalDays < 1 {
		totalDays = 1
	}
	for day, i := start, 0; !day.After(end); day, i = day.Add(24*time.Hour), i+1 {
		dayEnd := day.Add(24 * time.Hour)
		completed := 0
		for _, task := range tasks {
			if done[task.ID] && task.UpdatedAt.Before(dayEnd) {
				completed++
			}
		}
		ideal := 0.0
		if totalDays > 1 {
			ideal = float64(committed) * (1 - float64(i)/float64(totalDays-1))
		}
		out.Points = append(out.Points, BurndownPoint{
			Date:      day.Format("2006-01-02"),
			Remaining: committed - completed,
			Completed: completed,
			Ideal:     math.Round(ideal*100) / 100,
		})
	}
	return out
}

// ComputeVelocity summarizes each cycle's committed/completed cards.
func ComputeVelocity(boardID string, cycles []Cycle, tasksByCycle map[string][]Task, done map[string]bool) Velocity {
	out := Velocity{BoardID: boardID, Cycles: []VelocityEntry{}}
	sum := 0.0
	count := 0
	for _, c := range cycles {
		tasks := tasksByCycle[c.ID]
		completed := 0
		for _, task := range tasks {
			if done[task.ID] {
				completed++
			}
		}
		entry := VelocityEntry{
			CycleID: c.ID, Name: c.Name, Committed: len(tasks), Completed: completed,
			Velocity: float64(completed),
		}
		out.Cycles = append(out.Cycles, entry)
		if entry.Committed > 0 {
			sum += entry.Velocity
			count++
		}
	}
	if count > 0 {
		out.Average = math.Round(sum/float64(count)*100) / 100
	}
	return out
}

func dayStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
