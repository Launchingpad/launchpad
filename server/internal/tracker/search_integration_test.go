package tracker_test

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/httpx"
	"devops/internal/tracker"
)

// LAUN-291 (decisions-T91): search finds what the caller may see, ranks it,
// reads comments through their parent, and leaks nothing of a hidden team.
func searchFilter(t *testing.T, q string, kv ...string) tracker.SearchFilter {
	t.Helper()
	v := url.Values{"q": {q}}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	f, err := tracker.ParseSearchFilter(v)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func titles(p tracker.SearchPage) []string {
	out := []string{}
	for _, h := range p.Items {
		out = append(out, h.Title)
	}
	return out
}

func snippetText(h tracker.SearchHit) string {
	var b strings.Builder
	for _, s := range h.Snippet {
		b.WriteString(s.Text)
	}
	return b.String()
}

func TestSearch(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	tb, err := tracker.CreateTeamTx(ctx, e.q, e.org.ID, "BBB", "Team B", "")
	if err != nil {
		t.Fatal(err)
	}
	mkIssue := func(team, title, desc string) tracker.Issue {
		is, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: team, Title: title, Description: desc})
		if err != nil {
			t.Fatal(err)
		}
		return is
	}
	search := func(org *auth.Org, f tracker.SearchFilter) tracker.SearchPage {
		t.Helper()
		p, err := e.svc.Search(ctx, org, f)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	deploy := mkIssue("ORB", "Deploying the zebra service", "")
	desc := mkIssue("ORB", "Plain title", "The quokka crashes when the aardvark is loaded")
	viaComment := mkIssue("ORB", "Unrelated heading", "nothing here")
	if _, err := e.svc.CreateComment(ctx, e.org, e.chen, viaComment.Identifier, tracker.CommentInput{Body: "the narwhal pipeline fails <script>alert(1)</script>"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateComment(ctx, e.org, e.chen, viaComment.Identifier, tracker.CommentInput{Body: "narwhal again"}); err != nil {
		t.Fatal(err)
	}
	hidIssue := mkIssue("BBB", "Hidden nautilus plan", "secret walrus text")
	if _, err := e.svc.CreateComment(ctx, e.org, e.chen, hidIssue.Identifier, tracker.CommentInput{Body: "hidden comment about the platypus"}); err != nil {
		t.Fatal(err)
	}
	pa, err := e.svc.CreateProject(ctx, e.org, e.chen, tracker.CreateProjectInput{Name: "Okapi rollout", Teams: []string{"ORB"}, Content: "migrate everything"})
	if err != nil {
		t.Fatal(err)
	}
	pb, err := e.svc.CreateProject(ctx, e.org, e.chen, tracker.CreateProjectInput{Name: "Hidden okapi rollout", Teams: []string{"BBB"}})
	if err != nil {
		t.Fatal(err)
	}
	da, err := e.svc.CreateDocument(ctx, e.org, e.chen, tracker.CreateDocumentInput{Title: "Okapi handbook", Content: "how to feed the okapi", ProjectID: &pa.ID})
	if err != nil {
		t.Fatal(err)
	}
	db, err := e.svc.CreateDocument(ctx, e.org, e.chen, tracker.CreateDocumentInput{Title: "Hidden okapi handbook", Content: "x", ProjectID: &pb.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateDocumentComment(ctx, e.org, e.chen, db.Slug, tracker.CommentInput{Body: "hidden doc comment about the platypus"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateDocumentComment(ctx, e.org, e.chen, da.Slug, tracker.CommentInput{Body: "the gnu is mentioned here"}); err != nil {
		t.Fatal(err)
	}
	restricted := *e.org
	restricted.Role, restricted.Access = "member", auth.NewTeamAccess("member", "selected", []uuid.UUID{e.team.ID})
	_ = tb

	t.Run("word forms and title", func(t *testing.T) {
		p := search(e.org, searchFilter(t, "deploy zebra"))
		if len(p.Items) != 1 || p.Items[0].ID != deploy.ID || p.Items[0].MatchedIn != "title" {
			t.Fatalf("got %v", titles(p))
		}
		if len(p.Items[0].Snippet) != 0 {
			t.Fatalf("title-only hit has a snippet: %+v", p.Items[0].Snippet)
		}
	})
	t.Run("description snippet marks the match", func(t *testing.T) {
		p := search(e.org, searchFilter(t, "aardvark"))
		if len(p.Items) != 1 || p.Items[0].ID != desc.ID || p.Items[0].MatchedIn != "description" {
			t.Fatalf("got %v", titles(p))
		}
		var matched string
		for _, s := range p.Items[0].Snippet {
			if s.Match {
				matched += s.Text
			}
		}
		if !strings.Contains(matched, "aardvark") {
			t.Fatalf("snippet %+v", p.Items[0].Snippet)
		}
	})
	t.Run("comment hit is its issue, once, with safe text", func(t *testing.T) {
		p := search(e.org, searchFilter(t, "narwhal", "type", "issue"))
		if len(p.Items) != 1 || p.Items[0].ID != viaComment.ID || p.Items[0].MatchedIn != "comment" {
			t.Fatalf("got %v", titles(p))
		}
		if !strings.Contains(snippetText(p.Items[0]), "narwhal") {
			t.Fatalf("snippet %+v", p.Items[0].Snippet)
		}
		// The text is data: it may hold markup, and the client renders text.
		p = search(e.org, searchFilter(t, "script alert"))
		for _, h := range p.Items {
			for _, s := range h.Snippet {
				if strings.ContainsAny(s.Text, "") {
					t.Fatalf("mark leaked into text: %q", s.Text)
				}
			}
		}
	})
	t.Run("a comment of a document", func(t *testing.T) {
		p := search(e.org, searchFilter(t, "gnu"))
		if len(p.Items) != 1 || p.Items[0].ID != da.ID || p.Items[0].MatchedIn != "comment" || p.Items[0].Type != "document" {
			t.Fatalf("got %v", titles(p))
		}
	})
	t.Run("phrase and exclusion", func(t *testing.T) {
		if p := search(e.org, searchFilter(t, `"quokka crashes"`)); len(p.Items) != 1 {
			t.Fatalf("phrase: %v", titles(p))
		}
		if p := search(e.org, searchFilter(t, `"crashes quokka"`)); len(p.Items) != 0 {
			t.Fatalf("reversed phrase: %v", titles(p))
		}
		if p := search(e.org, searchFilter(t, "okapi -handbook", "type", "project,document")); len(p.Items) != 2 {
			// both projects (admin sees both); no document has "handbook" kept
			t.Fatalf("exclusion: %v", titles(p))
		}
	})
	t.Run("only stop words is empty, not an error", func(t *testing.T) {
		if p := search(e.org, searchFilter(t, "the and of")); len(p.Items) != 0 || p.NextCursor != nil {
			t.Fatalf("got %v", titles(p))
		}
	})
	t.Run("ticket shorthand sorts first", func(t *testing.T) {
		for _, q := range []string{deploy.Identifier, strings.ToLower(strings.ReplaceAll(deploy.Identifier, "-", "")), "#" + strings.Split(deploy.Identifier, "-")[1]} {
			p := search(e.org, searchFilter(t, q))
			// A bare number names that number in every team: any team's issue may lead.
			if len(p.Items) == 0 || p.Items[0].MatchedIn != "identifier" || (!strings.HasPrefix(q, "#") && p.Items[0].ID != deploy.ID) {
				t.Fatalf("%q: got %v", q, titles(p))
			}
		}
	})
	t.Run("groups: open, then archived last, whatever the sort", func(t *testing.T) {
		a := mkIssue("ORB", "Ordering marmot archived", "")
		b := mkIssue("ORB", "Ordering marmot open", "")
		e.exec(`UPDATE issues SET archived_at = now() WHERE id = $1`, a.ID)
		e.exec(`UPDATE issues SET updated_at = now() - interval '1 day' WHERE id = $1`, b.ID)
		for _, sort := range []string{"relevance", "updated", "created"} {
			p := search(e.org, searchFilter(t, "marmot", "sort", sort))
			if len(p.Items) != 2 || p.Items[0].ID != b.ID || !p.Items[1].Archived {
				t.Fatalf("%s: got %v", sort, titles(p))
			}
		}
	})
	t.Run("a deleted issue is gone", func(t *testing.T) {
		d := mkIssue("ORB", "Ephemeral lemur", "")
		e.exec(`DELETE FROM issues WHERE id = $1`, d.ID)
		if p := search(e.org, searchFilter(t, "lemur")); len(p.Items) != 0 {
			t.Fatalf("got %v", titles(p))
		}
	})
	t.Run("paging and the window cap", func(t *testing.T) {
		for i := 0; i < 5; i++ {
			mkIssue("ORB", "Pagination ibex", "")
		}
		p1 := search(e.org, searchFilter(t, "ibex", "limit", "2"))
		if len(p1.Items) != 2 || p1.NextCursor == nil {
			t.Fatalf("page 1: %v", p1)
		}
		p2 := search(e.org, searchFilter(t, "ibex", "limit", "2", "cursor", *p1.NextCursor))
		if len(p2.Items) != 2 || p2.Items[0].ID == p1.Items[0].ID || p2.Items[0].ID == p1.Items[1].ID {
			t.Fatalf("page 2: %v", p2)
		}
		for _, bad := range []url.Values{{"q": {""}}, {"q": {strings.Repeat("x", 201)}}, {"q": {"a"}, "limit": {"101"}},
			{"q": {"a"}, "cursor": {"500"}}, {"q": {"a"}, "type": {"x"}}, {"q": {"a"}, "sort": {"x"}}, {"q": {"a"}, "zzz": {"1"}}, {"q": {"a\x00b"}}, {"q": {"a\xffb"}}} {
			_, err := tracker.ParseSearchFilter(bad)
			if ae, ok := err.(*httpx.Error); !ok || ae.Status != 400 {
				t.Fatalf("%v: err = %v", bad, err)
			}
		}
		f, _ := tracker.ParseSearchFilter(url.Values{"q": {"a"}, "limit": {"100"}, "cursor": {"450"}})
		if f.Limit != 50 {
			t.Fatalf("window not cut: limit %d", f.Limit)
		}
	})
	t.Run("team filter", func(t *testing.T) {
		p := search(e.org, searchFilter(t, "okapi", "team", "BBB"))
		if len(p.Items) != 2 {
			t.Fatalf("got %v", titles(p))
		}
		if _, err := e.svc.Search(ctx, &restricted, searchFilter(t, "okapi", "team", "BBB")); err == nil {
			t.Fatal("hidden team filter was accepted")
		} else if ae, ok := err.(*httpx.Error); !ok || ae.Status != 400 {
			t.Fatalf("hidden team: %v", err)
		}
	})

	t.Run("hidden team leaks nothing", func(t *testing.T) {
		snapshot := map[string]string{}
		secret := []string{hidIssue.Title, "secret walrus", pb.Name, db.Title, "platypus", hidIssue.Identifier}
		for _, q := range []string{"narwhal", "nautilus", "walrus", "platypus", "hidden", "okapi", hidIssue.Identifier, "hidden okapi handbook", "-nonexistent hidden"} {
			for _, sort := range []string{"relevance", "updated", "created"} {
				p := search(&restricted, searchFilter(t, q, "sort", sort, "limit", "100"))
				raw := ""
				for _, h := range p.Items {
					raw += h.Title + "|" + snippetText(h) + "|" + h.ID.String() + "|"
					if h.Identifier != nil {
						raw += *h.Identifier
					}
				}
				for _, s := range secret {
					if strings.Contains(strings.ToLower(raw), strings.ToLower(s)) {
						t.Fatalf("q=%q sort=%s: %q leaked in %q", q, sort, s, raw)
					}
				}
			}
		}
		// The same answer as a world where the hidden rows do not exist: the
		// query matches visible AND hidden rows, and deleting every hidden row
		// changes nothing (ids, order, snippets, count).
		for _, q := range []string{"okapi OR narwhal OR nautilus", "okapi OR gnu OR hidden"} {
			for _, sort := range []string{"relevance", "updated"} {
				read := func() string {
					p := search(&restricted, searchFilter(t, q, "sort", sort, "limit", "100"))
					var b strings.Builder
					for _, h := range p.Items {
						b.WriteString(h.ID.String() + "|" + h.Title + "|" + h.MatchedIn + "|")
						for _, sg := range h.Snippet {
							b.WriteString(fmt.Sprintf("%v:%s;", sg.Match, sg.Text))
						}
						b.WriteString("\n")
					}
					return fmt.Sprintf("%d\n%s", len(p.Items), b.String())
				}
				before := read()
				if strings.HasPrefix(before, "0\n") {
					t.Fatalf("%q: the visible answer is empty, the test would prove nothing", q)
				}
				snapshot[q+sort] = before
			}
		}
		e.exec(`DELETE FROM comments WHERE issue_id IN (SELECT id FROM issues WHERE team_id = $1)
			OR document_id IN (SELECT d.id FROM documents d JOIN project_teams pt ON pt.project_id = d.project_id WHERE pt.team_id = $1)`, tb.ID)
		e.exec(`DELETE FROM documents WHERE project_id IN (SELECT project_id FROM project_teams WHERE team_id = $1)`, tb.ID)
		e.exec(`DELETE FROM issues WHERE team_id = $1`, tb.ID)
		e.exec(`DELETE FROM projects WHERE id IN (SELECT project_id FROM project_teams WHERE team_id = $1)`, tb.ID)
		for _, q := range []string{"okapi OR narwhal OR nautilus", "okapi OR gnu OR hidden"} {
			for _, sort := range []string{"relevance", "updated"} {
				p := search(&restricted, searchFilter(t, q, "sort", sort, "limit", "100"))
				var b strings.Builder
				for _, h := range p.Items {
					b.WriteString(h.ID.String() + "|" + h.Title + "|" + h.MatchedIn + "|")
					for _, sg := range h.Snippet {
						b.WriteString(fmt.Sprintf("%v:%s;", sg.Match, sg.Text))
					}
					b.WriteString("\n")
				}
				if got := fmt.Sprintf("%d\n%s", len(p.Items), b.String()); got != snapshot[q+sort] {
					t.Fatalf("%q %s: hidden rows change the answer:\n%s\nvs\n%s", q, sort, snapshot[q+sort], got)
				}
			}
		}
		// The restricted member still finds the visible ones.
		p := search(&restricted, searchFilter(t, "okapi"))
		if len(p.Items) != 2 {
			t.Fatalf("visible hits: %v", titles(p))
		}
	})

	t.Run("forged marks in stored text make no extra segment", func(t *testing.T) {
		mkIssue("ORB", "Forgery", "start \uE000forgedword\uE001 then the platypusx here")
		p := search(e.org, searchFilter(t, "platypusx"))
		if len(p.Items) != 1 {
			t.Fatalf("got %v", titles(p))
		}
		for _, sg := range p.Items[0].Snippet {
			if sg.Match && !strings.Contains(sg.Text, "platypusx") {
				t.Fatalf("forged match %+v", sg)
			}
			if strings.ContainsAny(sg.Text, "\uE000\uE001") {
				t.Fatalf("mark in text %q", sg.Text)
			}
		}
	})
	t.Run("a bare number in two visible teams finds both, as the identifier", func(t *testing.T) {
		n := strings.Split(mkIssue("BBB", "Number probe b", "").Identifier, "-")[1]
		mkIssue("ORB", "Number probe o", "")
		p := search(e.org, searchFilter(t, "#"+n))
		got := 0
		for _, h := range p.Items {
			if h.MatchedIn == "identifier" && h.Identifier != nil && strings.HasSuffix(*h.Identifier, "-"+n) {
				got++
			}
		}
		if got < 2 {
			t.Fatalf("got %d identifier hits for #%s: %v", got, n, titles(p))
		}
	})
	t.Run("title and comment match: one story", func(t *testing.T) {
		x := mkIssue("ORB", "Wombatq title", "")
		if _, err := e.svc.CreateComment(ctx, e.org, e.chen, x.Identifier, tracker.CommentInput{Body: "a wombatq in a comment"}); err != nil {
			t.Fatal(err)
		}
		p := search(e.org, searchFilter(t, "wombatq"))
		if len(p.Items) != 1 || p.Items[0].MatchedIn != "comment" || len(p.Items[0].Snippet) == 0 {
			t.Fatalf("got %+v", p.Items)
		}
		y := mkIssue("ORB", "Quokkaz title only", "")
		_ = y
		p = search(e.org, searchFilter(t, "quokkaz"))
		if len(p.Items) != 1 || p.Items[0].MatchedIn != "title" || len(p.Items[0].Snippet) != 0 {
			t.Fatalf("title only: %+v", p.Items)
		}
	})
	t.Run("hidden team filter is the same 400 as an unknown team", func(t *testing.T) {
		_, e1 := e.svc.Search(ctx, &restricted, searchFilter(t, "okapi", "team", "BBB"))
		_, e2 := e.svc.Search(ctx, &restricted, searchFilter(t, "okapi", "team", "ZZZ"))
		a1, ok1 := e1.(*httpx.Error)
		a2, ok2 := e2.(*httpx.Error)
		if !ok1 || !ok2 || a1.Status != 400 || a2.Status != 400 || strings.ReplaceAll(a1.Msg, "BBB", "X") != strings.ReplaceAll(a2.Msg, "ZZZ", "X") {
			t.Fatalf("%v vs %v", e1, e2)
		}
	})
	t.Run("another org finds nothing of this one", func(t *testing.T) {
		o2, err := e.q.InsertOrg(ctx, dbq.InsertOrgParams{Slug: "other", Name: "Other"})
		if err != nil {
			t.Fatal(err)
		}
		other := &auth.Org{ID: o2.ID, Slug: o2.Slug, Name: o2.Name, Role: "admin", Access: auth.TeamAccess{All: true}}
		for _, q := range []string{"okapi", "zebra", "narwhal", "aardvark", "gnu"} {
			if p := search(other, searchFilter(t, q)); len(p.Items) != 0 {
				t.Fatalf("%q: other org sees %v", q, titles(p))
			}
		}
	})

	// LAUN-372 (T91 #20): state and assignee narrow the search to issues.
	t.Run("state and assignee filters", func(t *testing.T) {
		assigned, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: "ORB", Title: "Assigned axolotl chore", Assignee: "me"})
		if err != nil {
			t.Fatal(err)
		}
		p := search(e.org, searchFilter(t, "axolotl", "assignee", "me"))
		if len(p.Items) != 0 {
			t.Fatalf("assignee=me without a caller matched: %v", titles(p))
		}
		f := searchFilter(t, "axolotl", "assignee", "me")
		f.Caller = e.chen.UserID
		if p := search(e.org, f); len(p.Items) != 1 || p.Items[0].ID != assigned.ID {
			t.Fatalf("assignee=me: %v", titles(p))
		}
		if p := search(e.org, searchFilter(t, "axolotl", "assignee", e.chen.Username)); len(p.Items) != 1 || p.Items[0].ID != assigned.ID {
			t.Fatalf("assignee=username: %v", titles(p))
		}
		if p := search(e.org, searchFilter(t, "axolotl", "assignee", "nobody-here")); len(p.Items) != 0 {
			t.Fatalf("unknown assignee: %v", titles(p))
		}
		if p := search(e.org, searchFilter(t, "axolotl", "assignee", "none")); len(p.Items) != 0 {
			t.Fatalf("assignee=none matched an assigned issue: %v", titles(p))
		}
		// Projects and documents are not issues: a state filter drops them.
		if p := search(e.org, searchFilter(t, "axolotl", "state", assigned.State.Name)); len(p.Items) != 1 {
			t.Fatalf("state by name: %v", titles(p))
		}
		if p := search(e.org, searchFilter(t, "axolotl", "state", "completed")); len(p.Items) != 0 {
			t.Fatalf("state=completed: %v", titles(p))
		}
		// A restricted member gets nothing of a hidden team through the filters.
		if p := search(&restricted, searchFilter(t, "nautilus", "state", "unstarted")); len(p.Items) != 0 {
			t.Fatalf("hidden issue leaked through state: %v", titles(p))
		}
	})
}

// The indexes of migration 0138 serve the queries: the expression text in
// search.go is the one the migration builds (T91 #2).
func TestSearchIndexesUsed(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	for _, c := range []struct{ idx, sql string }{
		{"issues_search_idx", `SELECT id FROM issues i WHERE ` + tracker.SearchVecForTest("issue", "i") + ` @@ websearch_to_tsquery('english'::regconfig, 'x')`},
		{"projects_search_idx", `SELECT id FROM projects p WHERE ` + tracker.SearchVecForTest("project", "p") + ` @@ websearch_to_tsquery('english'::regconfig, 'x')`},
		{"documents_search_idx", `SELECT id FROM documents d WHERE ` + tracker.SearchVecForTest("document", "d") + ` @@ websearch_to_tsquery('english'::regconfig, 'x')`},
		{"comments_search_idx", `SELECT id FROM comments c WHERE ` + tracker.SearchVecForTest("comment", "c") + ` @@ websearch_to_tsquery('english'::regconfig, 'x')`},
	} {
		tx, err := e.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
			t.Fatal(err)
		}
		rows, err := tx.Query(ctx, `EXPLAIN `+c.sql)
		if err != nil {
			t.Fatal(err)
		}
		var plan strings.Builder
		for rows.Next() {
			var l string
			if err := rows.Scan(&l); err != nil {
				t.Fatal(err)
			}
			plan.WriteString(l + "\n")
		}
		rows.Close()
		_ = tx.Rollback(ctx)
		if !strings.Contains(plan.String(), c.idx) {
			t.Errorf("%s not used:\n%s", c.idx, plan.String())
		}
	}
}
