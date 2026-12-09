package bitbucket_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"devops/internal/gitapi"
	"devops/internal/gitapi/gitapitest"
	"devops/internal/scm"
)

// The fixtures follow Atlassian's documentation: Cloud "diffstat" and "diff"
// of a pull request (the diff answers with a redirect), Data Center
// "Get diff for a pull request".
func TestCloudReadDiff(t *testing.T) {
	var f *gitapitest.Fake
	f = gitapitest.NewFake(t, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/2.0/repositories/%7B11111111-2222-3333-4444-555555555555%7D/%7Baaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee%7D/pullrequests/5/diffstat",
			"/2.0/repositories/{11111111-2222-3333-4444-555555555555}/{aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee}/pullrequests/5/diffstat":
			js(w, 200, map[string]any{"pagelen": 100, "values": []map[string]any{
				{"status": "modified", "lines_added": 1, "lines_removed": 1, "old": map[string]string{"path": "a.go"}, "new": map[string]string{"path": "a.go"}},
				{"status": "renamed", "lines_added": 0, "lines_removed": 0, "old": map[string]string{"path": "o.txt"}, "new": map[string]string{"path": "n.txt"}},
				{"status": "removed", "lines_added": 0, "lines_removed": 1, "old": map[string]string{"path": "gone"}, "new": nil},
			}})
			return true
		case "/2.0/repositories/%7B11111111-2222-3333-4444-555555555555%7D/%7Baaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee%7D/pullrequests/5/diff",
			"/2.0/repositories/{11111111-2222-3333-4444-555555555555}/{aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee}/pullrequests/5/diff":
			http.Redirect(w, r, "/2.0/raw/diff-spec", http.StatusFound)
			return true
		case "/2.0/raw/diff-spec":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-x\n+y\ndiff --git a/o.txt b/n.txt\nsimilarity index 100%\nrename from o.txt\nrename to n.txt\ndiff --git a/gone b/gone\ndeleted file mode 100644\n--- a/gone\n+++ /dev/null\n@@ -1 +0,0 @@\n-bye\n"))
			return true
		}
		return false
	})
	d, err := cloud(t, f).ReadDiff(context.Background(), scm.RepoRef{ID: cloudID}, 5)
	if err != nil {
		t.Fatalf("%v; calls %v", err, f.Calls())
	}
	if len(d.Files) != 3 || d.Truncated {
		t.Fatalf("diff = %+v", d)
	}
	if x := d.Files[0]; x.Patch == nil || !strings.Contains(*x.Patch, "+y") || x.Additions != 1 {
		t.Fatalf("file 0 = %+v", x)
	}
	if x := d.Files[1]; x.Status != scm.FileRenamed || x.OldPath == nil || *x.OldPath != "o.txt" || x.Patch != nil {
		t.Fatalf("file 1 = %+v", x)
	}
	if x := d.Files[2]; x.Status != scm.FileRemoved || x.Path != "gone" || x.Patch == nil {
		t.Fatalf("file 2 = %+v", x)
	}
	for _, a := range f.Auths() {
		if !strings.Contains(a, tok) {
			t.Fatalf("a request had no token: %v", f.Auths())
		}
	}
}

// A redirect to another host is refused, and the token does not follow it.
func TestCloudReadDiffRefusesForeignRedirect(t *testing.T) {
	other := gitapitest.NewFake(t, func(w http.ResponseWriter, r *http.Request) bool { return true })
	f := gitapitest.NewFake(t, func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/diffstat") {
			js(w, 200, map[string]any{"values": []map[string]any{{"status": "modified", "old": map[string]string{"path": "a"}, "new": map[string]string{"path": "a"}}}})
			return true
		}
		http.Redirect(w, r, other.Srv.URL+"/steal", http.StatusFound)
		return true
	})
	_, err := cloud(t, f).ReadDiff(context.Background(), scm.RepoRef{ID: cloudID}, 5)
	if gitapi.CodeOf(err) != gitapi.CodeError {
		t.Fatalf("err = %v", err)
	}
	if len(other.Calls()) != 0 {
		t.Fatal("the redirect was followed to another origin")
	}
}

func TestDCReadDiff(t *testing.T) {
	f := gitapitest.NewFake(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/rest/api/1.0/projects/PRJ/repos/app/pull-requests/9/diff" {
			return false
		}
		line := func(s string) map[string]any { return map[string]any{"line": s} }
		js(w, 200, map[string]any{"fromHash": "a", "toHash": "b", "diffs": []map[string]any{
			{"source": map[string]string{"toString": "a.txt"}, "destination": map[string]string{"toString": "a.txt"}, "hunks": []map[string]any{
				{"sourceLine": 1, "sourceSpan": 2, "destinationLine": 1, "destinationSpan": 2, "segments": []map[string]any{
					{"type": "CONTEXT", "lines": []map[string]any{line("keep")}},
					{"type": "REMOVED", "lines": []map[string]any{line("old")}},
					{"type": "ADDED", "lines": []map[string]any{line("new")}},
				}}}},
			{"source": nil, "destination": map[string]string{"toString": "new.bin"}, "hunks": []any{}},
			{"source": map[string]string{"toString": "x"}, "destination": nil, "hunks": []any{}, "truncated": true},
		}})
		return true
	})
	d, err := dc(t, f).ReadDiff(context.Background(), scm.RepoRef{ID: "PRJ/app#12"}, 9)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 3 || !d.Truncated {
		t.Fatalf("diff = %+v", d)
	}
	if x := d.Files[0]; x.Patch == nil || *x.Patch != "@@ -1,2 +1,2 @@\n keep\n-old\n+new\n" || x.Additions != 1 || x.Deletions != 1 {
		t.Fatalf("file 0 = %+v", x)
	}
	if d.Files[1].Status != scm.FileAdded || d.Files[1].Patch != nil || d.Files[2].Status != scm.FileRemoved || d.Files[2].Path != "x" {
		t.Fatalf("files = %+v", d.Files)
	}
}

func TestReadDiffBadInput(t *testing.T) {
	f := gitapitest.NewFake(t, func(w http.ResponseWriter, r *http.Request) bool { return false })
	if _, err := cloud(t, f).ReadDiff(context.Background(), scm.RepoRef{ID: "nonsense"}, 5); err == nil {
		t.Fatal("bad cloud repo accepted")
	}
	if _, err := dc(t, f).ReadDiff(context.Background(), scm.RepoRef{ID: "PRJ/app#12"}, 0); err == nil {
		t.Fatal("number 0 accepted")
	}
}

// Git quotes a non-ASCII path in the raw diff; the diffstat has it in UTF-8.
func TestCloudReadDiffQuotedPathMatchesDiffstat(t *testing.T) {
	f := gitapitest.NewFake(t, func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/diffstat") {
			js(w, 200, map[string]any{"values": []map[string]any{
				{"status": "modified", "lines_added": 1, "lines_removed": 1, "old": map[string]string{"path": "\u00e4.txt"}, "new": map[string]string{"path": "\u00e4.txt"}},
				{"status": "modified", "lines_added": 1, "lines_removed": 1, "old": map[string]string{"path": "my file.txt"}, "new": map[string]string{"path": "my file.txt"}},
			}})
			return true
		}
		_, _ = w.Write([]byte("diff --git \"a/\\303\\244.txt\" \"b/\\303\\244.txt\"\n--- \"a/\\303\\244.txt\"\n+++ \"b/\\303\\244.txt\"\n@@ -1 +1 @@\n-a\n+b\n\\ No newline at end of file\n" +
			"diff --git a/my file.txt b/my file.txt\n--- a/my file.txt\t\n+++ b/my file.txt\t\n@@ -1 +1 @@\n-x\n+y\n"))
		return true
	})
	d, err := cloud(t, f).ReadDiff(context.Background(), scm.RepoRef{ID: cloudID}, 5)
	if err != nil || len(d.Files) != 2 {
		t.Fatalf("err %v diff %+v", err, d)
	}
	for _, x := range d.Files {
		if x.Patch == nil {
			t.Fatalf("no patch for %q", x.Path)
		}
	}
	if !strings.Contains(*d.Files[0].Patch, "No newline at end of file") {
		t.Fatal("the no-newline marker was lost")
	}
}
