// Package analytics defines lead/cycle-time and cumulative-flow reporting built
// from the persisted task event stream.
package analytics

import "time"

// CardTiming is one card's lead and cycle time. StartedAt is the first
// transition out of the state the card was created in (or a claim), and
// CompletedAt is the task.completed event.
type CardTiming struct {
	TaskID       string     `json:"task_id"`
	Number       int64      `json:"number"`
	Title        string     `json:"title"`
	CreatedAt    time.Time  `json:"created_at"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	CompletedAt  *time.Time `json:"completed_at,omitempty"`
	LeadSeconds  *int64     `json:"lead_seconds,omitempty"`
	CycleSeconds *int64     `json:"cycle_seconds,omitempty"`
}

// FlowPoint is the cumulative flow snapshot at the end of one day: how many
// cards sat in each state.
type FlowPoint struct {
	Date   string         `json:"date"`
	Counts map[string]int `json:"counts"`
	Total  int            `json:"total"`
}

// Summary aggregates the completed cards in the range.
type Summary struct {
	Completed           int   `json:"completed"`
	AverageLeadSeconds  int64 `json:"average_lead_seconds"`
	AverageCycleSeconds int64 `json:"average_cycle_seconds"`
	MedianLeadSeconds   int64 `json:"median_lead_seconds"`
	MedianCycleSeconds  int64 `json:"median_cycle_seconds"`
}

// Report is the tenant-scoped analytics aggregate for a date range.
type Report struct {
	From    time.Time    `json:"from"`
	To      time.Time    `json:"to"`
	States  []string     `json:"states"`
	Summary Summary      `json:"summary"`
	Cards   []CardTiming `json:"cards"`
	Flow    []FlowPoint  `json:"flow"`
}
