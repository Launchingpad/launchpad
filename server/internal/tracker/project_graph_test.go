package tracker

import (
	"testing"
	"time"
)

func day(s string) time.Time { t, _ := time.Parse(time.DateOnly, s); return t }

func pt(date string, scope, started, done int64) GraphPoint {
	return GraphPoint{Date: date, ScopePoints: scope, StartedPoints: started, CompletedPoints: done}
}

func TestWeeklyCompleted(t *testing.T) {
	// 2026-11-02 is a Monday.
	pts := []GraphPoint{pt("2026-11-03", 10, 0, 0), pt("2026-11-06", 10, 0, 2), pt("2026-11-09", 10, 0, 5), pt("2026-11-10", 10, 0, 4)}
	w := weeklyCompleted(pts)
	if len(w) != 2 {
		t.Fatalf("weeks = %+v", w)
	}
	if w[0].WeekStart != "2026-11-02" || w[0].CompletedPoints != 2 || w[0].days != 3 {
		t.Fatalf("week 0 = %+v", w[0])
	}
	// The second week: from the last point of week 1 (2) to the last point (4).
	if w[1].WeekStart != "2026-11-09" || w[1].CompletedPoints != 2 || w[1].days != 4 {
		t.Fatalf("week 1 = %+v", w[1])
	}
	if got := weeklyCompleted(nil); got == nil || len(got) != 0 {
		t.Fatalf("empty = %v", got)
	}
	// Reopened work never makes a negative bar.
	w = weeklyCompleted([]GraphPoint{pt("2026-11-02", 5, 0, 4), pt("2026-11-03", 5, 0, 1)})
	if w[0].CompletedPoints != 0 {
		t.Fatalf("negative bar: %+v", w)
	}
}

func TestPredict(t *testing.T) {
	today := day("2026-11-20")
	// Under 7 days of data.
	p := []GraphPoint{pt("2026-11-15", 20, 0, 0), pt("2026-11-20", 20, 0, 5)}
	if got := predict(p, weeklyCompleted(p), today); got.Status != PredictionNotEnoughData {
		t.Fatalf("short: %+v", got)
	}
	// Two weeks: 4 then 8 points; the weights 1 and 2 give a velocity of 20/3.
	p = []GraphPoint{pt("2026-11-02", 40, 0, 0), pt("2026-11-08", 40, 4, 4), pt("2026-11-09", 40, 4, 4), pt("2026-11-15", 40, 8, 12)}
	w := weeklyCompleted(p)
	got := predict(p, w, today)
	if got.Status != PredictionReady || got.Velocity == nil || got.RemainingPoints == nil {
		t.Fatalf("ready: %+v", got)
	}
	// remaining = 40 - 12 - 0.25*8 = 26.
	if *got.RemainingPoints != 26 {
		t.Fatalf("remaining = %v", *got.RemainingPoints)
	}
	if !(*got.Optimistic < *got.Expected && *got.Expected < *got.Pessimistic) {
		t.Fatalf("dates not ordered: %v %v %v", *got.Optimistic, *got.Expected, *got.Pessimistic)
	}
	// Recent weeks weigh more: the same totals in the opposite order give a lower velocity.
	q := []GraphPoint{pt("2026-11-02", 40, 0, 0), pt("2026-11-08", 40, 4, 8), pt("2026-11-09", 40, 4, 8), pt("2026-11-15", 40, 8, 12)}
	slow := predict(q, weeklyCompleted(q), today)
	if !(*slow.Velocity < *got.Velocity) {
		t.Fatalf("velocity %v should be below %v", *slow.Velocity, *got.Velocity)
	}
	// Nothing done in the window.
	z := []GraphPoint{pt("2026-11-02", 10, 0, 0), pt("2026-11-12", 10, 0, 0)}
	if got := predict(z, weeklyCompleted(z), today); got.Status != PredictionNoVelocity {
		t.Fatalf("no velocity: %+v", got)
	}
	// Done.
	d := []GraphPoint{pt("2026-11-02", 10, 0, 0), pt("2026-11-12", 10, 0, 10)}
	if got := predict(d, weeklyCompleted(d), today); got.Status != PredictionComplete {
		t.Fatalf("complete: %+v", got)
	}
}

func TestPredictIgnoresShortWeeks(t *testing.T) {
	today := day("2026-11-20")
	base := []GraphPoint{pt("2026-11-02", 40, 0, 0), pt("2026-11-08", 40, 4, 4), pt("2026-11-09", 40, 4, 4), pt("2026-11-15", 40, 8, 12)}
	want := predict(base, weeklyCompleted(base), today)
	// Monday morning: one new day, a burst of completions. The newest week has 1 day of data and is left out.
	mon := append(append([]GraphPoint{}, base...), pt("2026-11-16", 40, 8, 20))
	got := predict(mon, weeklyCompleted(mon), today)
	if got.Velocity == nil || *got.Velocity != *want.Velocity {
		t.Fatalf("velocity swung: %v -> %v", *want.Velocity, got.Velocity)
	}
}

func TestLocalDateZones(t *testing.T) {
	akl, err := time.LoadLocation("Pacific/Auckland")
	if err != nil {
		t.Fatal(err)
	}
	ny, _ := time.LoadLocation("America/New_York")
	// 2026-11-02 20:00 UTC is already 3 November in Auckland, still 2 November in New York.
	now := time.Date(2026, 11, 2, 20, 0, 0, 0, time.UTC)
	if got := localDate(now, akl).Format(time.DateOnly); got != "2026-11-03" {
		t.Fatalf("auckland = %s", got)
	}
	if got := localDate(now, ny).Format(time.DateOnly); got != "2026-11-02" {
		t.Fatalf("new york = %s", got)
	}
	// The DST change (New York fell back on 2026-11-01): the date is the wall-clock date.
	if got := localDate(time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC), ny).Format(time.DateOnly); got != "2026-11-01" {
		t.Fatalf("dst = %s", got)
	}
}
