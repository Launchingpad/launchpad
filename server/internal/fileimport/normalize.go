package fileimport

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// Priority turns a priority cell into 0 (none) to 4 (low). ok is false for a
// value it does not know (the importer then uses 0 and counts it).
func Priority(s string) (p int, ok bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "", "none", "no priority", "unprioritized", "unprioritised", "0":
		return 0, true
	case "urgent", "highest", "critical", "blocker", "p0", "1":
		return 1, true
	case "high", "major", "p1", "2":
		return 2, true
	case "medium", "normal", "moderate", "p2", "3":
		return 3, true
	case "low", "minor", "lowest", "trivial", "p3", "p4", "4":
		return 4, true
	}
	return 0, false
}

// StateType maps a status word to a workflow state type, by a fixed table.
func StateType(s string) (string, bool) {
	switch strings.ToLower(strings.Join(strings.Fields(s), " ")) {
	case "backlog", "icebox", "triage":
		return "backlog", true
	case "to do", "todo", "open", "new", "reopened", "selected for development", "ready", "ready for development":
		return "unstarted", true
	case "in progress", "doing", "started", "in development", "in review", "review", "in testing", "testing", "in qa":
		return "started", true
	case "done", "closed", "resolved", "complete", "completed", "finished", "fixed", "released":
		return "completed", true
	case "canceled", "cancelled", "won't do", "wont do", "will not do", "rejected", "duplicate", "obsolete", "declined":
		return "canceled", true
	}
	return "", false
}

var dueLayouts = []string{
	"2006-01-02", "2006-01-02T15:04:05Z07:00", "2006-01-02 15:04:05", "2006-01-02 15:04",
	"2006-01-02T15:04:05.999999999Z07:00", "2006-01-02T15:04:05.999999999Z0700", "2006-01-02T15:04:05Z0700",
	"02/Jan/06 3:04 PM", "02/Jan/06 15:04", "2/Jan/06 3:04 PM", "02/Jan/06", "2/Jan/06",
	"02/Jan/2006", "2/Jan/2006", "02-Jan-06", "2 Jan 2006", "Jan 2, 2006", "2006/01/02",
}

// Date orders (LAUN-385): how a numeric date such as 03/04/2025 is read. Auto
// reads only the layouts above, where no number is ambiguous; a numeric day
// and month need an explicit order, because guessing would write a wrong date.
const (
	DateAuto = "auto"
	DateDMY  = "dmy"
	DateMDY  = "mdy"
)

// ValidDateOrder reports whether s is a date order the options may carry.
func ValidDateOrder(s string) bool { return s == "" || s == DateAuto || s == DateDMY || s == DateMDY }

func orderLayouts(order string) []string {
	var dates []string
	switch order {
	case DateDMY:
		dates = []string{"02/01/2006", "2/1/2006", "02-01-2006", "2-1-2006", "02.01.2006", "2.1.2006", "02/01/06", "2/1/06"}
	case DateMDY:
		dates = []string{"01/02/2006", "1/2/2006", "01-02-2006", "1-2-2006", "01/02/06", "1/2/06"}
	default:
		return nil
	}
	out := append([]string{}, dates...)
	for _, d := range dates {
		out = append(out, d+" 15:04:05", d+" 15:04", d+" 3:04 PM", d+" 3:04:05 PM")
	}
	return out
}

// Timestamp reads a date or a date with a time, as UTC when the text names no
// zone. Only the year range 1970 to 2200 is accepted. An empty cell is
// (zero, false). order is a date order ("", auto, dmy or mdy).
func Timestamp(s, order string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 64 {
		return time.Time{}, false
	}
	for _, l := range append(append([]string{}, dueLayouts...), orderLayouts(order)...) {
		if t, err := time.Parse(l, s); err == nil {
			if y := t.Year(); y < 1970 || y > 2200 {
				return time.Time{}, false
			}
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// DueDate reads a due date as YYYY-MM-DD with the automatic layouts.
func DueDate(s string) (string, bool) { return DueDateOrder(s, "") }

// DueDateOrder reads a due date as YYYY-MM-DD. An empty cell is ("", true); a
// value no layout reads is ("", false). Only the date part is kept (the date
// as written, not shifted to UTC).
func DueDateOrder(s, order string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	for _, l := range append(append([]string{}, dueLayouts...), orderLayouts(order)...) {
		if t, err := time.Parse(l, s); err == nil {
			if y := t.Year(); y < 1970 || y > 2200 {
				return "", false
			}
			return t.Format("2006-01-02"), true
		}
	}
	return "", false
}

// Estimate reads whole points, 0 to 1000 (fractions are rounded). An empty
// cell is (nil, true).
func Estimate(s string) (*int32, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, true
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || f < 0 || f > 1000 {
		return nil, false
	}
	v := int32(math.Round(f))
	return &v, true
}
