package tracker

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/dbq"
)

// computeCapacity is pure: the clock comes in as an argument.
func TestComputeCapacity(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 14)
	done := end
	id := uuid.New()
	row := func(mod func(*dbq.GetCycleCapacityRow)) dbq.GetCycleCapacityRow {
		r := dbq.GetCycleCapacityRow{StartsAt: start, EndsAt: end,
			PlannedCount: 4, PlannedPoints: 20, HistoryCycles: 3, HistoryCount: 12, HistoryPoints: 60}
		if mod != nil {
			mod(&r)
		}
		return r
	}
	before, during, after := start.Add(-time.Hour), start.Add(time.Hour), end.Add(time.Hour)
	f := func(v float64) *float64 { return &v }
	cases := []struct {
		name    string
		r       dbq.GetCycleCapacityRow
		now     time.Time
		status  string
		unit    string
		planned int64
		vel     *float64
		rem     *float64
		verdict string
	}{
		{"fits under", row(nil), before, "upcoming", "points", 20, f(20), f(0), CapacityFits}, // 60/3 = 20: boundary fits
		{"over by one", row(func(r *dbq.GetCycleCapacityRow) { r.PlannedPoints = 21 }), before, "upcoming", "points", 21, f(20), f(-1), CapacityOver},
		{"well under", row(func(r *dbq.GetCycleCapacityRow) { r.PlannedPoints = 5 }), during, "active", "points", 5, f(20), f(15), CapacityFits},
		{"no history", row(func(r *dbq.GetCycleCapacityRow) { r.HistoryCycles, r.HistoryPoints, r.HistoryCount = 0, 0, 0 }), before, "upcoming", "points", 20, nil, nil, CapacityUnknown},
		{"one cycle of history", row(func(r *dbq.GetCycleCapacityRow) { r.HistoryCycles, r.HistoryPoints = 1, 19 }), before, "upcoming", "points", 20, f(19), f(-1), CapacityOver},
		{"no estimates uses issues", row(func(r *dbq.GetCycleCapacityRow) { r.PlannedPoints, r.HistoryPoints = 0, 0 }), before, "upcoming", "issues", 4, f(4), f(0), CapacityFits},
		{"history has no points: issues", row(func(r *dbq.GetCycleCapacityRow) { r.HistoryPoints = 0 }), before, "upcoming", "issues", 4, f(4), f(0), CapacityFits},
		{"average is exact at the boundary", row(func(r *dbq.GetCycleCapacityRow) { r.PlannedPoints, r.HistoryPoints = 20, 61 }), before, "upcoming", "points", 20, f(20.3), f(0.3), CapacityFits},
		{"zero velocity with load", row(func(r *dbq.GetCycleCapacityRow) { r.PlannedPoints, r.HistoryPoints, r.HistoryCount = 0, 0, 0 }), before, "upcoming", "issues", 4, f(0), f(-4), CapacityOver},
		{"ended cycle is completed", row(nil), after, "completed", "points", 20, f(20), f(0), CapacityUnknown},
		{"completed_at set", row(func(r *dbq.GetCycleCapacityRow) { r.CompletedAt = &done }), during, "completed", "points", 20, f(20), f(0), CapacityUnknown},
		{"end is exclusive", row(nil), end, "completed", "points", 20, f(20), f(0), CapacityUnknown},
		{"start is inclusive", row(nil), start, "active", "points", 20, f(20), f(0), CapacityFits},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := computeCapacity(id, tc.r, tc.now)
			if got.Status != tc.status || got.Unit != tc.unit || got.Planned != tc.planned || got.Verdict != tc.verdict {
				t.Fatalf("got %+v", got)
			}
			if (got.Velocity == nil) != (tc.vel == nil) || (tc.vel != nil && *got.Velocity != *tc.vel) {
				t.Fatalf("velocity %v, want %v", got.Velocity, tc.vel)
			}
			if (got.Remaining == nil) != (tc.rem == nil) || (tc.rem != nil && *got.Remaining != *tc.rem) {
				t.Fatalf("remaining %v, want %v", got.Remaining, tc.rem)
			}
		})
	}
}
