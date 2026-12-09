package scm_test

import (
	"fmt"
	"strings"
	"testing"

	"devops/internal/scm"
)

func sp(s string) *string { return &s }

func TestFinishDiffCaps(t *testing.T) {
	// Files: 301 in, 300 out, truncated.
	var many []scm.DiffFile
	for i := 0; i < scm.MaxDiffFiles+1; i++ {
		many = append(many, scm.DiffFile{Path: fmt.Sprint("f", i), Status: scm.FileModified})
	}
	if d := scm.FinishDiff(many, false); len(d.Files) != scm.MaxDiffFiles || !d.Truncated {
		t.Fatalf("files = %d truncated = %v", len(d.Files), d.Truncated)
	}
	// One patch over 1 MiB loses its patch only.
	big := strings.Repeat("x", scm.MaxPatchBytes+1)
	d := scm.FinishDiff([]scm.DiffFile{{Path: "big", Patch: &big}, {Path: "small", Patch: sp("@@ -1 +1 @@\n-a\n+b")}}, false)
	if d.Files[0].Patch != nil || d.Files[1].Patch == nil || !d.Truncated {
		t.Fatalf("per-file cap: %+v", d)
	}
	// The total: five 1 MiB patches fit, the sixth does not.
	one := strings.Repeat("y", scm.MaxPatchBytes)
	var six []scm.DiffFile
	for i := 0; i < 6; i++ {
		p := one
		six = append(six, scm.DiffFile{Path: fmt.Sprint("p", i), Patch: &p})
	}
	d = scm.FinishDiff(six, false)
	for i, f := range d.Files {
		if (f.Patch != nil) != (i < 5) {
			t.Fatalf("file %d patch = %v", i, f.Patch != nil)
		}
	}
	if !d.Truncated {
		t.Fatal("total cap not flagged")
	}
	// A NUL byte means binary: no patch, and that alone is not truncation.
	nul := "a\x00b"
	if d := scm.FinishDiff([]scm.DiffFile{{Path: "b", Patch: &nul}}, false); d.Files[0].Patch != nil || d.Truncated {
		t.Fatalf("binary: %+v", d)
	}
	// The host's own limit is passed on; an empty list is [] not null.
	if d := scm.FinishDiff(nil, true); d.Files == nil || !d.Truncated {
		t.Fatalf("empty: %+v", d)
	}
}

func TestCountPatch(t *testing.T) {
	a, r := scm.CountPatch("@@ -1,3 +1,3 @@\n ctx\n-old\n+new\n+++ looks like a header but is a line\n--- so is this\n")
	if a != 2 || r != 2 {
		t.Fatalf("add %d del %d", a, r)
	}
	if a, r := scm.CountPatch("--- a/x\n+++ b/x\n"); a != 0 || r != 0 {
		t.Fatal("header counted")
	}
}

// The shape of git's own output (git-diff documentation, "Generating patch text").
const rawDiff = `diff --git a/src/a.go b/src/a.go
index 83db48f..bf269f4 100644
--- a/src/a.go
+++ b/src/a.go
@@ -1,2 +1,2 @@
 keep
-old
+new
diff --git a/img.png b/img.png
new file mode 100644
Binary files /dev/null and b/img.png differ
diff --git a/old.txt b/new.txt
similarity index 100%
rename from old.txt
rename to new.txt
diff --git a/gone.txt b/gone.txt
deleted file mode 100644
--- a/gone.txt
+++ /dev/null
@@ -1 +0,0 @@
-bye
`

func TestSplitGitDiff(t *testing.T) {
	got := scm.SplitGitDiff(rawDiff)
	if len(got) != 4 {
		t.Fatalf("files = %d: %+v", len(got), got)
	}
	if got[0].New != "src/a.go" || !strings.HasPrefix(got[0].Patch, "@@ -1,2") || strings.Contains(got[0].Patch, "index 83db") {
		t.Fatalf("file 0: %+v", got[0])
	}
	if !got[1].Binary || !got[1].Added || got[1].Patch != "" {
		t.Fatalf("file 1: %+v", got[1])
	}
	if got[2].Old != "old.txt" || got[2].New != "new.txt" || got[2].Patch != "" {
		t.Fatalf("file 2: %+v", got[2])
	}
	if !got[3].Removed || got[3].New != "" || got[3].Old != "gone.txt" || !strings.Contains(got[3].Patch, "-bye") {
		t.Fatalf("file 3: %+v", got[3])
	}
}

// Git quotes a path with a non-ASCII byte, a quote or a control character
// (git-config documentation, core.quotePath), and adds a tab after a path with
// a space on the "---" and "+++" lines.
const quotedDiff = "diff --git \"a/\\303\\244.txt\" \"b/\\303\\244.txt\"\n" +
	"--- \"a/\\303\\244.txt\"\n+++ \"b/\\303\\244.txt\"\n@@ -1 +1 @@\n-a\n+b\n\\ No newline at end of file\n" +
	"diff --git a/my file.txt b/my file.txt\n--- a/my file.txt\t\n+++ b/my file.txt\t\n@@ -1 +1 @@\n-x\n+y\n" +
	"diff --git \"a/q\\\"uote\" \"b/new\\tname\"\nsimilarity index 100%\nrename from \"q\\\"uote\"\nrename to \"new\\tname\"\n"

func TestSplitGitDiffQuotedPaths(t *testing.T) {
	got := scm.SplitGitDiff(quotedDiff)
	if len(got) != 3 {
		t.Fatalf("files = %d: %+v", len(got), got)
	}
	if got[0].New != "ä.txt" || got[0].Old != "ä.txt" || !strings.Contains(got[0].Patch, "\\ No newline at end of file") {
		t.Fatalf("file 0: %+v", got[0])
	}
	if a, r := scm.CountPatch(got[0].Patch); a != 1 || r != 1 {
		t.Fatalf("the no-newline marker was counted: +%d -%d", a, r)
	}
	if got[1].New != "my file.txt" || got[1].Old != "my file.txt" {
		t.Fatalf("file 1: %+v", got[1])
	}
	if got[2].Old != "q\"uote" || got[2].New != "new\tname" {
		t.Fatalf("file 2: %+v", got[2])
	}
}

func TestFinishDiffTotalCapStopsLaterPatches(t *testing.T) {
	// Five 1 MiB patches fill the total exactly. The next patch does not fit and
	// closes the door: a smaller one after it must not slip in.
	var files []scm.DiffFile
	for i := 0; i < 5; i++ {
		files = append(files, scm.DiffFile{Path: fmt.Sprint(i), Patch: sp(strings.Repeat("e", scm.MaxPatchBytes))})
	}
	files = append(files, scm.DiffFile{Path: "overflow", Patch: sp("ab")}, scm.DiffFile{Path: "after", Patch: sp("x")})
	d := scm.FinishDiff(files, false)
	if d.Files[4].Patch == nil || d.Files[5].Patch != nil || d.Files[6].Patch != nil || !d.Truncated {
		t.Fatalf("patches: %v %v %v truncated %v", d.Files[4].Patch != nil, d.Files[5].Patch != nil, d.Files[6].Patch != nil, d.Truncated)
	}
}
