package tracker

import (
	"net/url"
	"testing"
)

func TestNormalizeProjectPriority(t *testing.T) {
	one, nine, neg := 1, 9, -1
	zero := 0
	if p, err := normalizeProjectPriority(nil); err != nil || p != nil {
		t.Fatalf("nil: %v %v", p, err)
	}
	if p, err := normalizeProjectPriority(&zero); err != nil || p != nil {
		t.Fatalf("0: %v %v", p, err)
	}
	if p, err := normalizeProjectPriority(&one); err != nil || p == nil || *p != 1 {
		t.Fatalf("1: %v %v", p, err)
	}
	for _, v := range []*int{&nine, &neg} {
		if _, err := normalizeProjectPriority(v); err == nil {
			t.Fatalf("%d accepted", *v)
		}
	}
}

func TestParseProjectFilterPriority(t *testing.T) {
	f, err := ParseProjectFilter(url.Values{"priority": {"0,2"}})
	if err != nil || len(f.Priorities) != 2 || f.Priorities[0] != 0 || f.Priorities[1] != 2 {
		t.Fatalf("%+v %v", f.Priorities, err)
	}
	for _, bad := range []string{"5", "x", "-1"} {
		if _, err := ParseProjectFilter(url.Values{"priority": {bad}}); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}
