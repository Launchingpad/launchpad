package bitbucket

import (
	"slices"
	"testing"

	"devops/internal/scm"
)

func TestEvent_Reviewers(t *testing.T) {
	// Cloud: the nickname, else the account id (the same rule as the author).
	ev := parse(t, EventCloudUpdated, "cloud_pr_updated_reviewers.json")
	if !ev.ReviewersRead || !slices.Equal(ev.Reviewers, []string{"Review-Er", "557058:bbbb"}) {
		t.Fatalf("cloud reviewers = %v (read %v)", ev.Reviewers, ev.ReviewersRead)
	}
	// Without participants the reviewers list is all there is (nobody is left out).
	ev = parse(t, EventCloudUpdated, "cloud_pr_updated_reviewers_only.json")
	if !ev.ReviewersRead || len(ev.Reviewers) != 3 {
		t.Fatalf("cloud reviewers only = %v", ev.Reviewers)
	}
	// Data Center: the slug, else the name; one who approved or asked for work is not awaited; the new event key is a plain update.
	ev = parse(t, EventDCReviewers, "dc_pr_reviewer_updated.json")
	if !ev.ReviewersRead || !slices.Equal(ev.Reviewers, []string{"Review-Er"}) || ev.Action != scm.ActionUpdated {
		t.Fatalf("dc reviewers = %v read %v action %q", ev.Reviewers, ev.ReviewersRead, ev.Action)
	}
	if ev.Plan().Noop() {
		t.Fatal("a reviewer update must refresh the link")
	}
	// A payload with no reviewers field says nothing about them.
	if o := parse(t, EventCloudUpdated, "cloud_pr_updated.json"); o.ReviewersRead {
		t.Fatal("a payload with no reviewers field must not read reviewers")
	}
	if !Handles(EventDCReviewers) {
		t.Fatal("pr:reviewer:updated is not handled")
	}
}
