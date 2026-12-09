package tracker

import (
	"testing"
	"time"
)

// decisions-T80 #8: calendar months, the month end clamped.
func TestSubMonths(t *testing.T) {
	d := func(y int, m time.Month, day int) time.Time { return time.Date(y, m, day, 12, 30, 0, 0, time.UTC) }
	for _, c := range []struct {
		in   time.Time
		n    int
		want time.Time
	}{
		{d(2026, 3, 31), 1, d(2026, 2, 28)},
		{d(2028, 3, 31), 1, d(2028, 2, 29)},
		{d(2026, 5, 31), 3, d(2026, 2, 28)},
		{d(2026, 8, 31), 1, d(2026, 7, 31)},
		{d(2026, 1, 15), 3, d(2025, 10, 15)},
		{d(2026, 3, 31), 12, d(2025, 3, 31)},
		{d(2024, 2, 29), 12, d(2023, 2, 28)},
	} {
		if got := subMonths(c.in, c.n); !got.Equal(c.want) {
			t.Errorf("subMonths(%s, %d) = %s, want %s", c.in.Format(time.DateOnly), c.n, got.Format(time.DateOnly), c.want.Format(time.DateOnly))
		}
	}
}
