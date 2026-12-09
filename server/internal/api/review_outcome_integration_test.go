package api

import (
	"context"
	"slices"
	"testing"
)

// LAUN-311 (decisions-T68): a review outcome of a linked change request is an
// issue.updated event with a fixed word "mrOutcome", once per change.

// outcomes lists the mrOutcome word of each link event in order; "-" is none.
func (f *gaFixture) outcomes() []string {
	f.t.Helper()
	rs, err := f.pool.Query(context.Background(),
		`SELECT coalesce(payload->>'mrOutcome', '-') FROM events WHERE type = 'issue.updated' AND payload ? 'mergeRequest' ORDER BY seq`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rs.Close()
	var out []string
	for rs.Next() {
		var s string
		if err := rs.Scan(&s); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestReviewOutcome_EventsCarryTheWord(t *testing.T) {
	f := newGAFixture(t)
	is := f.createIssue(f.chen, map[string]any{"title": "reviewed", "assignee": "bob"})
	f.setState(is.Identifier, "Todo")
	f.ghSend("pr_opened.json", ghMut(is.Identifier, 1))
	f.ghReview("review_changes_requested.json", ghMut(is.Identifier, 2))
	// The same review again changes nothing: no second outcome.
	f.ghReview("review_changes_requested.json", ghMut(is.Identifier, 3))
	f.ghReview("review_approved.json", ghMut(is.Identifier, 4))
	f.ghSend("pr_closed_merged.json", ghMut(is.Identifier, 5))
	// The new link carries no word; each stored change carries one; the
	// repeated review changes nothing, so it makes no word either.
	got := f.outcomes()
	if len(got) == 0 || got[0] != "-" {
		t.Errorf("the new link carried a word: %v", got)
	}
	if words, want := words(got), []string{"changes_requested", "approved", "merged"}; !slices.Equal(words, want) {
		t.Errorf("outcome words = %v, want %v", words, want)
	}
	// No handle, title or host text in any event payload.
	var n int
	if err := f.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM events WHERE payload::text ILIKE '%example-dev%'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d events hold a git handle", n)
	}
}

func words(all []string) []string {
	var out []string
	for _, w := range all {
		if w != "-" {
			out = append(out, w)
		}
	}
	return out
}

func TestReviewOutcome_Closed(t *testing.T) {
	f := newGAFixture(t)
	is := f.createIssue(f.chen, map[string]any{"title": "closed", "assignee": "bob"})
	f.setState(is.Identifier, "Todo")
	f.ghSend("pr_opened.json", ghMut(is.Identifier, 1))
	f.ghSend("pr_closed_unmerged.json", ghMut(is.Identifier, 2))
	if got, want := words(f.outcomes()), []string{"closed"}; !slices.Equal(got, want) {
		t.Errorf("outcome words = %v, want %v", got, want)
	}
}
