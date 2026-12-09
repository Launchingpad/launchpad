package github

import (
	"slices"
	"testing"

	"devops/internal/scm"
)

// LAUN-309: the requested reviewers of a pull_request payload. Teams are not
// read; a payload with no requested_reviewers field never wipes the stored list.
func TestEvent_Reviewers(t *testing.T) {
	for _, tc := range []struct {
		file string
		want []string
		read bool
		act  scm.Action
	}{
		{"pr_review_requested.json", []string{"Review-Er", "second-reviewer"}, true, scm.ActionUpdated},
		{"pr_review_request_removed.json", nil, true, scm.ActionUpdated},
		{"pr_opened.json", nil, false, scm.ActionOpened},
	} {
		e, err := Parse(fixture(t, tc.file))
		if err != nil {
			t.Fatalf("%s: %v", tc.file, err)
		}
		ev := e.Event()
		if ev.ReviewersRead != tc.read || !slices.Equal(ev.Reviewers, tc.want) || ev.Action != tc.act {
			t.Errorf("%s: read=%v reviewers=%v action=%q", tc.file, ev.ReviewersRead, ev.Reviewers, ev.Action)
		}
		if tc.read && ev.Plan().Noop() {
			t.Errorf("%s: a review request change must be a plan (refresh)", tc.file)
		}
	}
}

// A plain comment review changes no review state, but its payload holds the
// current requested reviewers: they are stored (a refresh). Without the field
// it stays a no-op.
func TestReviewEvent_CommentedStoresReviewers(t *testing.T) {
	e, err := Parse(fixture(t, "review_commented_reviewers.json"))
	if err != nil {
		t.Fatal(err)
	}
	ev := e.ReviewEvent()
	if ev.Action != scm.ActionUpdated || !ev.ReviewersRead || !slices.Equal(ev.Reviewers, []string{"Review-Er"}) || ev.Plan().Noop() {
		t.Fatalf("commented review: action %q reviewers %v read %v", ev.Action, ev.Reviewers, ev.ReviewersRead)
	}
	e, err = Parse(fixture(t, "review_commented.json"))
	if err != nil {
		t.Fatal(err)
	}
	if ev := e.ReviewEvent(); !ev.Plan().Noop() {
		t.Fatalf("a commented review with no reviewer list must stay a no-op: %q", ev.Action)
	}
}
