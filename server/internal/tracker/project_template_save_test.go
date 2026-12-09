package tracker

import (
	"testing"
	"time"
)

// LAUN-380 (decisions-T142): day offsets from the base day.
func TestPtDayOffset(t *testing.T) {
	day := func(y int, m time.Month, d int) *time.Time {
		v := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		return &v
	}
	base := *day(2026, time.March, 28)
	over := base.AddDate(0, 0, maxOffsetDays+1)
	limit := base.AddDate(0, 0, maxOffsetDays)
	before := *day(2026, time.March, 27)
	later := base.Add(13 * time.Hour) // the same calendar day, later
	cases := []struct {
		name string
		d    *time.Time
		want int // -1: nil
	}{
		{"nil", nil, -1},
		{"same day", &base, 0},
		{"same day later", &later, 0},
		{"before the base day", &before, -1},
		{"across the March clock change", day(2026, time.March, 30), 2},
		{"at the limit", &limit, maxOffsetDays},
		{"past the limit", &over, -1},
	}
	for _, c := range cases {
		got := ptDayOffset(base, c.d)
		switch {
		case c.want < 0 && got != nil:
			t.Fatalf("%s: got %d, want nil", c.name, *got)
		case c.want >= 0 && (got == nil || *got != c.want):
			t.Fatalf("%s: got %v, want %d", c.name, got, c.want)
		}
	}
}
