package automation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ScheduleConfig is the config of a scheduled trigger. Times are wall-clock
// times in Timezone.
type ScheduleConfig struct {
	Frequency  string   `json:"frequency"`              // daily | weekly | monthly | cron
	Time       string   `json:"time,omitempty"`         // HH:MM, not for cron
	Timezone   string   `json:"timezone,omitempty"`     // IANA name, default UTC
	Weekdays   []string `json:"weekdays,omitempty"`     // weekly: mon ... sun
	DayOfMonth int      `json:"day_of_month,omitempty"` // monthly: 1-31; a shorter month uses its last day
	Cron       string   `json:"cron,omitempty"`         // cron: minute hour day month weekday
}

// Schedule computes the due times of a scheduled trigger.
type Schedule struct {
	loc    *time.Location
	minute int
	hours  []int // ascending
	onDay  func(day time.Time) bool
}

// searchDays bounds the search for a due time. The rarest day that exists is
// 29 February, which can be eight years away.
const searchDays = 8*366 + 1

var (
	weekdayNames = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}
	monthNames   = []string{"", "jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}
)

// ParseSchedule reads and checks the config. now is only used to refuse a
// schedule that never comes, such as 30 February.
func ParseSchedule(raw json.RawMessage, now time.Time) (*Schedule, error) {
	var c ScheduleConfig
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if len(raw) == 0 {
		return nil, fmt.Errorf("frequency is required: daily, weekly, monthly or cron")
	}
	if err := decoder.Decode(&c); err != nil {
		return nil, fmt.Errorf("the config is not a schedule: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	s, err := c.schedule()
	if err != nil {
		return nil, err
	}
	if s.loc, err = time.LoadLocation(c.Timezone); err != nil || c.Timezone == "Local" {
		return nil, fmt.Errorf("timezone %q is not an IANA time zone such as Europe/Berlin", c.Timezone)
	}
	if _, ok := s.Next(now); !ok {
		return nil, fmt.Errorf("cron %q never comes", c.Cron)
	}
	return s, nil
}

func (c ScheduleConfig) schedule() (*Schedule, error) {
	for _, setting := range []struct {
		key, frequency string
		given          bool
	}{
		{"weekdays", "weekly", len(c.Weekdays) > 0},
		{"day_of_month", "monthly", c.DayOfMonth != 0},
		{"cron", "cron", c.Cron != ""},
	} {
		if setting.given && c.Frequency != setting.frequency {
			return nil, fmt.Errorf("%s belongs to frequency %s, not %q", setting.key, setting.frequency, c.Frequency)
		}
	}
	if c.Frequency == "cron" {
		if c.Time != "" {
			return nil, fmt.Errorf("time does not belong to frequency cron")
		}
		return parseCron(c.Cron)
	}
	s := &Schedule{}
	switch c.Frequency {
	case "daily":
		s.onDay = func(time.Time) bool { return true }
	case "weekly":
		days := []time.Weekday{}
		for _, name := range c.Weekdays {
			day := slices.Index(weekdayNames, name)
			if day < 0 {
				return nil, fmt.Errorf("weekday %q is not one of mon, tue, wed, thu, fri, sat, sun", name)
			}
			days = append(days, time.Weekday(day))
		}
		if len(days) == 0 {
			return nil, fmt.Errorf("weekdays is required for frequency weekly")
		}
		s.onDay = func(day time.Time) bool { return slices.Contains(days, day.Weekday()) }
	case "monthly":
		if c.DayOfMonth < 1 || c.DayOfMonth > 31 {
			return nil, fmt.Errorf("day_of_month must be from 1 to 31 for frequency monthly")
		}
		s.onDay = func(day time.Time) bool {
			last := time.Date(day.Year(), day.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
			return day.Day() == min(c.DayOfMonth, last)
		}
	default:
		return nil, fmt.Errorf("frequency %q is not one of daily, weekly, monthly, cron", c.Frequency)
	}
	at, err := time.Parse("15:04", c.Time)
	if err != nil || len(c.Time) != 5 {
		return nil, fmt.Errorf("time %q is not a time of day such as 09:00", c.Time)
	}
	s.hours, s.minute = []int{at.Hour()}, at.Minute()
	return s, nil
}

// parseCron reads the five standard fields. As in cron, a day matches either
// day field when both are restricted.
func parseCron(expression string) (*Schedule, error) {
	fields := strings.Fields(expression)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron %q must have five fields: minute hour day month weekday", expression)
	}
	minute, err := strconv.Atoi(fields[0])
	if err != nil || minute < 0 || minute > 59 {
		return nil, fmt.Errorf("cron minute %q must be one number from 0 to 59, so that a rule runs at most once an hour", fields[0])
	}
	var sets [4][]int
	for i, field := range []struct {
		name     string
		low, top int
		names    []string
	}{
		{"hour", 0, 23, nil}, {"day", 1, 31, nil}, {"month", 1, 12, monthNames}, {"weekday", 0, 7, weekdayNames},
	} {
		if sets[i], err = cronValues(strings.ToLower(fields[i+1]), field.low, field.top, field.names); err != nil {
			return nil, fmt.Errorf("cron %s %q %w", field.name, fields[i+1], err)
		}
	}
	days, months, weekdays := sets[1], sets[2], sets[3]
	anyDay, anyWeekday := strings.HasPrefix(fields[2], "*"), strings.HasPrefix(fields[4], "*")
	return &Schedule{minute: minute, hours: sets[0], onDay: func(day time.Time) bool {
		if !slices.Contains(months, int(day.Month())) {
			return false
		}
		onDay := slices.Contains(days, day.Day())
		onWeekday := slices.Contains(weekdays, int(day.Weekday())) ||
			day.Weekday() == time.Sunday && slices.Contains(weekdays, 7)
		if anyDay || anyWeekday {
			return onDay && onWeekday
		}
		return onDay || onWeekday
	}}, nil
}

// cronValues lists the values of one field: "*", numbers, names, ranges and
// steps, separated by commas.
func cronValues(field string, low, top int, names []string) ([]int, error) {
	number := func(text string) (int, bool) {
		if n := slices.Index(names, text); n >= 0 && text != "" {
			return n, true
		}
		n, err := strconv.Atoi(text)
		return n, err == nil && n >= low && n <= top
	}
	var values []int
	for part := range strings.SplitSeq(field, ",") {
		span, stepText, stepped := strings.Cut(part, "/")
		step := 1
		if stepped {
			var err error
			if step, err = strconv.Atoi(stepText); err != nil || step < 1 {
				return nil, fmt.Errorf("has an invalid step")
			}
		}
		from, to := low, top
		if span != "*" {
			first, last, ranged := strings.Cut(span, "-")
			var ok bool
			if from, ok = number(first); !ok {
				return nil, fmt.Errorf("must hold values from %d to %d", low, top)
			}
			switch {
			case ranged:
				if to, ok = number(last); !ok || to < from {
					return nil, fmt.Errorf("has an invalid range")
				}
			case !stepped:
				to = from
			}
		}
		for v := from; v <= to; v += step {
			values = append(values, v)
		}
	}
	slices.Sort(values)
	return slices.Compact(values), nil
}

// Next returns the first due time after t. It is false if none comes.
func (s *Schedule) Next(t time.Time) (time.Time, bool) {
	// The day before: a due time that a clock change skipped can fall on the
	// next day.
	day := s.day(t).AddDate(0, 0, -1)
	for range searchDays + 1 {
		if s.onDay(day) {
			for _, hour := range s.hours {
				if due := s.at(day, hour); due.After(t) {
					return due, true
				}
			}
		}
		day = day.AddDate(0, 0, 1)
	}
	return time.Time{}, false
}

// Latest returns the last due time in (since, now]. It is false if there is
// none.
func (s *Schedule) Latest(since, now time.Time) (time.Time, bool) {
	first := s.day(since).AddDate(0, 0, -1)
	day := s.day(now)
	for range searchDays + 1 {
		if day.Before(first) {
			break
		}
		if s.onDay(day) {
			for _, hour := range slices.Backward(s.hours) {
				if due := s.at(day, hour); !due.After(now) {
					return due, due.After(since)
				}
			}
		}
		day = day.AddDate(0, 0, -1)
	}
	return time.Time{}, false
}

// NextRuns returns the next n due times after t.
func (s *Schedule) NextRuns(t time.Time, n int) []time.Time {
	runs := []time.Time{}
	for len(runs) < n {
		next, ok := s.Next(t)
		if !ok {
			break
		}
		runs, t = append(runs, next.In(s.loc)), next
	}
	return runs
}

// day is t's calendar day in the schedule's zone, as midnight UTC, so that
// adding days is not affected by clock changes.
func (s *Schedule) day(t time.Time) time.Time {
	year, month, day := t.In(s.loc).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// at returns the moment the clocks of the zone show the hour on the day. A time
// that comes twice when clocks go back counts only the first time. A time that
// is skipped when they go forward falls on the first moment after the gap.
func (s *Schedule) at(day time.Time, hour int) time.Time {
	wall := time.Date(day.Year(), day.Month(), day.Day(), hour, s.minute, 0, 0, time.UTC)
	offset := func(t time.Time) time.Duration {
		_, seconds := t.In(s.loc).Zone()
		return time.Duration(seconds) * time.Second
	}
	// The offsets in force before and after any change near that time.
	before := wall.Add(-offset(wall.Add(-24 * time.Hour)))
	after := wall.Add(-offset(wall.Add(24 * time.Hour)))
	first, second := before, after
	if after.Before(before) {
		first, second = after, before
	}
	for _, t := range []time.Time{first, second} {
		if t.Add(offset(t)).Equal(wall) {
			return t
		}
	}
	start, _ := second.In(s.loc).ZoneBounds()
	return start.UTC()
}
