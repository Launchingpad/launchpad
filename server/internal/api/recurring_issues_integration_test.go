package api

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-263 (decisions-T103): the recurring issue routes. The job and the
// schedule arithmetic are tested in internal/tracker; the routes here.

const riPath = "/api/v1/orgs/orbit/teams/ORB/recurring-issues"

// Test B samples (decisions-T20 #18): a hidden team is the 404 of a made-up one on every
// route; a hidden source issue in the POST body is the 400 of a made-up one.
func init() {
	made := uuid.NewString()
	byTeam := func(method, suffix string, body any) func(f *teamFixture) teamSample {
		return func(f *teamFixture) teamSample {
			return teamSample{Method: method, Path: f.orgPath("/teams/" + f.hidden["team"] + "/recurring-issues" + suffix),
				MissingPath: f.orgPath("/teams/ZZZ/recurring-issues" + suffix), Body: body, MissingBody: body,
				HiddenRef: f.hidden["team"], Made: "ZZZ", Snapshot: f.rows("recurring_issues")}
		}
	}
	ok := map[string]any{"title": "probe", "frequency": "daily"}
	for k, v := range map[string]func(f *teamFixture) teamSample{
		"GET /teams/{team}/recurring-issues":                byTeam("GET", "", nil),
		"POST /teams/{team}/recurring-issues":               byTeam("POST", "", ok),
		"PATCH /teams/{team}/recurring-issues/{recurring}":  byTeam("PATCH", "/"+made, map[string]any{"paused": true}),
		"DELETE /teams/{team}/recurring-issues/{recurring}": byTeam("DELETE", "/"+made, nil),
		"POST /teams/{team}/recurring-issues issue": func(f *teamFixture) teamSample {
			path := f.orgPath("/teams/ORB/recurring-issues")
			id := f.hidden["issue"]
			return teamSample{Kind: ruleBody, Method: "POST", Path: path, MissingPath: path,
				Body:        map[string]any{"issue": id, "frequency": "daily"},
				MissingBody: map[string]any{"issue": "HID-999", "frequency": "daily"},
				HiddenRef:   id, Made: "HID-999", Snapshot: f.rows("recurring_issues")}
		},
	} {
		if _, dup := teamRuleSamples[k]; dup {
			panic("sample " + k + " is in teamRuleSamples twice")
		}
		teamRuleSamples[k] = v
	}
}

func TestRecurringIssues_Routes(t *testing.T) {
	e := newEnv(t)
	// Empty list.
	var list tracker.RecurringIssueList
	e.must(http.StatusOK, e.do("GET", riPath, e.chen, nil)).json(t, &list)
	if len(list.Items) != 0 {
		t.Fatalf("items %v", list.Items)
	}
	// Create, then read back through the list.
	var ri tracker.RecurringIssue
	e.must(http.StatusCreated, e.do("POST", riPath, e.chen, map[string]any{
		"title": "Rotate keys", "description": "d", "priority": 2, "frequency": "weekly", "interval": 2, "dueInDays": 3,
	})).json(t, &ri)
	if ri.Frequency != "weekly" || ri.Interval != 2 || ri.Paused || ri.Priority != 2 || ri.DueInDays == nil || *ri.DueInDays != 3 || ri.StartDate == "" {
		t.Fatalf("created %+v", ri)
	}
	if e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'team.updated' AND payload->'changes' ? 'recurringIssues'`, e.orgID) != 1 {
		t.Fatal("create did not emit team.updated once")
	}
	// Pause and edit.
	var up tracker.RecurringIssue
	e.must(http.StatusOK, e.do("PATCH", riPath+"/"+ri.ID.String(), e.chen, map[string]any{"paused": true, "title": "Rotate all keys", "dueInDays": nil})).json(t, &up)
	if !up.Paused || up.Title != "Rotate all keys" || up.DueInDays != nil {
		t.Fatalf("patched %+v", up)
	}
	// Validation.
	for name, body := range map[string]map[string]any{
		"no frequency":  {"title": "x"},
		"bad frequency": {"title": "x", "frequency": "hourly"},
		"interval":      {"title": "x", "frequency": "monthly", "interval": 13},
		"no title":      {"frequency": "daily"},
		"bad start":     {"title": "x", "frequency": "daily", "startDate": "tomorrow"},
		"bad priority":  {"title": "x", "frequency": "daily", "priority": 9},
	} {
		expectCode(t, e.do("POST", riPath, e.chen, body), http.StatusBadRequest, "validation_failed")
		_ = name
	}
	// From an existing issue; the title comes from it.
	var is tracker.Issue
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/issues", e.chen, map[string]any{"team": "ORB", "title": "Weekly report", "priority": 3})).json(t, &is)
	var fromIssue tracker.RecurringIssue
	e.must(http.StatusCreated, e.do("POST", riPath, e.chen, map[string]any{"issue": is.Identifier, "frequency": "daily"})).json(t, &fromIssue)
	if fromIssue.Title != "Weekly report" || fromIssue.Priority != 3 {
		t.Fatalf("from issue %+v", fromIssue)
	}
	// Delete: 204, then 404; the issue it came from stays.
	e.must(http.StatusNoContent, e.do("DELETE", riPath+"/"+ri.ID.String(), e.chen, nil))
	expectCode(t, e.do("DELETE", riPath+"/"+ri.ID.String(), e.chen, nil), http.StatusNotFound, "not_found")
	expectCode(t, e.do("PATCH", riPath+"/"+ri.ID.String(), e.chen, map[string]any{"paused": false}), http.StatusNotFound, "not_found")
	expectCode(t, e.do("PATCH", riPath+"/not-a-uuid", e.chen, map[string]any{"paused": false}), http.StatusNotFound, "not_found")
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/issues/"+is.Identifier, e.chen, nil))
}

// A schedule of another team in the same org is not reachable through this team's path.
func TestRecurringIssues_OtherTeamAndAgents(t *testing.T) {
	e := newEnv(t)
	var ri tracker.RecurringIssue
	e.must(http.StatusCreated, e.do("POST", riPath, e.chen, map[string]any{"title": "x", "frequency": "daily"})).json(t, &ri)
	// An agent token gets 403 on every route.
	for _, c := range []struct{ m, p string }{{"GET", riPath}, {"POST", riPath}, {"PATCH", riPath + "/" + ri.ID.String()}, {"DELETE", riPath + "/" + ri.ID.String()}} {
		expectCode(t, e.do(c.m, c.p, e.claude, map[string]any{"title": "x", "frequency": "daily"}), http.StatusForbidden, "forbidden")
	}
	// A source issue of another team is 400.
	var iss tracker.Issue
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/teams", e.chen, map[string]any{"key": "TWO", "name": "Two"})).json(t, new(any))
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/issues", e.chen, map[string]any{"team": "TWO", "title": "elsewhere"})).json(t, &iss)
	expectCode(t, e.do("POST", riPath, e.chen, map[string]any{"issue": iss.Identifier, "frequency": "daily"}), http.StatusBadRequest, "validation_failed")
	// The 51st schedule of a team is 400.
	for i := 0; i < 49; i++ {
		e.must(http.StatusCreated, e.do("POST", riPath, e.chen, map[string]any{"title": "x", "frequency": "daily"}))
	}
	expectCode(t, e.do("POST", riPath, e.chen, map[string]any{"title": "x", "frequency": "daily"}), http.StatusBadRequest, "validation_failed")
}

// Another org's admin reaches nothing of this org's schedules (404), and a source issue of
// another org is a 400 body reference, never a copy of its fields.
func TestRecurringIssues_CrossOrg(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	var ri tracker.RecurringIssue
	e.must(http.StatusCreated, e.do("POST", riPath, e.chen, map[string]any{"title": "mine", "frequency": "daily"})).json(t, &ri)
	for _, c := range []struct{ m, p string }{
		{"GET", riPath}, {"POST", riPath},
		{"PATCH", riPath + "/" + ri.ID.String()}, {"DELETE", riPath + "/" + ri.ID.String()},
	} {
		expectCode(t, e.do(c.m, c.p, f.outsider, map[string]any{"title": "x", "frequency": "daily", "paused": true}), http.StatusNotFound, "not_found")
	}
	// The same ids through the other org's own path: its team ELS has no such schedule.
	expectCode(t, e.do("PATCH", "/api/v1/orgs/elsewhere/teams/ELS/recurring-issues/"+ri.ID.String(), f.outsider, map[string]any{"paused": true}), http.StatusNotFound, "not_found")
	expectCode(t, e.do("DELETE", "/api/v1/orgs/elsewhere/teams/ELS/recurring-issues/"+ri.ID.String(), f.outsider, nil), http.StatusNotFound, "not_found")
	// An issue of the other org as the source: 400.
	var other tracker.Issue
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/elsewhere/issues", f.outsider, map[string]any{"team": "ELS", "title": "theirs"})).json(t, &other)
	expectCode(t, e.do("POST", riPath, e.chen, map[string]any{"issue": other.Identifier, "frequency": "daily"}), http.StatusBadRequest, "validation_failed")
	expectCode(t, e.do("POST", riPath, e.chen, map[string]any{"issue": other.ID.String(), "frequency": "daily"}), http.StatusBadRequest, "validation_failed")
	// A label of the other org, by id or by name, is a 400 body reference too; an own label works
	// and shows in the list (LAUN-392).
	var theirs, mine struct{ ID uuid.UUID }
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/elsewhere/labels", f.outsider, map[string]any{"name": "theirs-label"})).json(t, &theirs)
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/labels", e.chen, map[string]any{"name": "mine-label"})).json(t, &mine)
	expectCode(t, e.do("POST", riPath, e.chen, map[string]any{"title": "x", "frequency": "daily", "labels": []string{theirs.ID.String()}}), http.StatusBadRequest, "validation_failed")
	expectCode(t, e.do("PATCH", riPath+"/"+ri.ID.String(), e.chen, map[string]any{"labels": []string{"theirs-label"}}), http.StatusBadRequest, "validation_failed")
	var withLabel tracker.RecurringIssue
	e.must(http.StatusOK, e.do("PATCH", riPath+"/"+ri.ID.String(), e.chen, map[string]any{"labels": []string{"mine-label"}, "runTime": "07:15", "waitForDone": true})).json(t, &withLabel)
	if len(withLabel.LabelIDs) != 1 || withLabel.LabelIDs[0] != mine.ID || withLabel.RunTime != "07:15" || !withLabel.WaitForDone {
		t.Fatalf("with label %+v", withLabel)
	}
	// The schedule is untouched.
	var list tracker.RecurringIssueList
	e.must(http.StatusOK, e.do("GET", riPath, e.chen, nil)).json(t, &list)
	if len(list.Items) != 1 || list.Items[0].Paused || list.Items[0].Title != "mine" {
		t.Fatalf("list %+v", list.Items)
	}
	// A start date out of range is a 400, not a 500.
	expectCode(t, e.do("POST", riPath, e.chen, map[string]any{"title": "x", "frequency": "daily", "startDate": "0000-01-01"}), http.StatusBadRequest, "validation_failed")
}
