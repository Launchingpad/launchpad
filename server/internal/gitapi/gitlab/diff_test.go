package gitlab_test

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"devops/internal/gitapi"
	"devops/internal/gitapi/gitapitest"
	"devops/internal/scm"
)

// The fixtures follow GitLab's documentation, "List merge request diffs".
func TestReadDiff(t *testing.T) {
	f := gitapitest.NewFake(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api/v4/projects/42/merge_requests/3/diffs" {
			return false
		}
		js(w, 200, []map[string]any{
			{"old_path": "README", "new_path": "README", "new_file": false, "renamed_file": false, "deleted_file": false,
				"diff": "@@ -1 +1,2 @@\n-hello\n+hello\n+world\n"},
			{"old_path": "a.txt", "new_path": "b.txt", "renamed_file": true, "diff": ""},
			{"old_path": "gone", "new_path": "gone", "deleted_file": true, "diff": "@@ -1 +0,0 @@\n-x\n"},
			{"old_path": "huge.js", "new_path": "huge.js", "too_large": true, "diff": ""},
			{"old_path": "n", "new_path": "n", "new_file": true, "collapsed": true, "diff": "@@ -0,0 +1 @@\n+z\n"},
		})
		return true
	})
	d, err := client(t, f).ReadDiff(context.Background(), scm.RepoRef{ID: "42"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 5 || d.Truncated {
		t.Fatalf("diff = %+v", d)
	}
	if x := d.Files[0]; x.Additions != 2 || x.Deletions != 1 || x.Patch == nil || x.Status != scm.FileModified {
		t.Fatalf("file 0 = %+v", x)
	}
	if x := d.Files[1]; x.Status != scm.FileRenamed || x.Path != "b.txt" || x.OldPath == nil || *x.OldPath != "a.txt" || x.Patch != nil {
		t.Fatalf("file 1 = %+v", x)
	}
	if x := d.Files[2]; x.Status != scm.FileRemoved || x.Path != "gone" || x.Deletions != 1 {
		t.Fatalf("file 2 = %+v", x)
	}
	if d.Files[3].Patch != nil || d.Files[4].Patch != nil || d.Files[4].Status != scm.FileAdded {
		t.Fatalf("too large and collapsed keep no patch: %+v %+v", d.Files[3], d.Files[4])
	}
	if a := f.Auths()[0]; !strings.Contains(a, tok) {
		t.Fatalf("auth = %q", a)
	}
}

// pagedFake answers /diffs with `total` files, 30 a page, and X-Next-Page
// while there is a following page; tooBigPage answers over the body cap.
func pagedFake(t *testing.T, total, tooBigPage int, nextAtEnd bool) (*gitapitest.Fake, *int) {
	pages := 0
	f := gitapitest.NewFake(t, func(w http.ResponseWriter, r *http.Request) bool {
		pages++
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page == tooBigPage {
			js(w, 200, []map[string]any{{"old_path": "h", "new_path": "h", "diff": strings.Repeat("x", scm.MaxDiffPageBody+1)}})
			return true
		}
		var fs []map[string]any
		for i := (page - 1) * 30; i < page*30 && i < total; i++ {
			fs = append(fs, map[string]any{"old_path": fmt.Sprint("f", i), "new_path": fmt.Sprint("f", i), "diff": ""})
		}
		if page*30 < total || nextAtEnd {
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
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
		next         bool
		pages, files int
		truncated    bool
	}{
		{"one page", 12, false, 1, 12, false},
		{"two pages", 45, false, 2, 45, false},
		{"exactly 300 is not truncated", 300, false, 10, 300, false},
		{"300 and a next page is truncated", 300, true, 10, 300, true},
	} {
		f, pages := pagedFake(t, c.total, 0, c.next)
		d, err := client(t, f).ReadDiff(context.Background(), scm.RepoRef{ID: "42"}, 3)
		if err != nil || *pages != c.pages || len(d.Files) != c.files || d.Truncated != c.truncated {
			t.Fatalf("%s: pages %d files %d truncated %v err %v", c.name, *pages, len(d.Files), d.Truncated, err)
		}
	}
}

func TestReadDiffTooBigPageIsTruncatedNotAnError(t *testing.T) {
	f, _ := pagedFake(t, 300, 2, false)
	d, err := client(t, f).ReadDiff(context.Background(), scm.RepoRef{ID: "42"}, 3)
	if err != nil || len(d.Files) != 30 || !d.Truncated {
		t.Fatalf("files %d truncated %v err %v", len(d.Files), d.Truncated, err)
	}
}

func TestReadDiffErrors(t *testing.T) {
	g := gitapitest.NewFake(t, func(w http.ResponseWriter, r *http.Request) bool {
		js(w, 401, map[string]string{"message": "HOST SECRET TEXT"})
		return true
	})
	_, err := client(t, g).ReadDiff(context.Background(), scm.RepoRef{ID: "42"}, 3)
	if gitapi.CodeOf(err) != gitapi.CodeUnauthorized || strings.Contains(err.Error(), "HOST SECRET") {
		t.Fatalf("err = %v", err)
	}
}
