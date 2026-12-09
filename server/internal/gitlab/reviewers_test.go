package gitlab

import (
	"slices"
	"testing"
)

func TestEvent_Reviewers(t *testing.T) {
	ev := loadFixture(t, "mr_update_reviewers.json").Event()
	if !ev.ReviewersRead || !slices.Equal(ev.Reviewers, []string{"Review-Er", "second-reviewer"}) {
		t.Fatalf("reviewers = %v (read %v)", ev.Reviewers, ev.ReviewersRead)
	}
	if ev.Plan().Noop() {
		t.Fatal("an update with reviewers must refresh the link")
	}
	// An open with an empty list is a statement: no reviewers.
	if o := loadFixture(t, "mr_open.json").Event(); !o.ReviewersRead || len(o.Reviewers) != 0 {
		t.Fatalf("mr_open: read=%v reviewers=%v", o.ReviewersRead, o.Reviewers)
	}
	// A payload with no reviewers field (an older GitLab) says nothing about them.
	e, err := Parse([]byte(`{"object_kind":"merge_request","project":{"id":5},"object_attributes":{"iid":3,"action":"update","state":"opened"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if ev := e.Event(); ev.ReviewersRead {
		t.Fatal("a payload with no reviewers field must not read reviewers")
	}
}
