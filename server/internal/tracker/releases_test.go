package tracker

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCommitNumbers(t *testing.T) {
	ns := newNumberSet(100)
	err := commitNumbers([]string{
		"fix ORB-12: crash", "feat(ORB-3): x\nrefs ORB-12 ORB-0 XORB-5 orb-7 HID-9 ORB-012", "ORB-1,ORB-2", "(ORB-4)",
	}, "ORB", ns)
	want := []int32{12, 3, 1, 2, 4}
	if err != nil || !slices.Equal(ns.list, want) {
		t.Fatalf("got %v (%v), want %v", ns.list, err, want)
	}
}

// A large body of distinct keys stops at the cap, fast.
func TestCommitNumbersCap(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 120000; i++ {
		b.WriteString("ORB-" + strconv.Itoa(i) + " ")
	}
	start := time.Now()
	ns := newNumberSet(500)
	if err := commitNumbers([]string{b.String()}, "ORB", ns); err == nil {
		t.Fatal("no error past the cap")
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v", d)
	}
	if len(ns.list) != 500 {
		t.Fatalf("list = %d", len(ns.list))
	}
}
