package automation

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func moment(t *testing.T, value string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func TestScheduleNextRuns(t *testing.T) {
	for _, tc := range []struct{ name, config, after, want string }{
		{"daily", `{"frequency":"daily","time":"09:00"}`, "2026-01-01T09:00:00Z",
			"2026-01-02T09:00:00Z 2026-01-03T09:00:00Z"},
		{"weekly", `{"frequency":"weekly","time":"08:30","weekdays":["fri","mon"],"timezone":"Europe/Berlin"}`, "2026-01-01T00:00:00Z",
			"2026-01-02T08:30:00+01:00 2026-01-05T08:30:00+01:00 2026-01-09T08:30:00+01:00"},
		{"monthly on the last day", `{"frequency":"monthly","time":"00:00","day_of_month":31}`, "2028-01-31T00:00:00Z",
			"2028-02-29T00:00:00Z 2028-03-31T00:00:00Z 2028-04-30T00:00:00Z"},

		// Berlin skips 02:00-03:00 on 29 March 2026 and repeats it on 25 October.
		{"the time is kept across the change", `{"frequency":"daily","time":"09:00","timezone":"Europe/Berlin"}`, "2026-03-28T00:00:00Z",
			"2026-03-28T09:00:00+01:00 2026-03-29T09:00:00+02:00 2026-03-30T09:00:00+02:00"},
		{"a skipped time runs after the gap", `{"frequency":"daily","time":"02:30","timezone":"Europe/Berlin"}`, "2026-03-28T00:00:00Z",
			"2026-03-28T02:30:00+01:00 2026-03-29T03:00:00+02:00 2026-03-30T02:30:00+02:00"},
		{"a repeated time runs once", `{"frequency":"daily","time":"02:30","timezone":"Europe/Berlin"}`, "2026-10-24T12:00:00Z",
			"2026-10-25T02:30:00+02:00 2026-10-26T02:30:00+01:00"},
		{"hourly over the gap, 02:00 and 03:00 are one", `{"frequency":"cron","cron":"0 * * * *","timezone":"Europe/Berlin"}`, "2026-03-29T00:30:00+01:00",
			"2026-03-29T01:00:00+01:00 2026-03-29T03:00:00+02:00 2026-03-29T04:00:00+02:00"},
		{"west of Greenwich", `{"frequency":"daily","time":"01:30","timezone":"America/New_York"}`, "2026-10-31T12:00:00Z",
			"2026-11-01T01:30:00-04:00 2026-11-02T01:30:00-05:00"},
		{"midnight is skipped", `{"frequency":"daily","time":"00:00","timezone":"America/Santiago"}`, "2026-09-05T12:00:00Z",
			"2026-09-06T01:00:00-03:00 2026-09-07T00:00:00-03:00"},
		{"a whole day is skipped", `{"frequency":"daily","time":"09:00","timezone":"Pacific/Apia"}`, "2011-12-29T00:00:00Z",
			"2011-12-29T09:00:00-10:00 2011-12-31T00:00:00+14:00 2011-12-31T09:00:00+14:00"},

		{"cron on working days", `{"frequency":"cron","cron":"15 9 * * mon-fri"}`, "2026-01-02T10:00:00Z",
			"2026-01-05T09:15:00Z 2026-01-06T09:15:00Z"},
		{"cron steps and lists", `{"frequency":"cron","cron":"0 8-18/5,23 * * *"}`, "2026-01-01T00:00:00Z",
			"2026-01-01T08:00:00Z 2026-01-01T13:00:00Z 2026-01-01T18:00:00Z 2026-01-01T23:00:00Z 2026-01-02T08:00:00Z"},
		{"cron day or weekday, 7 is Sunday", `{"frequency":"cron","cron":"0 0 13 * 7"}`, "2026-01-05T00:00:00Z",
			"2026-01-11T00:00:00Z 2026-01-13T00:00:00Z 2026-01-18T00:00:00Z"},
		{"cron over eight years", `{"frequency":"cron","cron":"0 0 29 feb *"}`, "2096-02-29T00:00:00Z", "2104-02-29T00:00:00Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			after := moment(t, tc.after)
			s, err := ParseSchedule(json.RawMessage(tc.config), after)
			if err != nil {
				t.Fatal(err)
			}
			want := strings.Fields(tc.want)
			previous := after
			for i, run := range s.NextRuns(after, len(want)) {
				if got := run.Format(time.RFC3339); got != want[i] {
					t.Errorf("run %d = %s, want %s", i, got, want[i])
				}
				// Looking back finds the same due times.
				if latest, ok := s.Latest(previous, run); !ok || !latest.Equal(run) {
					t.Errorf("latest at %s = %s, %v", want[i], latest, ok)
				}
				if latest, ok := s.Latest(previous, run.Add(-time.Second)); ok {
					t.Errorf("latest before %s = %s, want none", want[i], latest)
				}
				previous = run
			}
		})
	}
}

// Scans every minute over both clock changes: each day runs exactly once.
func TestScheduleOncePerDayOverClockChanges(t *testing.T) {
	for _, start := range []string{"2026-03-27T00:00:00Z", "2026-10-23T00:00:00Z"} {
		for _, at := range []string{"01:59", "02:00", "02:30", "03:00"} {
			now := moment(t, start)
			s, err := ParseSchedule(json.RawMessage(`{"frequency":"daily","timezone":"Europe/Berlin","time":"`+at+`"}`), now)
			if err != nil {
				t.Fatal(err)
			}
			since, end := now, now.AddDate(0, 0, 5)
			seen := map[time.Time]bool{}
			for ; now.Before(end); now = now.Add(time.Minute) {
				if due, ok := s.Latest(since, now); ok {
					seen[due] = true
				}
			}
			if len(seen) != 5 {
				t.Errorf("%s from %s: %d runs in 5 days: %v", at, start, len(seen), seen)
			}
		}
	}
}

func TestScheduleLatestAfterDowntime(t *testing.T) {
	since := moment(t, "2026-01-01T12:00:00Z")
	s, err := ParseSchedule(json.RawMessage(`{"frequency":"daily","time":"09:00"}`), since)
	if err != nil {
		t.Fatal(err)
	}
	if due, ok := s.Latest(since, moment(t, "2026-01-10T08:00:00Z")); !ok || !due.Equal(moment(t, "2026-01-09T09:00:00Z")) {
		t.Errorf("latest = %s, %v; want only 9 January", due, ok)
	}
	if due, ok := s.Latest(since, moment(t, "2026-01-02T08:59:59Z")); ok {
		t.Errorf("a run from before the rule was enabled: %s", due)
	}
}

func TestScheduleRefusals(t *testing.T) {
	for config, want := range map[string]string{
		``:                                     "frequency is required",
		`{"frequency":"yearly"}`:               "not one of daily",
		`{"frequency":"daily"}`:                "time of day",
		`{"frequency":"daily","time":"9:00"}`:  "time of day",
		`{"frequency":"daily","time":"25:00"}`: "time of day",
		`{"frequency":"daily","time":"09:00","timezone":"Mars/Base"}`: "IANA",
		`{"frequency":"daily","time":"09:00","timezone":"Local"}`:     "IANA",
		`{"frequency":"daily","time":"09:00","weekdays":["mon"]}`:     "belongs to frequency weekly",
		`{"frequency":"daily","time":"09:00","tz":"UTC"}`:             `unknown field "tz"`,
		`{"frequency":"weekly","time":"09:00"}`:                       "weekdays is required",
		`{"frequency":"weekly","time":"09:00","weekdays":["monday"]}`: `weekday "monday"`,
		`{"frequency":"monthly","time":"09:00"}`:                      "from 1 to 31",
		`{"frequency":"monthly","time":"09:00","day_of_month":32}`:    "from 1 to 31",
		`{"frequency":"cron","cron":"0 9 * *"}`:                       "five fields",
		`{"frequency":"cron","cron":"*/5 * * * *"}`:                   "at most once an hour",
		`{"frequency":"cron","cron":"0 24 * * *"}`:                    "from 0 to 23",
		`{"frequency":"cron","cron":"0 9-8 * * *"}`:                   "invalid range",
		`{"frequency":"cron","cron":"0 */0 * * *"}`:                   "invalid step",
		`{"frequency":"cron","cron":"0 9 0 * *"}`:                     "from 1 to 31",
		`{"frequency":"cron","cron":"0 9 30 2 *"}`:                    "never comes",
		`{"frequency":"cron","cron":"0 9 * * *","time":"09:00"}`:      "does not belong",
	} {
		if _, err := ParseSchedule(json.RawMessage(config), moment(t, "2026-01-01T00:00:00Z")); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", config, err, want)
		}
	}
}
