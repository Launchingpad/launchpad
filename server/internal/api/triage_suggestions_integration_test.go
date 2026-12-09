package api

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/dbq"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// LAUN-314 (decisions-T118-triage-suggestions.md): rule-based suggestions.

func suggestionsOf(t *testing.T, e *env, token, base string) tracker.Suggestions {
	t.Helper()
	var s tracker.Suggestions
	e.must(200, e.do("GET", base+"/suggestions", token, nil)).json(t, &s)
	return s
}

func dupIdents(s tracker.Suggestions) []string {
	out := []string{}
	for _, d := range s.Duplicates {
		out = append(out, d.Issue.Identifier)
	}
	return out
}

func TestSuggestions_DuplicatesByTitle(t *testing.T) {
	e := newEnv(t)
	near := e.createIssue(e.chen, map[string]any{"title": "Login fails on Safari browser"})
	e.createIssue(e.chen, map[string]any{"title": "Quarterly invoice export layout"})
	e.createIssue(e.chen, map[string]any{"title": "Safari"}) // one shared word: below the rule
	gone := e.createIssue(e.chen, map[string]any{"title": "Login fails on Safari browser again"})
	e.exec(`UPDATE issues SET archived_at = now() WHERE id = $1`, gone.ID)
	is := e.createIssue(e.chen, map[string]any{"title": "Safari login fails"})
	base := O + "/issues/" + is.Identifier

	s := suggestionsOf(t, e, e.chen, base)
	if got := dupIdents(s); len(got) != 1 || got[0] != near.Identifier {
		t.Fatalf("duplicates = %v; want only %s", got, near.Identifier)
	}
	if d := s.Duplicates[0]; d.Score < 0.4 || d.Score > 1 || d.Issue.Title != near.Title {
		t.Fatalf("duplicate = %+v", d)
	}
	// A title of stop words has no lexeme: no hint, no error.
	stop := e.createIssue(e.chen, map[string]any{"title": "the and of"})
	if s := suggestionsOf(t, e, e.chen, O+"/issues/"+stop.Identifier); len(s.Duplicates)+len(s.Labels)+len(s.Assignees) != 0 {
		t.Fatalf("stop-word title: %+v", s)
	}
	// A reads writes nothing.
	if n := e.countRows(`SELECT count(*) FROM triage_suggestion_decisions`); n != 0 {
		t.Fatalf("a read stored %d rows", n)
	}
	expectCode(t, e.do("GET", O+"/issues/ORB-999/suggestions", e.chen, nil), 404, "not_found")
}

func TestSuggestions_LabelsAndAssigneeFromSimilarAndReporter(t *testing.T) {
	e := newEnv(t)
	var bug struct {
		ID uuid.UUID `json:"id"`
	}
	e.must(201, e.do("POST", O+"/labels", e.chen, map[string]any{"name": "crash-bug"})).json(t, &bug)
	var area struct {
		ID uuid.UUID `json:"id"`
	}
	e.must(201, e.do("POST", O+"/labels", e.chen, map[string]any{"name": "area-x"})).json(t, &area)
	e.newHuman("dana", "dana@example.com", "member")

	sim := e.createIssue(e.chen, map[string]any{"title": "Upload crashes with large attachment", "labels": []string{"crash-bug"}, "assignee": "dana"})
	// The reporter (claude, an agent token) made three issues with area-x; chen is the creator of the rest.
	for _, title := range []string{"alpha one", "beta two", "gamma three"} {
		e.createIssue(e.claude, map[string]any{"title": title, "labels": []string{"area-x"}, "assignee": "chen"})
	}
	is := e.createIssue(e.claude, map[string]any{"title": "Large attachment upload crash"})
	base := O + "/issues/" + is.Identifier

	s := suggestionsOf(t, e, e.chen, base)
	if len(s.Labels) != 2 || s.Labels[0].Name != "crash-bug" || strings.Join(s.Labels[0].Reasons, ",") != "similar" ||
		s.Labels[1].Name != "area-x" || strings.Join(s.Labels[1].Reasons, ",") != "reporter" || s.Labels[1].Support != 3 {
		t.Fatalf("labels = %+v", s.Labels)
	}
	if len(s.Assignees) != 2 || s.Assignees[0].User.Username != "dana" || s.Assignees[0].Reasons[0] != "similar" || s.Assignees[1].User.Username != "chen" {
		t.Fatalf("assignees = %+v", s.Assignees)
	}
	if len(s.Duplicates) != 1 || s.Duplicates[0].Issue.Identifier != sim.Identifier {
		t.Fatalf("duplicates = %v", dupIdents(s))
	}

	// Accept each kind: it goes through the normal write and the hint goes away.
	ev := e.eventCount("issue.updated")
	s = func() tracker.Suggestions {
		var out tracker.Suggestions
		e.must(200, e.do("POST", base+"/suggestions/accept", e.chen, map[string]any{"kind": "label", "value": bug.ID.String()})).json(t, &out)
		return out
	}()
	if len(s.Labels) != 1 || s.Labels[0].Name != "area-x" {
		t.Fatalf("after accepting bug: %+v", s.Labels)
	}
	if e.eventCount("issue.updated") != ev+1 {
		t.Fatal("accepting a label emitted no issue.updated")
	}
	e.must(200, e.do("POST", base+"/suggestions/accept", e.chen, map[string]any{"kind": "assignee", "value": s.Assignees[0].User.ID.String()})).json(t, &s)
	if len(s.Assignees) != 0 {
		t.Fatalf("an assigned issue gets no assignee hint: %+v", s.Assignees)
	}
	e.must(200, e.do("POST", base+"/suggestions/accept", e.chen, map[string]any{"kind": "duplicate", "value": sim.Identifier})).json(t, &s)
	if len(s.Duplicates) != 0 {
		t.Fatalf("a duplicate once related is not a hint: %+v", s.Duplicates)
	}
	var got tracker.Issue
	e.must(200, e.do("GET", base+"?include=relations", e.chen, nil)).json(t, &got)
	if len(got.Labels) != 1 || got.Labels[0].Name != "crash-bug" || got.Assignee == nil || got.Assignee.Username != "dana" ||
		got.Relations == nil || len(got.Relations.DuplicateOf) != 1 || got.Relations.DuplicateOf[0].Issue.Identifier != sim.Identifier {
		t.Fatalf("issue after accepts: %+v", got)
	}
	if n := e.countRows(`SELECT count(*) FROM triage_suggestion_decisions WHERE decision = 'accepted'`); n != 3 {
		t.Fatalf("accepted rows = %d", n)
	}
	// A hint that is not current is refused, and nothing is stored for it.
	expectCode(t, e.do("POST", base+"/suggestions/accept", e.chen, map[string]any{"kind": "label", "value": uuid.NewString()}), 400, "validation_failed")
	expectCode(t, e.do("POST", base+"/suggestions/accept", e.chen, map[string]any{"kind": "star", "value": "x"}), 400, "validation_failed")
}

func TestSuggestions_DismissIsPrivateAndQuiet(t *testing.T) {
	e := newEnv(t)
	e.must(201, e.do("POST", O+"/labels", e.chen, map[string]any{"name": "crash-bug"}))
	e.createIssue(e.chen, map[string]any{"title": "Export to CSV drops the header row", "labels": []string{"crash-bug"}})
	is := e.createIssue(e.chen, map[string]any{"title": "CSV export drops header"})
	base := O + "/issues/" + is.Identifier
	dana := e.newHuman("dana", "dana@example.com", "member")
	danaTok, _ := e.newToken(dana.ID, tokenOpts{scopes: []string{"read", "write"}})

	s := suggestionsOf(t, e, e.chen, base)
	if len(s.Labels) != 1 || len(s.Duplicates) != 1 {
		t.Fatalf("setup: %+v", s)
	}
	events := e.countRows(`SELECT count(*) FROM events`)
	body := map[string]any{"kind": "label", "value": s.Labels[0].ID.String()}
	e.must(200, e.do("POST", base+"/suggestions/dismiss", e.chen, body)).json(t, &s)
	e.must(200, e.do("POST", base+"/suggestions/dismiss", e.chen, body)) // a repeat is the same
	if len(s.Labels) != 0 || len(s.Duplicates) != 1 {
		t.Fatalf("after dismissing the label: %+v", s)
	}
	if n := e.countRows(`SELECT count(*) FROM events`); n != events {
		t.Fatalf("a dismissal emitted %d events", n-events)
	}
	if n := e.countRows(`SELECT count(*) FROM triage_suggestion_decisions`); n != 1 {
		t.Fatalf("rows = %d", n)
	}
	if got := suggestionsOf(t, e, danaTok, base); len(got.Labels) != 1 {
		t.Fatalf("another member lost the hint: %+v", got)
	}
	// A dismissed hint can still be accepted (the decision is changed).
	e.must(200, e.do("POST", base+"/suggestions/accept", e.chen, body))
	if n := e.countRows(`SELECT count(*) FROM triage_suggestion_decisions WHERE decision = 'accepted'`); n != 1 {
		t.Fatalf("accepted rows = %d", n)
	}
	// Read scope cannot decide.
	readTok, _ := e.newToken(dana.ID, tokenOpts{scopes: []string{"read"}})
	expectCode(t, e.do("POST", base+"/suggestions/dismiss", readTok, body), 403, "insufficient_scope")
}

// A restricted member never gets a hint from, or a name out of, a team they
// cannot see (decisions-T118 #6); a member who sees every team does.
func TestSuggestions_TeamAccess(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	// Same title as the hidden issue ("hidden issue"), in the visible team.
	is := e.createIssue(e.chen, map[string]any{"team": testdb.TeamKey, "title": "hidden issue"})
	base := f.orgPath("/issues/" + is.Identifier)

	body := e.must(200, e.do("GET", base+"/suggestions", f.restricted, nil)).body
	for _, m := range f.marks {
		if strings.Contains(string(body), m) {
			t.Fatalf("the restricted member's hints contain %q: %s", m, body)
		}
	}
	if strings.Contains(string(body), f.hiddenAssignee) {
		t.Fatalf("the hidden team's assignee is named: %s", body)
	}
	s := suggestionsOf(t, e, f.member, base)
	if got := dupIdents(s); len(got) != 1 || got[0] != f.hidden["issue"] {
		t.Fatalf("the member who sees every team: duplicates = %v", got)
	}
	// The hidden issue's label belongs to team HID: it cannot go on an ORB issue, so it is no hint.
	if len(s.Labels) != 0 || len(s.Assignees) != 1 || s.Assignees[0].User.Username != f.hiddenAssignee {
		t.Fatalf("the member who sees every team: %+v", s)
	}
	// The restricted member cannot accept the hidden issue as a duplicate.
	expectCode(t, e.do("POST", base+"/suggestions/accept", f.restricted,
		map[string]any{"kind": "duplicate", "value": f.hidden["issue"]}), 400, "validation_failed")
	if n := e.countRows(`SELECT count(*) FROM issue_relations WHERE type = 'duplicate_of'`); n != 0 {
		t.Fatalf("relations = %d", n)
	}
	// An assignee who cannot see the issue's team is not suggested: hank sees
	// only team ORB now, the issue is in HID.
	hank := e.user("hank")
	testdb.MakeRestricted(t, e.pool, e.orgID, hank.ID, f.orbID)
	hidden2 := e.createIssue(e.chen, map[string]any{"team": "HID", "title": "hidden issue duplicate"})
	s = suggestionsOf(t, e, f.member, f.orgPath("/issues/"+hidden2.Identifier))
	if len(s.Assignees) != 0 {
		t.Fatalf("a member who cannot see the team was suggested: %+v", s.Assignees)
	}
}

func TestSuggestions_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	is := e.createIssue(tok, map[string]any{"title": "orbit secret crash"})
	A := "/api/v1/orgs/acme"
	e.must(201, e.do("POST", A+"/issues", tok, map[string]any{"team": "ACM", "title": "orbit secret crash"}))
	expectCode(t, e.do("GET", A+"/issues/"+is.ID.String()+"/suggestions", tok, nil), 404, "not_found")
	for _, a := range []string{"accept", "dismiss"} {
		expectCode(t, e.do("POST", A+"/issues/"+is.ID.String()+"/suggestions/"+a, tok, map[string]any{"kind": "label", "value": uuid.NewString()}), 404, "not_found")
	}
	// The acme issue has the same title and is not a hint: only the orbit issue is.
	orb := e.createIssue(tok, map[string]any{"title": "orbit secret crash again"})
	if s := suggestionsOf(t, e, tok, O+"/issues/"+orb.Identifier); len(s.Duplicates) != 1 || s.Duplicates[0].Issue.Identifier != is.Identifier {
		t.Fatalf("orbit hints = %+v", s.Duplicates)
	}
	// The row-level backstop: the composite FK refuses another org's issue.
	if _, err := e.pool.Exec(t.Context(),
		`INSERT INTO triage_suggestion_decisions (org_id, issue_id, user_id, kind, value_id, decision) VALUES ($1, $2, $3, 'label', $4, 'dismissed')`,
		acmeID, is.ID, chen.ID, uuid.New()); err == nil {
		t.Fatal("the database accepted a decision on another org's issue")
	}
}

// decisions-T118 #13: only the newest cand_cap matches are scored, and a pair of lexemes is needed.
func TestSuggestions_CandidateCap(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 6; i++ {
		e.createIssue(e.chen, map[string]any{"title": "Printer jams on duplex pages"})
	}
	is := e.createIssue(e.chen, map[string]any{"title": "Duplex printer jams"})
	ctx := context.Background()
	rows, err := e.q.SuggestSimilarIssues(ctx, dbq.SuggestSimilarIssuesParams{
		OrgID: e.orgID, ID: is.ID, MinScore: 0.4, MaxRows: 10, CandCap: 3, AllTeams: true, TeamIds: []uuid.UUID{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("cap 3 scored %d rows", len(rows))
	}
	rows, err = e.q.SuggestSimilarIssues(ctx, dbq.SuggestSimilarIssuesParams{
		OrgID: e.orgID, ID: is.ID, MinScore: 0.4, MaxRows: 10, CandCap: 100, AllTeams: true, TeamIds: []uuid.UUID{}})
	if err != nil || len(rows) != 6 {
		t.Fatalf("no cap hit: %d rows, %v", len(rows), err)
	}
	// A title whose lexemes hold a quote and a backslash is a safe query, not an error.
	odd := e.createIssue(e.chen, map[string]any{"title": `it's C:\temp "quoted" don't`})
	e.createIssue(e.chen, map[string]any{"title": `it's C:\temp "quoted" don't again`})
	if s := suggestionsOf(t, e, e.chen, O+"/issues/"+odd.Identifier); len(s.Duplicates) != 1 {
		t.Fatalf("odd title: %+v", s.Duplicates)
	}
}

// An agent token may read, accept and dismiss (decisions-T118 #11): the member FK holds for an agent.
func TestSuggestions_AgentMayDecide(t *testing.T) {
	e := newEnv(t)
	e.createIssue(e.chen, map[string]any{"title": "Export to CSV drops the header row"})
	is := e.createIssue(e.chen, map[string]any{"title": "CSV export drops header"})
	base := O + "/issues/" + is.Identifier
	s := suggestionsOf(t, e, e.claude, base)
	if len(s.Duplicates) != 1 {
		t.Fatalf("agent hints: %+v", s)
	}
	e.must(200, e.do("POST", base+"/suggestions/dismiss", e.claude, map[string]any{"kind": "duplicate", "value": s.Duplicates[0].Issue.Identifier}))
	if got := suggestionsOf(t, e, e.claude, base); len(got.Duplicates) != 0 {
		t.Fatalf("after the agent dismissed: %+v", got)
	}
	if got := suggestionsOf(t, e, e.chen, base); len(got.Duplicates) != 1 {
		t.Fatalf("a person still sees it: %+v", got)
	}
	e.must(200, e.do("POST", base+"/suggestions/accept", e.claude, map[string]any{"kind": "duplicate", "value": s.Duplicates[0].Issue.Identifier}))
	if n := e.countRows(`SELECT count(*) FROM triage_suggestion_decisions`); n != 1 {
		t.Fatalf("rows = %d (accept replaces the dismissal of the same hint)", n)
	}
}
