package automation

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// QuietHours is a daily window during which alert sends are suppressed
// (history still records them). Start == End means no quiet window.
type QuietHours struct {
	Start    string `json:"start"` // HH:MM
	End      string `json:"end"`   // HH:MM
	Timezone string `json:"timezone,omitempty"`
}

func parseClock(value string) (int, error) {
	parts := strings.Split(strings.TrimSpace(value), ":")
	if len(parts) != 2 {
		return 0, fmt.Errorf("time %q must be HH:MM", value)
	}
	hour, err := strconv.Atoi(parts[0])
	if err != nil || hour < 0 || hour > 23 {
		return 0, fmt.Errorf("time %q has an invalid hour", value)
	}
	minute, err := strconv.Atoi(parts[1])
	if err != nil || minute < 0 || minute > 59 {
		return 0, fmt.Errorf("time %q has an invalid minute", value)
	}
	return hour*60 + minute, nil
}

// Validate checks the clock format and timezone name.
func (q QuietHours) Validate() error {
	if _, err := parseClock(q.Start); err != nil {
		return err
	}
	if _, err := parseClock(q.End); err != nil {
		return err
	}
	if q.Timezone != "" {
		if _, err := time.LoadLocation(q.Timezone); err != nil {
			return fmt.Errorf("unknown timezone %q", q.Timezone)
		}
	}
	return nil
}

// Contains reports whether now falls inside the quiet window, handling// overnight windows such as 22:00-07:00. Invalid configuration is treated as
// "not quiet" and is rejected by policy validation.
func (q QuietHours) Contains(now time.Time) bool {
	start, err := parseClock(q.Start)
	if err != nil {
		return false
	}
	end, err := parseClock(q.End)
	if err != nil || start == end {
		return false
	}
	loc := time.UTC
	if q.Timezone != "" {
		if parsed, err := time.LoadLocation(q.Timezone); err == nil {
			loc = parsed
		}
	}
	local := now.In(loc)
	minute := local.Hour()*60 + local.Minute()
	if start < end {
		return minute >= start && minute < end
	}
	// Overnight: the window wraps past midnight.
	return minute >= start || minute < end
}

// Digest interval values.
const (
	DigestNone   = ""
	DigestHourly = "hourly"
	DigestDaily  = "daily"
)

// DigestWindowStart returns the start of the current hourly/daily window in
// UTC. Windows are aligned to the clock hour or calendar day.
func DigestWindowStart(now time.Time, digest string) time.Time {
	utc := now.UTC()
	switch digest {
	case DigestHourly:
		return utc.Truncate(time.Hour)
	case DigestDaily:
		return time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
	default:
		return time.Time{}
	}
}

// DigestDue reports whether a digest may be sent now: the previous digest was
// sent before the current window opened.
func DigestDue(last *time.Time, now time.Time, digest string) bool {
	if digest != DigestHourly && digest != DigestDaily {
		return false
	}
	start := DigestWindowStart(now, digest)
	return last == nil || last.Before(start)
}

// ValidDigest reports a supported digest setting.
func ValidDigest(digest string) bool {
	return digest == DigestNone || digest == DigestHourly || digest == DigestDaily
}
