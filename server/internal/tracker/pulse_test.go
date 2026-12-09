package tracker

import (
	"testing"
	"time"
)

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestPulseDueAtOrBefore(t *testing.T) {
	utc := time.UTC
	london := mustZone(t, "Europe/London")
	at := func(l *time.Location, y int, m time.Month, d, h int) time.Time {
		return time.Date(y, m, d, h, 0, 0, 0, l)
	}
	cases := []struct {
		name         string
		loc          *time.Location
		now          time.Time
		due, daily   time.Time
		weekly       *time.Time
		weeklyWanted bool
		hour         int // 0 means the default 8
	}{
		{name: "winter weekday", loc: london, now: at(utc, 2026, 11, 11, 12), due: at(utc, 2026, 11, 11, 8), daily: at(utc, 2026, 11, 10, 8)},
		{name: "winter Monday covers the weekend and the week", loc: london, now: at(utc, 2026, 11, 9, 8),
			due: at(utc, 2026, 11, 9, 8), daily: at(utc, 2026, 11, 6, 8), weekly: pulsePtr(at(utc, 2026, 11, 2, 8)), weeklyWanted: true},
		{name: "Sunday belongs to Friday", loc: utc, now: at(utc, 2026, 11, 8, 20), due: at(utc, 2026, 11, 6, 8), daily: at(utc, 2026, 11, 5, 8)},
		{name: "before 08:00 is yesterday", loc: utc, now: at(utc, 2026, 11, 11, 7), due: at(utc, 2026, 11, 10, 8), daily: at(utc, 2026, 11, 9, 8)},
		// Spring forward Sun 2026-03-29: Monday 08:00 BST is 07:00 UTC; Friday was still GMT.
		{name: "Monday after spring forward", loc: london, now: at(utc, 2026, 3, 30, 7),
			due: at(london, 2026, 3, 30, 8), daily: at(london, 2026, 3, 27, 8), weekly: pulsePtr(at(london, 2026, 3, 23, 8)), weeklyWanted: true},
		{name: "Monday before 07:00 UTC is still Friday after spring forward", loc: london, now: at(utc, 2026, 3, 30, 6),
			due: at(london, 2026, 3, 27, 8), daily: at(london, 2026, 3, 26, 8)},
		// Fall back Sun 2026-10-25: Monday 08:00 GMT is 08:00 UTC; Friday was BST (07:00 UTC).
		{name: "Monday after fall back", loc: london, now: at(utc, 2026, 10, 26, 8),
			due: at(london, 2026, 10, 26, 8), daily: at(london, 2026, 10, 23, 8), weekly: pulsePtr(at(london, 2026, 10, 19, 8)), weeklyWanted: true},
		{name: "hour 17: before 17:00 is yesterday", loc: utc, hour: 17, now: at(utc, 2026, 11, 11, 12), due: at(utc, 2026, 11, 10, 17), daily: at(utc, 2026, 11, 9, 17)},
		{name: "hour 17: after 17:00 is today", loc: utc, hour: 17, now: at(utc, 2026, 11, 11, 18), due: at(utc, 2026, 11, 11, 17), daily: at(utc, 2026, 11, 10, 17)},
	}
	for _, c := range cases {
		got := pulseDueAtOrBefore(c.loc, c.now, pulseHourOr(c.hour))
		if !got.At.Equal(c.due) || !got.DailySince.Equal(c.daily) {
			t.Errorf("%s: due %v daily %v, want %v %v", c.name, got.At.UTC(), got.DailySince.UTC(), c.due.UTC(), c.daily.UTC())
		}
		if (got.WeeklySince != nil) != c.weeklyWanted || (c.weeklyWanted && !got.WeeklySince.Equal(*c.weekly)) {
			t.Errorf("%s: weekly %v, want %v", c.name, got.WeeklySince, c.weekly)
		}
	}
}

func pulsePtr(t time.Time) *time.Time { return &t }

func pulseHourOr(h int) int {
	if h == 0 {
		return pulseDefaultHour
	}
	return h
}

// Hour 0 is a valid hour (pulseHourOr maps 0 to the default in the table above, so it is tested directly).
func TestPulseDueAtOrBefore_HourZero(t *testing.T) {
	utc := time.UTC
	at := func(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, utc) }
	got := pulseDueAtOrBefore(utc, at(2026, 11, 11, 12), 0)
	if !got.At.Equal(at(2026, 11, 11, 0)) || !got.DailySince.Equal(at(2026, 11, 10, 0)) {
		t.Errorf("due %v daily %v", got.At, got.DailySince)
	}
	// At 00:00 sharp the due time is now; one minute before it is yesterday.
	if got := pulseDueAtOrBefore(utc, at(2026, 11, 11, 0), 0); !got.At.Equal(at(2026, 11, 11, 0)) {
		t.Errorf("at 00:00: %v", got.At)
	}
	if got := pulseDueAtOrBefore(utc, at(2026, 11, 11, 0).Add(-time.Minute), 0); !got.At.Equal(at(2026, 11, 10, 0)) {
		t.Errorf("before 00:00: %v", got.At)
	}
}

// Hour 2 in the week of the London spring-forward (Sunday 2026-03-29): the
// Monday due time is 02:00 BST, Friday's was 02:00 GMT.
func TestPulseDueAtOrBefore_HourTwoSpringForward(t *testing.T) {
	london := mustZone(t, "Europe/London")
	at := func(d, h int) time.Time { return time.Date(2026, 3, d, h, 0, 0, 0, london) }
	got := pulseDueAtOrBefore(london, time.Date(2026, 3, 30, 3, 0, 0, 0, time.UTC), 2) // 04:00 BST
	if !got.At.Equal(at(30, 2)) || !got.DailySince.Equal(at(27, 2)) {
		t.Fatalf("due %v daily %v", got.At, got.DailySince)
	}
	if got.WeeklySince == nil || !got.WeeklySince.Equal(at(23, 2)) {
		t.Fatalf("weekly %v", got.WeeklySince)
	}
}
