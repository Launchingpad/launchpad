package api

import "testing"

func TestCSVSafe(t *testing.T) {
	for in, want := range map[string]string{
		"":          "",
		"plain":     "plain",
		"=1+1":      "'=1+1",
		"+1":        "'+1",
		"-1":        "'-1",
		"@SUM(A1)":  "'@SUM(A1)",
		"\t=1":      "'\t=1",
		"\r=1":      "'\r=1",
		"a=b":       "a=b",
		"x\n=1":     "x\n=1",
		"'=already": "'=already",
		"  =1":      "'  =1",
		"\n=1":      "'\n=1",
		" \n +1":    "' \n +1",
		"|calc":     "'|calc",
		"  ok":      "  ok",
		" a=b":      " a=b",
	} {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
	if got := exportCell([]string{"=a", "b"}); got != "'=a; b" {
		t.Errorf("a list: %q", got)
	}
}
