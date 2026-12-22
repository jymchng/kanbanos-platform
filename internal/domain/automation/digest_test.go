package automation

import (
	"testing"
	"time"
)

func at(hour, minute int) time.Time {
	return time.Date(2026, 12, 22, hour, minute, 0, 0, time.UTC)
}

func TestQuietHoursWindowBoundaries(t *testing.T) {
	overnight := QuietHours{Start: "22:00", End: "07:00"}
	cases := []struct {
		at   time.Time
		want bool
	}{
		{at(21, 59), false},
		{at(22, 0), true},
		{at(23, 30), true},
		{at(0, 0), true},
		{at(6, 59), true},
		{at(7, 0), false},
	}
	for _, tc := range cases {
		if got := overnight.Contains(tc.at); got != tc.want {
			t.Errorf("overnight.Contains(%s) = %v, want %v", tc.at.Format("15:04"), got, tc.want)
		}
	}

	daytime := QuietHours{Start: "09:00", End: "17:00"}
	if daytime.Contains(at(8, 59)) || !daytime.Contains(at(9, 0)) ||
		!daytime.Contains(at(16, 59)) || daytime.Contains(at(17, 0)) {
		t.Error("daytime window boundaries are wrong")
	}

	if (QuietHours{Start: "09:00", End: "09:00"}).Contains(at(9, 0)) {
		t.Error("an empty window must not be quiet")
	}
}

func TestDigestWindowBoundaries(t *testing.T) {
	lastHour := at(10, 59)
	if DigestDue(&lastHour, at(11, 0), DigestHourly) != true {
		t.Error("hourly digest must be due at the next hour")
	}
	lastThisHour := at(11, 0)
	if DigestDue(&lastThisHour, at(11, 59), DigestHourly) {
		t.Error("hourly digest must not repeat inside the same hour")
	}
	lastNight := time.Date(2026, 12, 21, 23, 59, 0, 0, time.UTC)
	if !DigestDue(&lastNight, at(0, 0), DigestDaily) {
		t.Error("daily digest must be due at the day boundary")
	}
	lastToday := at(0, 0)
	if DigestDue(&lastToday, at(23, 59), DigestDaily) {
		t.Error("daily digest must not repeat inside the same day")
	}
	if !DigestDue(nil, at(12, 0), DigestHourly) {
		t.Error("a first digest is due")
	}
	if DigestDue(nil, at(12, 0), "") {
		t.Error("no digest setting is never due")
	}
}
