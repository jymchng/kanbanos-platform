// Package analytics computes lead/cycle time and cumulative flow from the
// card flow that PostgreSQL derives from the task events, with a short-lived per-tenant cache.
package analytics

import (
	"context"
	"maps"
	"slices"
	"sort"
	"sync"
	"time"

	danalytics "github.com/kanbanos/platform/internal/domain/analytics"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// StateChange counts the cards that went from one state to another on one day.
type StateChange struct {
	Day   time.Time // start of the day, UTC
	From  string    // "" if the cards were created or came back into the flow
	To    string    // "" if they left it: cancelled, and the workflow has no state for that
	Cards int
}

// Repository reads what a tenant's task events come to. Both leave out what
// happened after `to`: a card reopened later still counts as completed.
type Repository interface {
	// StateChanges returns every change up to `to`.
	StateChanges(ctx context.Context, tenantID string, to time.Time) ([]StateChange, error)
	// Completions returns the cards completed in [from, to], the latest first,
	// without LeadSeconds and CycleSeconds.
	Completions(ctx context.Context, tenantID string, from, to time.Time) ([]danalytics.CardTiming, error)
}

// Enforcer authorizes tenant-scoped reads.
type Enforcer interface {
	Authorize(ctx context.Context, action, resourceType string, res dpolicy.Resource) dpolicy.Decision
}

const (
	defaultTTL        = 30 * time.Second
	defaultMaxEntries = 256
	maxRangeDays      = 366
)

// Option configures the service, mainly for tests.
type Option func(*Service)

// WithTTL overrides the cache lifetime.
func WithTTL(ttl time.Duration) Option { return func(s *Service) { s.ttl = ttl } }

// WithClock overrides time.Now.
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// WithMaxEntries caps the cache.
func WithMaxEntries(max int) Option { return func(s *Service) { s.max = max } }

type cacheEntry struct {
	report *danalytics.Report
	at     time.Time
}

// Service builds and caches tenant-scoped analytics reports.
type Service struct {
	repo     Repository
	enforcer Enforcer
	now      func() time.Time
	ttl      time.Duration
	max      int

	mu    sync.Mutex
	cache map[string]cacheEntry
}

func NewService(repo Repository, enforcer Enforcer, opts ...Option) *Service {
	s := &Service{
		repo: repo, enforcer: enforcer, now: time.Now,
		ttl: defaultTTL, max: defaultMaxEntries, cache: map[string]cacheEntry{},
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *Service) require(ctx context.Context, tenantID string) error {
	decision := s.enforcer.Authorize(ctx, dpolicy.ActionView, "tenant",
		dpolicy.Resource{Type: "tenant", TenantID: tenantID})
	if !decision.Allowed {
		return apperrors.Forbidden("forbidden: %s", decision.Reason)
	}
	return nil
}

// Report returns the analytics aggregate for [from, to], defaulting to the
// last 30 days and clamping to whole UTC days. Results are cached per tenant
// and range for the configured TTL.
func (s *Service) Report(ctx context.Context, tenantID string, from, to time.Time) (*danalytics.Report, error) {
	if err := s.require(ctx, tenantID); err != nil {
		return nil, err
	}
	from, to, err := normalizeRange(from, to, s.now())
	if err != nil {
		return nil, err
	}
	key := tenantID + "\x00" + from.Format(time.RFC3339) + "\x00" + to.Format(time.RFC3339)
	if report, ok := s.get(key); ok {
		return report, nil
	}
	changes, err := s.repo.StateChanges(ctx, tenantID, to)
	if err != nil {
		return nil, err
	}
	cards, err := s.repo.Completions(ctx, tenantID, from, to)
	if err != nil {
		return nil, err
	}
	report := buildReport(changes, cards, from, to)
	s.put(key, report)
	return report, nil
}

func normalizeRange(from, to, now time.Time) (time.Time, time.Time, error) {
	if to.IsZero() {
		to = now
	}
	to = endOfDay(to)
	if from.IsZero() {
		from = startOfDay(to.AddDate(0, 0, -29))
	}
	from = startOfDay(from)
	if from.After(to) {
		return time.Time{}, time.Time{}, apperrors.Validation("from must not be after to")
	}
	if to.Sub(from) > maxRangeDays*24*time.Hour {
		return time.Time{}, time.Time{}, apperrors.Validation("date range is limited to %d days", maxRangeDays)
	}
	return from, to, nil
}

func startOfDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func endOfDay(t time.Time) time.Time {
	return startOfDay(t).Add(24*time.Hour - time.Nanosecond)
}

func (s *Service) get(key string) (*danalytics.Report, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.cache[key]
	if !ok {
		return nil, false
	}
	if s.now().Sub(entry.at) > s.ttl {
		delete(s.cache, key)
		return nil, false
	}
	return entry.report, true
}

func (s *Service) put(key string, report *danalytics.Report) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if len(s.cache) >= s.max {
		for k, entry := range s.cache {
			if now.Sub(entry.at) > s.ttl {
				delete(s.cache, k)
			}
		}
		for k := range s.cache {
			if len(s.cache) < s.max {
				break
			}
			delete(s.cache, k)
		}
	}
	s.cache[key] = cacheEntry{report: report, at: now}
}

// buildReport adds the changes up to a daily cumulative-flow snapshot and works
// out each card's lead and cycle time. Changes before `from` are still needed to
// know the counts at the start of the range.
func buildReport(changes []StateChange, cards []danalytics.CardTiming, from, to time.Time) *danalytics.Report {
	fromDay, toDay := startOfDay(from), startOfDay(to)
	counts := map[string]int{}
	byDay := map[time.Time][]StateChange{}
	states := map[string]bool{}
	apply := func(change StateChange) {
		if change.To != "" {
			counts[change.To] += change.Cards
		}
		if change.From != "" {
			counts[change.From] -= change.Cards
		}
	}
	for _, change := range changes {
		if change.To != "" {
			states[change.To] = true
		}
		if day := startOfDay(change.Day); day.Before(fromDay) {
			apply(change)
		} else {
			byDay[day] = append(byDay[day], change)
		}
	}

	flow := []danalytics.FlowPoint{}
	for day := fromDay; !day.After(toDay); day = day.AddDate(0, 0, 1) {
		for _, change := range byDay[day] {
			apply(change)
		}
		point := danalytics.FlowPoint{Date: day.Format("2006-01-02"), Counts: map[string]int{}}
		for state, count := range counts {
			if count == 0 {
				continue
			}
			point.Counts[state] = count
			point.Total += count
		}
		flow = append(flow, point)
	}

	leadSamples := make([]int64, 0, len(cards))
	cycleSamples := make([]int64, 0, len(cards))
	for i := range cards {
		card := &cards[i]
		lead := max(0, int64(card.CompletedAt.Sub(card.CreatedAt).Seconds()))
		card.LeadSeconds = &lead
		leadSamples = append(leadSamples, lead)
		if card.StartedAt != nil {
			cycle := max(0, int64(card.CompletedAt.Sub(*card.StartedAt).Seconds()))
			card.CycleSeconds = &cycle
			cycleSamples = append(cycleSamples, cycle)
		}
	}

	stateList := slices.AppendSeq([]string{}, maps.Keys(states))
	slices.Sort(stateList)
	return &danalytics.Report{
		From: from, To: to, States: stateList, Flow: flow, Cards: cards,
		Summary: danalytics.Summary{
			Completed:           len(cards),
			AverageLeadSeconds:  average(leadSamples),
			AverageCycleSeconds: average(cycleSamples),
			MedianLeadSeconds:   median(leadSamples),
			MedianCycleSeconds:  median(cycleSamples),
		},
	}
}

func average(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	var total int64
	for _, value := range values {
		total += value
	}
	return total / int64(len(values))
}

func median(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}
