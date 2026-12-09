package tracker

import (
	"testing"
	"time"
)

func d(y int, m time.Month, day int) time.Time { return time.Date(y, m, day, 0, 0, 0, 0, time.UTC) }

func TestNextRecurrence(t *testing.T) {
	lon, err := LoadZone("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	ny, _ := LoadZone("America/New_York")
	at := func(loc *time.Location, y int, m time.Month, day, h, mi int) time.Time {
		return time.Date(y, m, day, h, mi, 0, 0, loc)
	}
	for _, tc := range []struct {
		name     string
		start    time.Time
		freq     string
		interval int
		loc      *time.Location
		after    time.Time
		want     time.Time
	}{
		{"daily, after 00:01 today: tomorrow", d(2026, 11, 1), RecurDaily, 1, lon, at(lon, 2026, 11, 20, 10, 0), at(lon, 2026, 11, 21, 0, 1)},
		{"daily, before 00:01 today: today", d(2026, 11, 1), RecurDaily, 1, lon, at(lon, 2026, 11, 20, 0, 0), at(lon, 2026, 11, 20, 0, 1)},
		{"exactly at the due time: the next one", d(2026, 11, 1), RecurDaily, 1, lon, at(lon, 2026, 11, 20, 0, 1), at(lon, 2026, 11, 21, 0, 1)},
		{"start in the future", d(2026, 12, 25), RecurDaily, 1, lon, at(lon, 2026, 11, 20, 10, 0), at(lon, 2026, 12, 25, 0, 1)},
		{"custom: every 3 days from the 1st", d(2026, 11, 1), RecurDaily, 3, lon, at(lon, 2026, 11, 20, 10, 0), at(lon, 2026, 11, 22, 0, 1)},
		{"weekly keeps the start weekday", d(2026, 11, 2), RecurWeekly, 1, lon, at(lon, 2026, 11, 20, 10, 0), at(lon, 2026, 11, 23, 0, 1)},
		{"every 2 weeks", d(2026, 11, 2), RecurWeekly, 2, lon, at(lon, 2026, 11, 20, 10, 0), at(lon, 2026, 11, 30, 0, 1)},
		{"monthly keeps the day", d(2026, 1, 15), RecurMonthly, 1, lon, at(lon, 2026, 11, 20, 10, 0), at(lon, 2026, 12, 15, 0, 1)},
		{"monthly 31st clamps to Feb 28", d(2026, 1, 31), RecurMonthly, 1, lon, at(lon, 2026, 2, 1, 10, 0), at(lon, 2026, 2, 28, 0, 1)},
		{"monthly 31st is back on Mar 31", d(2026, 1, 31), RecurMonthly, 1, lon, at(lon, 2026, 3, 1, 10, 0), at(lon, 2026, 3, 31, 0, 1)},
		{"monthly leap year", d(2027, 12, 31), RecurMonthly, 2, lon, at(lon, 2028, 1, 1, 10, 0), at(lon, 2028, 2, 29, 0, 1)},
		{"the time zone sets the instant", d(2026, 11, 1), RecurDaily, 1, ny, at(ny, 2026, 11, 20, 10, 0), at(ny, 2026, 11, 21, 0, 1)},
		{"a long gap jumps to the first due time after now", d(2020, 1, 1), RecurMonthly, 1, lon, at(lon, 2026, 11, 20, 10, 0), at(lon, 2026, 12, 1, 0, 1)},
	} {
		got := nextRecurrence(tc.start, tc.freq, tc.interval, tc.loc, tc.after)
		if !got.Equal(tc.want) {
			t.Errorf("%s: got %s, want %s", tc.name, got.In(tc.loc), tc.want)
		}
	}
	// DST: 00:01 local is one instant in summer and another in winter.
	s := nextRecurrence(d(2026, 7, 1), RecurDaily, 1, lon, at(lon, 2026, 7, 1, 12, 0))
	w := nextRecurrence(d(2026, 12, 1), RecurDaily, 1, lon, at(lon, 2026, 12, 1, 12, 0))
	if s.UTC().Hour() != 23 || w.UTC().Hour() != 0 {
		t.Errorf("DST: summer %s, winter %s", s.UTC(), w.UTC())
	}
}

func TestValidateRecurFrequency(t *testing.T) {
	for _, tc := range []struct {
		f  string
		n  int
		ok bool
	}{{"daily", 1, true}, {"daily", 365, true}, {"daily", 366, false}, {"weekly", 52, true}, {"weekly", 53, false},
		{"monthly", 12, true}, {"monthly", 13, false}, {"monthly", 0, false}, {"yearly", 1, false}, {"", 1, false}} {
		if err := validateRecurFrequency(tc.f, tc.n); (err == nil) != tc.ok {
			t.Errorf("%s/%d: err %v", tc.f, tc.n, err)
		}
	}
}

func TestNextRecurrenceAtOptions(t *testing.T) {
	lon, _ := LoadZone("Europe/London")
	at := func(y int, m time.Month, day, h, mi int) time.Time { return time.Date(y, m, day, h, mi, 0, 0, lon) }
	mon, wed, fri := int16(1), int16(4), int16(16)
	for _, tc := range []struct {
		name     string
		start    time.Time
		freq     string
		interval int
		days     int16
		minute   int
		after    time.Time
		want     time.Time
	}{
		{"run time 09:30, before it today", d(2026, 11, 1), RecurDaily, 1, 0, 9*60 + 30, at(2026, 11, 20, 8, 0), at(2026, 11, 20, 9, 30)},
		{"run time 09:30, after it today", d(2026, 11, 1), RecurDaily, 1, 0, 9*60 + 30, at(2026, 11, 20, 10, 0), at(2026, 11, 21, 9, 30)},
		{"Mon Wed Fri, from a Friday", d(2026, 11, 1), RecurWeekly, 1, mon | wed | fri, 1, at(2026, 11, 20, 10, 0), at(2026, 11, 23, 0, 1)},
		{"Mon Wed Fri, from a Monday", d(2026, 11, 1), RecurWeekly, 1, mon | wed | fri, 1, at(2026, 11, 23, 10, 0), at(2026, 11, 25, 0, 1)},
		{"Mon and Wed every 2 weeks skips the odd week", d(2026, 11, 2), RecurWeekly, 2, mon | wed, 1, at(2026, 11, 4, 10, 0), at(2026, 11, 16, 0, 1)},
		{"a set never fires before the start date", d(2026, 12, 2), RecurWeekly, 1, mon, 1, at(2026, 11, 20, 10, 0), at(2026, 12, 7, 0, 1)},
		{"the start week counts from its Monday", d(2026, 11, 4), RecurWeekly, 2, mon | wed, 1, at(2026, 11, 4, 12, 0), at(2026, 11, 16, 0, 1)},
	} {
		got := nextRecurrenceAt(tc.start, tc.freq, tc.interval, tc.days, tc.minute, lon, tc.after)
		if !got.Equal(tc.want) {
			t.Errorf("%s: got %s, want %s", tc.name, got.In(lon), tc.want)
		}
	}
}

func TestWeekdayMaskAndRunTime(t *testing.T) {
	m, err := weekdayMask(RecurWeekly, []int{1, 3, 7})
	if err != nil || m != 1|4|64 {
		t.Fatalf("mask %d %v", m, err)
	}
	if got := weekdayList(m); len(got) != 3 || got[0] != 1 || got[1] != 3 || got[2] != 7 {
		t.Fatalf("list %v", got)
	}
	if _, err := weekdayMask(RecurDaily, []int{1}); err == nil {
		t.Error("weekdays on a daily schedule")
	}
	if _, err := weekdayMask(RecurWeekly, []int{0}); err == nil {
		t.Error("weekday 0")
	}
	if _, err := weekdayMask(RecurWeekly, []int{8}); err == nil {
		t.Error("weekday 8")
	}
	for s, want := range map[string]int16{"00:00": 0, "00:01": 1, "09:30": 570, "23:59": 1439} {
		if got, err := parseRunTime(s); err != nil || got != want {
			t.Errorf("%s: %d %v", s, got, err)
		}
	}
	for _, s := range []string{"", "24:00", "9:30", "09:60", "abc"} {
		if _, err := parseRunTime(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}
