// Package analytics computes lead/cycle time and cumulative flow from the
// persisted task events, with a short-lived per-tenant cache.
package analytics

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"time"

	danalytics "github.com/kanbanos/platform/internal/domain/analytics"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// TaskEvent is one persisted task domain event, joined with the task's
// current number and title for display.
type TaskEvent struct {
	TaskID     string
	Number     int64
	Title      string
	Type       string
	OccurredAt time.Time
	Payload    json.RawMessage
}

// Repository reads the task event stream for a tenant.
type Repository interface {
	TaskEvents(ctx context.Context, tenantID string, until time.Time) ([]TaskEvent, error)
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
	events, err := s.repo.TaskEvents(ctx, tenantID, to)
	if err != nil {
		return nil, err
	}
	report := BuildReport(events, from, to)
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

type cardState struct {
	number    int64
	title     string
	state     string
	created   time.Time
	started   *time.Time
	completed *time.Time
}

// BuildReport replays the task event stream and produces per-card timings and
// a daily cumulative-flow snapshot. Events before `from` are still needed to
// know the state at the start of the range, so callers pass everything up to
// `to`.
func BuildReport(events []TaskEvent, from, to time.Time) *danalytics.Report {
	ordered := append([]TaskEvent(nil), events...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].OccurredAt.Before(ordered[j].OccurredAt)
	})

	cards := map[string]*cardState{}
	counts := map[string]int{}
	states := map[string]bool{}

	apply := func(event TaskEvent) {
		card := cards[event.TaskID]
		switch event.Type {
		case "task.created":
			state := payloadString(event.Payload, "state_key")
			if state == "" {
				state = "backlog"
			}
			if card == nil {
				card = &cardState{number: event.Number, title: event.Title, state: state, created: event.OccurredAt}
				cards[event.TaskID] = card
			}
			counts[state]++
			states[state] = true
		case "task.transitioned":
			if card == nil {
				return
			}
			next := payloadString(event.Payload, "to_state")
			if next == "" || next == card.state {
				return
			}
			if card.started == nil {
				at := event.OccurredAt
				card.started = &at
			}
			counts[card.state]--
			counts[next]++
			card.state = next
			states[next] = true
		case "task.claimed":
			if card != nil && card.started == nil {
				at := event.OccurredAt
				card.started = &at
			}
		case "task.completed":
			if card == nil {
				return
			}
			at := event.OccurredAt
			card.completed = &at
			if next := payloadString(event.Payload, "state_key"); next != "" && next != card.state {
				counts[card.state]--
				counts[next]++
				card.state = next
				states[next] = true
			}
		case "task.reopened":
			if card != nil {
				card.completed = nil
			}
		}
	}

	flow := []danalytics.FlowPoint{}
	fromDay := startOfDay(from)
	toDay := startOfDay(to)
	index := 0
	for day := fromDay; !day.After(toDay); day = day.AddDate(0, 0, 1) {
		dayEnd := day.AddDate(0, 0, 1)
		for index < len(ordered) && ordered[index].OccurredAt.Before(dayEnd) {
			apply(ordered[index])
			index++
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

	timings := []danalytics.CardTiming{}
	leadSamples := []int64{}
	cycleSamples := []int64{}
	for taskID, card := range cards {
		if card.completed == nil || card.completed.Before(from) || card.completed.After(to) {
			continue
		}
		timing := danalytics.CardTiming{
			TaskID: taskID, Number: card.number, Title: card.title,
			CreatedAt: card.created, StartedAt: card.started, CompletedAt: card.completed,
		}
		if !card.created.IsZero() {
			lead := int64(card.completed.Sub(card.created).Seconds())
			if lead < 0 {
				lead = 0
			}
			timing.LeadSeconds = &lead
			leadSamples = append(leadSamples, lead)
		}
		if card.started != nil {
			cycle := int64(card.completed.Sub(*card.started).Seconds())
			if cycle < 0 {
				cycle = 0
			}
			timing.CycleSeconds = &cycle
			cycleSamples = append(cycleSamples, cycle)
		}
		timings = append(timings, timing)
	}
	sort.Slice(timings, func(i, j int) bool {
		if timings[i].CompletedAt.Equal(*timings[j].CompletedAt) {
			return timings[i].Number > timings[j].Number
		}
		return timings[i].CompletedAt.After(*timings[j].CompletedAt)
	})

	stateList := make([]string, 0, len(states))
	for state := range states {
		stateList = append(stateList, state)
	}
	sort.Strings(stateList)

	return &danalytics.Report{
		From: from, To: to, States: stateList, Flow: flow, Cards: timings,
		Summary: danalytics.Summary{
			Completed:           len(timings),
			AverageLeadSeconds:  average(leadSamples),
			AverageCycleSeconds: average(cycleSamples),
			MedianLeadSeconds:   median(leadSamples),
			MedianCycleSeconds:  median(cycleSamples),
		},
	}
}

func payloadString(payload json.RawMessage, key string) string {
	if len(payload) == 0 {
		return ""
	}
	var values map[string]any
	if err := json.Unmarshal(payload, &values); err != nil {
		return ""
	}
	value, _ := values[key].(string)
	return value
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
