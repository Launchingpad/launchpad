package tracker

import (
	"slices"
	"strings"
	"testing"
)

// LAUN-287 (decisions-T110): the field rules of customers and requests.

func TestNormalizeDomains(t *testing.T) {
	got, err := normalizeDomains([]string{" ACME.com ", "acme.com", "sub.acme.io"})
	if err != nil || !slices.Equal(got, []string{"acme.com", "sub.acme.io"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	for _, bad := range []string{"", "acme", "https://acme.com", "acme.com/x", "a b.com", "-a.com", "a..com", "acme.com:80"} {
		if _, err := normalizeDomains([]string{bad}); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	many := make([]string, 11)
	for i := range many {
		many[i] = string(rune('a'+i)) + ".example.com"
	}
	if _, err := normalizeDomains(many); err == nil {
		t.Error("11 domains were accepted")
	}
}

func TestNormalizeSourceURL(t *testing.T) {
	if u, err := normalizeSourceURL(" https://support.example.com/t/1 "); err != nil || u == nil || *u != "https://support.example.com/t/1" {
		t.Fatalf("got %v, %v", u, err)
	}
	if u, err := normalizeSourceURL(""); err != nil || u != nil {
		t.Fatalf("empty: %v, %v", u, err)
	}
	for _, bad := range []string{"javascript:alert(1)", "ftp://x.example.com", "//x.example.com", "https://", "https://user:pass@x.example.com/", "http://user@x.example.com", "not a url", "https://x.example.com/" + strings.Repeat("a", 2100)} {
		if _, err := normalizeSourceURL(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestNormalizeRequesterEmail(t *testing.T) {
	if e, err := normalizeRequesterEmail(" ann@example.com "); err != nil || e != "ann@example.com" {
		t.Fatalf("got %q, %v", e, err)
	}
	if e, err := normalizeRequesterEmail(""); err != nil || e != "" {
		t.Fatalf("empty: %q, %v", e, err)
	}
	for _, bad := range []string{"ann", "Ann <ann@example.com>", "ann@", "a b@example.com"} {
		if _, err := normalizeRequesterEmail(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestCustomerFieldLimits(t *testing.T) {
	if _, err := normalizeCustomerName(strings.Repeat("x", 121)); err == nil {
		t.Error("a 121 character name was accepted")
	}
	if _, err := normalizeCustomerName("  "); err == nil {
		t.Error("a blank name was accepted")
	}
	if _, err := normalizeTier(strings.Repeat("x", 41)); err == nil {
		t.Error("a 41 character tier was accepted")
	}
	if _, err := normalizeRequestBody(strings.Repeat("x", maxRequestBody+1)); err == nil {
		t.Error("an over-long request was accepted")
	}
	neg, big := int64(-1), maxRevenue+1
	if checkRevenue(&neg) == nil || checkRevenue(&big) == nil {
		t.Error("an out-of-range revenue was accepted")
	}
	if _, err := checkCustomerSize(&neg); err == nil {
		t.Error("a negative size was accepted")
	}
}

func TestPageArgsAndNextPage(t *testing.T) {
	lim, off, err := pageArgs(0, "", 500)
	if err != nil || lim != 500 || off != 0 {
		t.Fatalf("defaults %d %d %v", lim, off, err)
	}
	if _, _, err := pageArgs(501, "", 500); err == nil {
		t.Error("a limit over the maximum was accepted")
	}
	for _, c := range []string{"x", "-1", "99999999999"} {
		if _, _, err := pageArgs(1, c, 500); err == nil {
			t.Errorf("cursor %q was accepted", c)
		}
	}
	rows, next := nextPage([]int{1, 2, 3}, 2, 4)
	if len(rows) != 2 || next == nil || *next != "6" {
		t.Fatalf("next page %v %v", rows, next)
	}
	if rows, next := nextPage([]int{1, 2}, 2, 0); len(rows) != 2 || next != nil {
		t.Fatalf("last page %v %v", rows, next)
	}
}

func TestLikeEscape(t *testing.T) {
	if got := likeEscape.Replace(`50%_\x`); got != `50\%\_\\x` {
		t.Fatalf("got %q", got)
	}
}
