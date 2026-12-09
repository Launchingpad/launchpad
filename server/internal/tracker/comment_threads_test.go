package tracker

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCommentTitle(t *testing.T) {
	long := strings.Repeat("x", 300)
	for _, c := range []struct{ in, want string }{
		{"+1 for this", "+1 for this"},
		{"#123 broke", "#123 broke"},
		{"**Bold** start", "**Bold** start"},
		{"## Heading text", "Heading text"},
		{"> quoted line", "quoted line"},
		{">> nested", "nested"},
		{"- item one", "item one"},
		{"1. first", "first"},
		{"2) second", "second"},
		{"\n\n  spaced  \nsecond line", "spaced"},
		{"![shot](https://x.example/a.png)\nreal text", "real text"},
		{"![shot](https://x.example/a.png)", "FALLBACK"},
		{"```\ncode\n```", "code"},
		{"   \n", "FALLBACK"},
		{"line one\r\nline two", "line one"},
		{"\rline after a bare CR", "line after a bare CR"},
	} {
		if got := commentTitle(c.in, "FALLBACK"); got != c.want {
			t.Errorf("commentTitle(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	got := commentTitle(long, "F")
	if utf8.RuneCountInString(got) != fromCommentTitleRunes || !strings.HasSuffix(got, "…") {
		t.Errorf("long title has %d runes: %q", utf8.RuneCountInString(got), got)
	}
	// A cut never leaves a joiner behind: 119 runes end on a ZWJ here.
	zwj := strings.Repeat("a", 118) + "‍\U0001F469 tail"
	if got := commentTitle(zwj, "F"); strings.Contains(got, "‍…") || !utf8.ValidString(got) {
		t.Errorf("dangling joiner: %q", got)
	}
}

func TestQuoteBody(t *testing.T) {
	if got := quoteBody("a\r\nb\rc\n\nd\n", 1000); got != "> a\n> b\n> c\n>\n> d" {
		t.Errorf("line breaks: %q", got)
	}
	big := strings.Repeat("word ", 100)
	got := quoteBody(big, 50)
	if utf8.RuneCountInString(got) > 50 || !strings.HasSuffix(got, "\n> …") {
		t.Errorf("clamp: %d runes %q", utf8.RuneCountInString(got), got)
	}
}
