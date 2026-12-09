package tracker

import "testing"

// decisions-T48 #4: a reaction is stored without variation selectors, so the
// text, default and emoji forms of one symbol are one reaction.
func TestNormalizeReactionEmoji_OneCanonicalForm(t *testing.T) {
	heart := "❤"
	for _, in := range []string{"❤", "❤️", "❤︎", " ❤️ "} {
		got, err := normalizeReactionEmoji(in)
		if err != nil || got != heart {
			t.Errorf("%q -> %q, %v; want %q", in, got, err, heart)
		}
	}
	same := map[string]string{
		"\U0001F44D":               "\U0001F44D",              // default emoji presentation: unchanged
		"\U0001F44D\U0001F3FD":     "\U0001F44D\U0001F3FD",    // skin tone kept
		"\U0001F469‍❤️‍\U0001F468": "\U0001F469‍❤‍\U0001F468", // ZWJ: selector inside is dropped
		"1️⃣":                      "1⃣",                      // keycap
		"\U0001F1EC\U0001F1E7":     "\U0001F1EC\U0001F1E7",    // flag
	}
	for in, want := range same {
		got, err := normalizeReactionEmoji(in)
		if err != nil || got != want {
			t.Errorf("%q -> %q, %v; want %q", in, got, err, want)
		}
	}
	// The check is still the T41 rule: text and two emoji are refused, and so is a value with nothing but a selector.
	for _, bad := range []string{"", "hi", "\U0001F44D\U0001F44D", "️"} {
		if got, err := normalizeReactionEmoji(bad); err == nil {
			t.Errorf("%q accepted as %q", bad, got)
		}
	}
	// T41 itself keeps its variation selector for a project icon.
	if got, err := normalizeProjectEmoji("❤️"); err != nil || got == nil || *got != "❤️" {
		t.Errorf("project emoji changed: %v %v", got, err)
	}
}
