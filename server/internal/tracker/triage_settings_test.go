package tracker

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// pickOnDuty is a pure function of the clock (LAUN-283, decisions-T106 #5).
func TestPickOnDuty(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	list := []uuid.UUID{a, b, c}
	at := func(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, time.UTC) }

	if got := pickOnDuty(nil, TriageRotationWeek, at(2026, 11, 20, 12)); len(got) != 0 {
		t.Fatalf("an empty list has nobody on duty, got %v", got)
	}
	if got := pickOnDuty(list, TriageRotationNone, at(2026, 11, 20, 12)); len(got) != 3 || got[0] != a {
		t.Fatalf("none: all in order, got %v", got)
	}
	// Day: consecutive UTC days walk the list; midnight is the boundary.
	d1 := pickOnDuty(list, TriageRotationDay, at(2026, 11, 20, 0))
	d2 := pickOnDuty(list, TriageRotationDay, at(2026, 11, 20, 23))
	d3 := pickOnDuty(list, TriageRotationDay, at(2026, 11, 21, 0))
	d4 := pickOnDuty(list, TriageRotationDay, at(2026, 11, 23, 0)) // three days later: the same person
	if len(d1) != 1 || d1[0] != d2[0] || d3[0] == d1[0] || d4[0] != d1[0] {
		t.Fatalf("day rotation: %v %v %v %v", d1, d2, d3, d4)
	}
	// Week: Monday 00:00 UTC is the boundary. 2026-11-16 is a Monday.
	w1 := pickOnDuty(list, TriageRotationWeek, at(2026, 11, 16, 0))
	w2 := pickOnDuty(list, TriageRotationWeek, at(2026, 11, 22, 23)) // Sunday night, same week
	w3 := pickOnDuty(list, TriageRotationWeek, at(2026, 11, 23, 0))  // next Monday
	w4 := pickOnDuty(list, TriageRotationWeek, at(2026, 11, 15, 23)) // the Sunday before
	if w1[0] != w2[0] || w3[0] == w1[0] || w4[0] == w1[0] {
		t.Fatalf("week rotation: %v %v %v %v", w1, w2, w3, w4)
	}
	// Three weeks later the list wraps.
	if w5 := pickOnDuty(list, TriageRotationWeek, at(2026, 12, 7, 0)); w5[0] != w1[0] {
		t.Fatalf("the rotation did not wrap: %v", w5)
	}
	// One person: always them.
	if got := pickOnDuty(list[:1], TriageRotationDay, at(2026, 5, 5, 5)); got[0] != a {
		t.Fatal("one person is always on duty")
	}
}
