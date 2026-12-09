package github_test

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"devops/internal/gitapi"
	"devops/internal/scm"
)

// The fixtures follow GitHub's REST documentation, "List pull requests files".
func TestReadDiff(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/repositories/42/pulls/7/files" {
			return false
		}
		js(w, 200, []map[string]any{
			{"sha": "bbcd538", "filename": "file1.txt", "status": "added", "additions": 103, "deletions": 21, "changes": 124,
				"patch": "@@ -132,7 +132,7 @@ module Test @@ -1000,7 +1000,7 @@ module Test"},
			{"filename": "new/name.txt", "previous_filename": "old/name.txt", "status": "renamed", "additions": 0, "deletions": 0},
			{"filename": "big.bin", "status": "modified", "additions": 0, "deletions": 0},
		})
		return true
	})
	d, err := f.client().ReadDiff(context.Background(), scm.RepoRef{ID: "42"}, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 3 || d.Truncated {
		t.Fatalf("diff = %+v", d)
	}
	if d.Files[0].Status != scm.FileAdded || d.Files[0].Additions != 103 || d.Files[0].Patch == nil {
		t.Fatalf("file 0 = %+v", d.Files[0])
	}
	if d.Files[1].Status != scm.FileRenamed || d.Files[1].OldPath == nil || *d.Files[1].OldPath != "old/name.txt" || d.Files[1].Patch != nil {
		t.Fatalf("file 1 = %+v", d.Files[1])
	}
	if d.Files[2].Patch != nil {
		t.Fatalf("file 2 = %+v", d.Files[2])
	}
	if a := f.authSeen[0]; !strings.Contains(a, tok) {
		t.Fatalf("auth = %q", a)
	}
}

// pagedFake answers /files with `total` files, 30 a page, as GitHub does; link
// says whether the last page carries a rel="next" Link.
func pagedFake(t *testing.T, total int, link bool, tooBigPage int) (*fake, *int) {
	pages := 0
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) bool {
		pages++
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page == tooBigPage {
			js(w, 200, []map[string]any{{"filename": "huge", "status": "modified", "patch": strings.Repeat("x", scm.MaxDiffPageBody+1)}})
			return true
		}
		var fs []map[string]any
		for i := (page - 1) * 30; i < page*30 && i < total; i++ {
			fs = append(fs, map[string]any{"filename": fmt.Sprintf("f%d", i), "status": "modified"})
		}
		if link && page*30 >= total {
			w.Header().Set("Link", `<https://x/next>; rel="next"`)
		}
		js(w, 200, fs)
		return true
	})
	return f, &pages
}

func TestReadDiffPagination(t *testing.T) {
	for _, c := range []struct {
		name         string
		total        int
		link         bool
		pages, files int
		truncated    bool
	}{
		{"a few files, one page", 12, false, 1, 12, false},
		{"two pages", 45, false, 2, 45, false},
		{"exactly 300 is not truncated", 300, false, 10, 300, false},
		{"300 and a next link is truncated", 300, true, 10, 300, true},
	} {
		f, pages := pagedFake(t, c.total, c.link, 0)
		d, err := f.client().ReadDiff(context.Background(), scm.RepoRef{ID: "42"}, 7)
		if err != nil || *pages != c.pages || len(d.Files) != c.files || d.Truncated != c.truncated {
			t.Fatalf("%s: pages %d files %d truncated %v err %v", c.name, *pages, len(d.Files), d.Truncated, err)
		}
	}
}

// A page over the body cap is a truncated answer with the files read so far.
func TestReadDiffTooBigPageIsTruncatedNotAnError(t *testing.T) {
	f, _ := pagedFake(t, 300, false, 2)
	d, err := f.client().ReadDiff(context.Background(), scm.RepoRef{ID: "42"}, 7)
	if err != nil || len(d.Files) != 30 || !d.Truncated {
		t.Fatalf("files %d truncated %v err %v", len(d.Files), d.Truncated, err)
	}
}

func TestReadDiffErrorsHaveNoHostText(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) bool {
		js(w, 403, map[string]string{"message": "HOST SECRET TEXT"})
		return true
	})
	_, err := f.client().ReadDiff(context.Background(), scm.RepoRef{ID: "42"}, 7)
	if gitapi.CodeOf(err) != gitapi.CodeForbidden || strings.Contains(err.Error(), "HOST SECRET") {
		t.Fatalf("err = %v", err)
	}
	if _, err := f.client().ReadDiff(context.Background(), scm.RepoRef{ID: "42"}, 0); err == nil {
		t.Fatal("number 0 accepted")
	}
	if _, err := f.client().ReadDiff(context.Background(), scm.RepoRef{ID: "../x"}, 1); err == nil {
		t.Fatal("bad repo accepted")
	}
}
