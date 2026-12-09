package calfeed

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

func sample() Cycle {
	return Cycle{
		ID: uuid.MustParse("01a1a5be-a694-73bb-aa6d-fe0aec98dc16"), Number: 7, Name: "Sprint",
		StartsAt: time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC), EndsAt: time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
		Updated: time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC), TeamKey: "LAUN", Timezone: "UTC", OrgSlug: "orb",
	}
}

func TestRenderFixedFields(t *testing.T) {
	got := string(Render([]Cycle{sample()}, "https://lp.example.com"))
	for _, want := range []string{
		"BEGIN:VCALENDAR\r\n", "VERSION:2.0\r\n", "UID:cycle-01a1a5be-a694-73bb-aa6d-fe0aec98dc16@launchpad\r\n",
		"DTSTART;VALUE=DATE:20261123\r\n", "DTEND;VALUE=DATE:20261207\r\n", "SUMMARY:LAUN cycle 7: Sprint\r\n",
		"DESCRIPTION:Cycle 7 of team LAUN.\r\n", "URL:https://lp.example.com/orb/team/LAUN/cycle/7\r\n",
		"DTSTAMP:20261101T100000Z\r\n", "END:VCALENDAR\r\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") || strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\r") {
		t.Error("a bare CR or LF")
	}
	if string(Render([]Cycle{sample()}, "https://lp.example.com")) != got {
		t.Error("output is not deterministic")
	}
	if strings.Contains(string(Render([]Cycle{sample()}, "")), "URL:") {
		t.Error("a URL with no base URL")
	}
}

func TestRenderEmptyIsValid(t *testing.T) {
	got := string(Render(nil, ""))
	if !strings.HasPrefix(got, "BEGIN:VCALENDAR\r\n") || !strings.HasSuffix(got, "END:VCALENDAR\r\n") || strings.Contains(got, "VEVENT") {
		t.Errorf("empty feed: %q", got)
	}
}

func TestNameInjection(t *testing.T) {
	for _, name := range []string{
		"x\r\nBEGIN:VEVENT\r\nSUMMARY:evil",
		"x\nEND:VCALENDAR\nBEGIN:VCALENDAR",
		"a;b,c\\d",
		"tab\there sep\u0085nel\x00nul\x7fdel",
		"\xff\xfe bad utf8",
	} {
		c := sample()
		c.Name = name
		out := string(Render([]Cycle{c}, "https://lp.example.com"))
		unfolded := strings.ReplaceAll(out, "\r\n ", "")
		if n := lineCount(unfolded, "BEGIN:VEVENT"); n != 1 {
			t.Errorf("%q: %d events", name, n)
		}
		if n := lineCount(unfolded, "BEGIN:VCALENDAR"); n != 1 {
			t.Errorf("%q: %d calendars", name, n)
		}
		for _, l := range strings.Split(strings.TrimSuffix(unfolded, "\r\n"), "\r\n") {
			if strings.ContainsAny(l, "\r\n\x00\x7f") {
				t.Errorf("%q: control character in line %q", name, l)
			}
			if !utf8.ValidString(l) {
				t.Errorf("%q: invalid UTF-8", name)
			}
		}
	}
	if got := escapeText("a;b,c\\d"); got != `a\;b\,c\\d` {
		t.Errorf("escape = %q", got)
	}
	if got := escapeText("one\r\ntwo"); got != "one two" {
		t.Errorf("newline = %q", got)
	}
}

func TestFoldAt75Octets(t *testing.T) {
	c := sample()
	// ASCII, then multi-byte runes that would straddle a fold point.
	for _, name := range []string{strings.Repeat("a", 300), strings.Repeat("é", 150), strings.Repeat("日本", 60), "x" + strings.Repeat("😀", 80)} {
		c.Name = name
		out := string(Render([]Cycle{c}, "https://lp.example.com"))
		for _, l := range strings.Split(strings.TrimSuffix(out, "\r\n"), "\r\n") {
			if len(l) > 75 {
				t.Errorf("a line of %d octets: %q", len(l), l)
			}
			if !utf8.ValidString(l) {
				t.Errorf("a fold cut a rune: %q", l)
			}
		}
		unfolded := strings.ReplaceAll(out, "\r\n ", "")
		if !strings.Contains(unfolded, "SUMMARY:LAUN cycle 7: "+name+"\r\n") {
			t.Errorf("unfolding does not give the summary back for %.20q", name)
		}
	}
	// A line of exactly 75 octets is not folded; 76 is.
	var b strings.Builder
	fold(&b, strings.Repeat("a", 75))
	if b.String() != strings.Repeat("a", 75)+"\r\n" {
		t.Error("75 octets folded")
	}
	b.Reset()
	fold(&b, strings.Repeat("a", 76))
	if b.String() != strings.Repeat("a", 75)+"\r\n a\r\n" {
		t.Errorf("76 octets: %q", b.String())
	}
}

func TestDays(t *testing.T) {
	c := sample()
	c.Timezone = "Europe/London"
	c.StartsAt = time.Date(2026, 6, 1, 0, 0, 0, 0, time.FixedZone("BST", 3600)) // midnight London in summer
	c.EndsAt = c.StartsAt.AddDate(0, 0, 14)
	s, e := days(c)
	if s.Format("20060102") != "20260601" || e.Format("20060102") != "20260615" {
		t.Errorf("days = %s %s", s, e)
	}
	// An end that is not a midnight counts its day.
	c.EndsAt = c.StartsAt.Add(14*24*time.Hour + 5*time.Hour)
	if _, e = days(c); e.Format("20060102") != "20260616" {
		t.Errorf("late end = %s", e)
	}
	// An unknown zone is UTC; an event is at least one day.
	c.Timezone = "No/Such"
	c.StartsAt, c.EndsAt = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 1, 1, 0, 0, 1, 0, time.UTC)
	s, e = days(c)
	if e.Sub(s) != 24*time.Hour {
		t.Errorf("min length = %s", e.Sub(s))
	}
}

func TestTokenShapeAndHash(t *testing.T) {
	good := strings.Repeat("a", TokenLen)
	if !validShape(good) || validShape(good+"a") || validShape(good[:10]) || validShape(strings.Repeat("a", TokenLen-1)+"/") || validShape(strings.Repeat("a", TokenLen-1)+".") {
		t.Error("token shape")
	}
	if len(Hash(good)) != 32 {
		t.Error("hash length")
	}
}

// lineCount counts the lines that are exactly want (text inside a SUMMARY is
// not a property of its own).
func lineCount(unfolded, want string) int {
	n := 0
	for _, l := range strings.Split(unfolded, "\r\n") {
		if l == want {
			n++
		}
	}
	return n
}
