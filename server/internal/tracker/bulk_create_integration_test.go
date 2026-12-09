package tracker_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"devops/internal/tracker"
)

// LAUN-267: a failure after earlier inserts of the bulk leaves nothing behind
// (no issue, no event, the counter is not advanced).
func TestBulkCreate_RollbackMidTransaction(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	count := func(sql string) int {
		var n int
		if err := e.pool.QueryRow(ctx, sql, e.org.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	counter := func() int {
		return count(`SELECT coalesce(max(next_number), 0) FROM issue_counters WHERE org_id = $1`)
	}
	issues0, events0, ctr0 := count(`SELECT count(*) FROM issues WHERE org_id = $1`), count(`SELECT count(*) FROM events WHERE org_id = $1`), counter()

	boom := errors.New("boom")
	e.svc.SetAfterBulkInsert(func(i int) error {
		if i == 2 {
			return boom
		}
		return nil
	})
	_, err := e.svc.BulkCreateIssues(ctx, e.org, e.chen, tracker.BulkCreateInput{Team: "ORB",
		Issues: []tracker.BulkCreateItem{{Title: "a"}, {Title: "b"}, {Title: "c"}}})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if n := count(`SELECT count(*) FROM issues WHERE org_id = $1`); n != issues0 {
		t.Errorf("issues %d, want %d", n, issues0)
	}
	if n := count(`SELECT count(*) FROM events WHERE org_id = $1`); n != events0 {
		t.Errorf("events %d, want %d", n, events0)
	}
	if n := counter(); n != ctr0 {
		t.Errorf("counter %d, want %d", n, ctr0)
	}
}

// The ranks follow the paste order: A above B above C, with ascending numbers,
// for a flat list and for children of one parent; and above older issues.
func TestBulkCreate_RankFollowsOrder(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	old, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: "ORB", Title: "old"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.BulkCreateIssues(ctx, e.org, e.chen, tracker.BulkCreateInput{Team: "ORB",
		Issues: []tracker.BulkCreateItem{{Title: "a"}, {Title: "b"}, {Title: "c"}}})
	if err != nil {
		t.Fatal(err)
	}
	check := func(items []tracker.Issue) {
		t.Helper()
		for i := 1; i < len(items); i++ {
			if !(items[i-1].SortOrder < items[i].SortOrder) || items[i-1].Number+1 != items[i].Number {
				t.Errorf("item %d: rank %v then %v, number %d then %d", i, items[i-1].SortOrder, items[i].SortOrder, items[i-1].Number, items[i].Number)
			}
		}
	}
	check(res.Items)
	if res.Items[2].SortOrder >= old.SortOrder {
		t.Errorf("the batch is not above the old issue: %v vs %v", res.Items[2].SortOrder, old.SortOrder)
	}
	// The list in manual order reads a, b, c, old.
	page, err := e.svc.ListIssues(ctx, e.org, e.chen, tracker.ListFilter{OrderBy: "manual", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, is := range page.Items {
		titles = append(titles, is.Title)
	}
	if !slices.Equal(titles, []string{"a", "b", "c", "old"}) {
		t.Errorf("list order %v", titles)
	}
	// Children of one parent.
	kids, err := e.svc.BulkCreateIssues(ctx, e.org, e.chen, tracker.BulkCreateInput{Team: "ORB", Parent: res.Items[0].Identifier,
		Issues: []tracker.BulkCreateItem{{Title: "k1"}, {Title: "k2"}, {Title: "k3"}}})
	if err != nil {
		t.Fatal(err)
	}
	check(kids.Items)
	page, err = e.svc.ListIssues(ctx, e.org, e.chen, tracker.ListFilter{OrderBy: "manual", Parent: res.Items[0].Identifier, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	titles = nil
	for _, is := range page.Items {
		titles = append(titles, is.Title)
	}
	if !slices.Equal(titles, []string{"k1", "k2", "k3"}) {
		t.Errorf("children order %v", titles)
	}
}
