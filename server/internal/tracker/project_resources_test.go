package tracker

import "testing"

// LAUN-276 (T69 #3, #4): what a resource label and URL refuse.
func TestValidateResourceLabelAndURL(t *testing.T) {
	for _, l := range []string{"", "  ", "a\nb", "Design \u202egpj.exe", "x\u2066", "x\u200b", "x\u2060", "\ufeffx", "x\u00ad", "x\u2028y", "x\u2029y", "\xff"} {
		if _, err := validateResourceLabel(l); err == nil {
			t.Errorf("label %q accepted", l)
		}
	}
	if got, err := validateResourceLabel("  Entwurf \u00fc \U0001F680 "); err != nil || got != "Entwurf \u00fc \U0001F680" {
		t.Errorf("label: %q %v", got, err)
	}
	for _, u := range []string{"JaVaScRiPt:alert(1)", "java\nscript:x", "http\n://example.com", "http://:80/", "ftp://example.com", "//example.com",
		"https://u:p@example.com/", "https://example.com/a b", "https://example.com/\u202e", "https://example.com/\u200b", "https://example.com/\u2028x"} {
		if _, err := validateResourceURL(u); err == nil {
			t.Errorf("url %q accepted", u)
		}
	}
	for _, u := range []string{"https://example.com", "HTTP://Example.com/a?b=c#d", " https://example.com/x ", "https://[::1]:8080/p", "https://b\u00fccher.example/"} {
		if _, err := validateResourceURL(u); err != nil {
			t.Errorf("url %q refused: %v", u, err)
		}
	}
}
