package api

import (
	"context"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-308 (decisions-T119-releases.md): release pipelines, releases, the CI
// sync route and the stage move.

const rpPath = "/api/v1/orgs/orbit/teams/ORB/release-pipeline"
const relPath = "/api/v1/orgs/orbit/teams/ORB/releases"

func (e *env) rpPut(stages ...map[string]any) tracker.ReleasePipeline {
	e.t.Helper()
	if stages == nil {
		stages = []map[string]any{}
	}
	var pl tracker.ReleasePipeline
	e.must(http.StatusOK, e.do("PUT", rpPath, e.chen, map[string]any{"stages": stages})).json(e.t, &pl)
	return pl
}

func (e *env) releaseIssueState(id string) string {
	e.t.Helper()
	var is tracker.Issue
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/issues/"+id, e.chen, nil)).json(e.t, &is)
	return is.State.Name
}

// A pipeline with two stages, the second moving issues to Done.
func (e *env) rpSetup() (tracker.ReleasePipeline, map[string]uuid.UUID) {
	st := e.gwStates("orbit", "ORB")
	pl := e.rpPut(map[string]any{"name": "Staging", "targetStateId": st["In Testing"]}, map[string]any{"name": "Production", "targetStateId": st["Done"]})
	return pl, st
}

func TestReleases_PipelineAndPermissions(t *testing.T) {
	e := newEnv(t)
	if pl := e.rpPut(); len(pl.Stages) != 0 {
		t.Fatalf("stages = %+v", pl.Stages)
	}
	// No pipeline: no release.
	e.must(http.StatusBadRequest, e.do("POST", relPath, e.chen, map[string]any{"name": "R", "version": "1"}))
	pl, _ := e.rpSetup()
	if len(pl.Stages) != 2 || pl.Stages[0].Name != "Staging" || pl.Stages[1].TargetStateID == nil {
		t.Fatalf("pipeline = %+v", pl)
	}
	n := e.countEvents("team.updated")
	e.rpPut(map[string]any{"id": pl.Stages[0].ID, "name": "Staging", "targetStateId": pl.Stages[0].TargetStateID},
		map[string]any{"id": pl.Stages[1].ID, "name": "Production", "targetStateId": pl.Stages[1].TargetStateID})
	if e.countEvents("team.updated") != n {
		t.Fatal("a same PUT emitted")
	}
	// Duplicate names, unknown ids, too many stages.
	e.must(http.StatusBadRequest, e.do("PUT", rpPath, e.chen, map[string]any{"stages": []map[string]any{{"name": "a"}, {"name": "A"}}}))
	e.must(http.StatusBadRequest, e.do("PUT", rpPath, e.chen, map[string]any{"stages": []map[string]any{{"id": uuid.NewString(), "name": "a"}}}))
	e.must(http.StatusBadRequest, e.do("PUT", rpPath, e.chen, map[string]any{}))
	// A member without admin scope and an agent cannot replace it.
	e.must(http.StatusForbidden, e.do("PUT", rpPath, e.claude, map[string]any{"stages": []any{}}))
	// An agent reads it.
	e.must(http.StatusOK, e.do("GET", rpPath, e.claude, nil))

	// A stage that holds a release cannot be dropped.
	e.must(http.StatusCreated, e.do("POST", relPath, e.claude, map[string]any{"name": "R1", "version": "1.0"}))
	e.must(http.StatusConflict, e.do("PUT", rpPath, e.chen, map[string]any{"stages": []map[string]any{{"id": pl.Stages[1].ID, "name": "Production"}}}))
	// A stage of another team's state is 400.
	e.must(http.StatusBadRequest, e.do("PUT", rpPath, e.chen, map[string]any{"stages": []map[string]any{{"name": "x", "targetStateId": uuid.NewString()}}}))
}

func TestReleases_SyncLinksAndMoves(t *testing.T) {
	e := newEnv(t)
	pl, _ := e.rpSetup()
	a := e.createIssue(e.chen, map[string]any{"title": "alpha"})
	b := e.createIssue(e.chen, map[string]any{"title": "beta"})
	c := e.createIssue(e.chen, map[string]any{"title": "gamma"})

	var res tracker.SyncReleaseResult
	body := map[string]any{"version": "2.0.0", "name": "Two", "commits": []string{
		"fix: " + a.Identifier + " crash", "feat(" + b.Identifier + "): more\n\nrefs ORB-999 and HID-1 and orb-1",
	}}
	e.must(http.StatusCreated, e.do("POST", relPath+"/sync", e.claude, body)).json(t, &res)
	if !res.Created || res.Linked != 2 || res.Unmatched != 1 || res.Release.StageID != pl.Stages[0].ID || res.Release.IssueCount != 2 {
		t.Fatalf("sync = %+v", res)
	}
	// Entering Staging moved both to In Testing, with the agent as actor.
	if got := e.releaseIssueState(a.Identifier); got != "In Testing" {
		t.Fatalf("a state = %s", got)
	}
	if n := e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'issue.updated' AND actor_id IS NOT NULL AND payload->>'source' = 'release'`, e.orgID); n != 2 {
		t.Fatalf("release move events = %d", n)
	}
	// The release event comes last of the call.
	if n := e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'release.created' AND NOT payload ? 'name' AND NOT payload ? 'version'`, e.orgID); n != 1 {
		t.Fatalf("release.created = %d", n)
	}

	// A repeat changes nothing and emits nothing.
	ev := e.countEvents("release.updated")
	e.must(http.StatusOK, e.do("POST", relPath+"/sync", e.claude, body)).json(t, &res)
	if res.Created || res.Linked != 0 || res.AlreadyLinked != 2 || e.countEvents("release.updated") != ev {
		t.Fatalf("repeat = %+v", res)
	}
	// A new commit links the third issue and moves it by the current stage.
	e.must(http.StatusOK, e.do("POST", relPath+"/sync", e.claude, map[string]any{"version": "2.0.0", "commits": []string{c.Identifier}})).json(t, &res)
	if res.Linked != 1 || e.releaseIssueState(c.Identifier) != "In Testing" {
		t.Fatalf("third = %+v state %s", res, e.releaseIssueState(c.Identifier))
	}
	// Another team's identifier in the list is 400.
	e.must(http.StatusBadRequest, e.do("POST", relPath+"/sync", e.claude, map[string]any{"version": "2.0.0", "issues": []string{"HID-1"}}))

	// Move the release to Production: every issue goes to Done; a repeat is a no-op.
	e.must(http.StatusOK, e.do("POST", relPath+"/sync", e.claude, map[string]any{"version": "2.0.0", "stageId": pl.Stages[1].ID}))
	for _, is := range []tracker.Issue{a, b, c} {
		if got := e.releaseIssueState(is.Identifier); got != "Done" {
			t.Fatalf("%s state = %s", is.Identifier, got)
		}
	}
	// Forward only: back to Staging never moves an issue out of Done.
	var d tracker.ReleaseDetail
	e.must(http.StatusOK, e.do("PATCH", relPath+"/"+res.Release.ID.String(), e.chen, map[string]any{"stageId": pl.Stages[0].ID})).json(t, &d)
	if d.StageID != pl.Stages[0].ID || e.releaseIssueState(a.Identifier) != "Done" {
		t.Fatalf("back = %+v", d)
	}
	// Detail and notes.
	e.must(http.StatusOK, e.do("GET", relPath+"/"+res.Release.ID.String(), e.claude, nil)).json(t, &d)
	if len(d.Issues) != 3 || !strings.Contains(d.Notes, "## Completed") || !strings.Contains(d.Notes, a.Identifier+" alpha") {
		t.Fatalf("detail = %+v", d)
	}
}

func TestReleases_CRUDAndLinks(t *testing.T) {
	e := newEnv(t)
	pl, _ := e.rpSetup()
	var rel tracker.Release
	e.must(http.StatusCreated, e.do("POST", relPath, e.claude, map[string]any{"name": "R", "version": "1"})).json(t, &rel)
	e.must(http.StatusConflict, e.do("POST", relPath, e.claude, map[string]any{"name": "R", "version": "1"}))
	e.must(http.StatusBadRequest, e.do("POST", relPath, e.claude, map[string]any{"name": "R", "version": "a b"}))
	e.must(http.StatusBadRequest, e.do("POST", relPath, e.claude, map[string]any{"name": "R", "version": "2", "stageId": uuid.NewString()}))
	var rel2 tracker.Release
	e.must(http.StatusCreated, e.do("POST", relPath, e.claude, map[string]any{"name": "R2", "version": "2", "stageId": pl.Stages[1].ID})).json(t, &rel2)
	e.must(http.StatusConflict, e.do("PATCH", relPath+"/"+rel2.ID.String(), e.claude, map[string]any{"version": "1"}))

	is := e.createIssue(e.chen, map[string]any{"title": "one"})
	base := relPath + "/" + rel.ID.String()
	e.must(http.StatusBadRequest, e.do("POST", base+"/issues", e.claude, map[string]any{"issues": []string{"ORB-999"}}))
	e.must(http.StatusBadRequest, e.do("POST", base+"/issues", e.claude, map[string]any{"issues": []string{"HID-1"}}))
	var d tracker.ReleaseDetail
	e.must(http.StatusOK, e.do("POST", base+"/issues", e.claude, map[string]any{"issues": []string{is.Identifier}})).json(t, &d)
	if len(d.Issues) != 1 || d.IssueCount != 1 {
		t.Fatalf("detail = %+v", d)
	}
	var list struct {
		Items []tracker.Release `json:"items"`
	}
	e.must(http.StatusOK, e.do("GET", relPath+"?stageId="+pl.Stages[1].ID.String(), e.claude, nil)).json(t, &list)
	if len(list.Items) != 1 || list.Items[0].ID != rel2.ID {
		t.Fatalf("list = %+v", list)
	}
	e.must(http.StatusNoContent, e.do("DELETE", base+"/issues/"+is.Identifier, e.claude, nil))
	e.must(http.StatusNotFound, e.do("DELETE", base+"/issues/"+is.Identifier, e.claude, nil))
	// Delete is admin only; the agent has no admin scope.
	e.must(http.StatusForbidden, e.do("DELETE", base, e.claude, nil))
	e.must(http.StatusNoContent, e.do("DELETE", base, e.chen, nil))
	e.must(http.StatusNotFound, e.do("GET", base, e.chen, nil))
	if e.releaseIssueState(is.Identifier) == "" {
		t.Fatal("issue gone")
	}
	if e.countEvents("release.deleted") != 1 {
		t.Fatal("no release.deleted")
	}
	// A release of another org's team is 404.
	e.newOrg("other", "OTH")
	e.must(http.StatusNotFound, e.do("GET", "/api/v1/orgs/other/teams/OTH/releases/"+rel2.ID.String(), e.chen, nil))
	e.must(http.StatusNotFound, e.do("GET", "/api/v1/orgs/other/teams/ORB/releases", e.chen, nil))
}

func (e *env) hidTeam() {
	e.t.Helper()
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/teams", e.chen, map[string]any{"key": "HID", "name": "Hidden"}))
}

func TestReleases_OtherTeamAndOtherOrg(t *testing.T) {
	e := newEnv(t)
	e.rpSetup()
	e.hidTeam()
	st := e.gwStates("orbit", "HID")
	e.must(http.StatusOK, e.do("PUT", "/api/v1/orgs/orbit/teams/HID/release-pipeline", e.chen, map[string]any{"stages": []map[string]any{{"name": "S", "targetStateId": st["Done"]}}}))
	var other tracker.Release
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/teams/HID/releases", e.chen, map[string]any{"name": "H", "version": "1"})).json(t, &other)
	// A release of HID through the ORB path is 404 on every route.
	id := other.ID.String()
	for _, c := range []struct{ m, p string }{
		{"GET", ""}, {"PATCH", ""}, {"DELETE", ""}, {"POST", "/issues"}, {"DELETE", "/issues/ORB-1"},
	} {
		var body any
		if c.m == "PATCH" {
			body = map[string]any{"name": "x"}
		}
		if c.p == "/issues" {
			body = map[string]any{"issues": []string{"ORB-1"}}
		}
		e.must(http.StatusNotFound, e.do(c.m, relPath+"/"+id+c.p, e.chen, body))
	}
	// The same routes in another org are 404 for an admin of the first org.
	e.newOrg("other", "OTH")
	b := "/api/v1/orgs/other/teams/OTH"
	for _, c := range []struct{ m, p string }{
		{"GET", "/release-pipeline"}, {"PUT", "/release-pipeline"}, {"GET", "/releases"}, {"POST", "/releases"}, {"POST", "/releases/sync"},
		{"GET", "/releases/" + id}, {"PATCH", "/releases/" + id}, {"DELETE", "/releases/" + id},
		{"POST", "/releases/" + id + "/issues"}, {"DELETE", "/releases/" + id + "/issues/OTH-1"},
	} {
		got := e.do(c.m, b+c.p, e.chen, map[string]any{"stages": []any{}, "name": "x", "version": "1", "issues": []string{"OTH-1"}})
		if got.status != http.StatusNotFound && got.status != http.StatusForbidden {
			t.Errorf("%s %s = %d, want 404/403", c.m, c.p, got.status)
		}
	}
	// An ORB issue is not linkable to a release of HID by its identifier: other team's key is 400.
	is := e.createIssue(e.chen, map[string]any{"title": "x"})
	e.must(http.StatusBadRequest, e.do("POST", "/api/v1/orgs/orbit/teams/HID/releases/"+id+"/issues", e.chen, map[string]any{"issues": []string{is.Identifier}}))
}

func TestReleases_ArchivedTargetAndForwardOnly(t *testing.T) {
	e := newEnv(t)
	pl, st := e.rpSetup()
	done := e.createIssue(e.chen, map[string]any{"title": "done"})
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+done.Identifier, e.chen, map[string]any{"state": "Done"}))
	canceled := e.createIssue(e.chen, map[string]any{"title": "canceled"})
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+canceled.Identifier, e.chen, map[string]any{"state": "Canceled"}))
	open := e.createIssue(e.chen, map[string]any{"title": "open"})
	var res tracker.SyncReleaseResult
	e.must(http.StatusCreated, e.do("POST", relPath+"/sync", e.claude, map[string]any{"version": "1", "issues": []string{done.Identifier, canceled.Identifier, open.Identifier}})).json(t, &res)
	if e.releaseIssueState(done.Identifier) != "Done" || e.releaseIssueState(canceled.Identifier) != "Canceled" || e.releaseIssueState(open.Identifier) != "In Testing" {
		t.Fatalf("states: %s %s %s", e.releaseIssueState(done.Identifier), e.releaseIssueState(canceled.Identifier), e.releaseIssueState(open.Identifier))
	}
	// Exactly one move event, the release event is the last of the call.
	var typ string
	if err := e.pool.QueryRow(context.Background(), `SELECT type FROM events WHERE org_id = $1 ORDER BY seq DESC LIMIT 1`, e.orgID).Scan(&typ); err != nil || typ != "release.created" {
		t.Fatalf("last event = %q %v", typ, err)
	}
	if n := e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'issue.updated' AND payload->>'source' = 'release'
		AND payload->>'releaseId' = $2 AND NOT payload ? 'mergeRequest'`, e.orgID, res.Release.ID.String()); n != 1 {
		t.Fatalf("move events = %d", n)
	}
	if n := e.count(`SELECT count(*) FROM issue_state_changes WHERE org_id = $1 AND source = 'system' AND actor_id IS NOT NULL`, e.orgID); n < 1 {
		t.Fatalf("state change rows with an actor = %d", n)
	}

	// An archived target is flagged and never followed.
	if _, err := e.pool.Exec(context.Background(), `UPDATE workflow_states SET archived_at = now() WHERE id = $1`, st["Done"]); err != nil {
		t.Fatal(err)
	}
	got := e.rpGet()
	if got.Stages[1].Problem == nil || *got.Stages[1].Problem != "state_archived" || got.Stages[0].Problem != nil {
		t.Fatalf("pipeline = %+v", got.Stages)
	}
	e.must(http.StatusOK, e.do("PATCH", relPath+"/"+res.Release.ID.String(), e.chen, map[string]any{"stageId": pl.Stages[1].ID}))
	if e.releaseIssueState(open.Identifier) != "In Testing" {
		t.Fatalf("moved into an archived state: %s", e.releaseIssueState(open.Identifier))
	}
}

func (e *env) rpGet() tracker.ReleasePipeline {
	e.t.Helper()
	var pl tracker.ReleasePipeline
	e.must(http.StatusOK, e.do("GET", rpPath, e.chen, nil)).json(e.t, &pl)
	return pl
}

func TestReleases_LateLinkAndCaps(t *testing.T) {
	e := newEnv(t)
	pl, _ := e.rpSetup()
	var rel tracker.Release
	e.must(http.StatusCreated, e.do("POST", relPath, e.chen, map[string]any{"name": "P", "version": "9", "stageId": pl.Stages[1].ID})).json(t, &rel)
	is := e.createIssue(e.chen, map[string]any{"title": "late"})
	e.must(http.StatusOK, e.do("POST", relPath+"/"+rel.ID.String()+"/issues", e.chen, map[string]any{"issues": []string{is.Identifier}}))
	if e.releaseIssueState(is.Identifier) != "Done" {
		t.Fatalf("late link state = %s", e.releaseIssueState(is.Identifier))
	}
	// Caps.
	refs := make([]string, 101)
	for i := range refs {
		refs[i] = "ORB-" + strconv.Itoa(i+1)
	}
	e.must(http.StatusBadRequest, e.do("POST", relPath+"/"+rel.ID.String()+"/issues", e.chen, map[string]any{"issues": refs}))
	big := make([]string, 501)
	for i := range big {
		big[i] = "ORB-" + strconv.Itoa(i+1)
	}
	e.must(http.StatusBadRequest, e.do("POST", relPath+"/sync", e.claude, map[string]any{"version": "c", "issues": big}))
	// A large body of distinct keys in commits is refused fast and holds no release.
	var sb strings.Builder
	for i := 1; i <= 50000; i++ {
		sb.WriteString("ORB-" + strconv.Itoa(i) + " ")
	}
	start := time.Now()
	e.must(http.StatusBadRequest, e.do("POST", relPath+"/sync", e.claude, map[string]any{"version": "d", "commits": []string{sb.String()}}))
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %v", d)
	}
	if n := e.count(`SELECT count(*) FROM releases WHERE org_id = $1 AND version IN ('c', 'd')`, e.orgID); n != 0 {
		t.Fatalf("a refused sync made %d releases", n)
	}
	// List limit.
	e.must(http.StatusBadRequest, e.do("GET", relPath+"?limit=201", e.chen, nil))
	var list struct {
		Items []tracker.Release `json:"items"`
	}
	e.must(http.StatusCreated, e.do("POST", relPath, e.chen, map[string]any{"name": "Q", "version": "10"}))
	e.must(http.StatusOK, e.do("GET", relPath+"?limit=1", e.chen, nil)).json(t, &list)
	if len(list.Items) != 1 || list.Items[0].Version != "10" {
		t.Fatalf("list = %+v", list)
	}
}

func TestReleases_TeamDeleteCascades(t *testing.T) {
	e := newEnv(t)
	e.hidTeam()
	st := e.gwStates("orbit", "HID")
	e.must(http.StatusOK, e.do("PUT", "/api/v1/orgs/orbit/teams/HID/release-pipeline", e.chen, map[string]any{"stages": []map[string]any{{"name": "S", "targetStateId": st["Done"]}}}))
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/teams/HID/releases", e.chen, map[string]any{"name": "H", "version": "1"}))
	before := e.countEvents("release.deleted")
	e.must(http.StatusNoContent, e.do("DELETE", "/api/v1/orgs/orbit/teams/HID", e.chen, nil))
	if n := e.count(`SELECT (SELECT count(*) FROM releases) + (SELECT count(*) FROM release_stages)`); n != 0 {
		t.Fatalf("rows left = %d", n)
	}
	if e.countEvents("release.deleted") != before {
		t.Fatal("a team delete emitted release.deleted")
	}
}

// LAUN-398 (decisions-T137 #1): the list has a keyset cursor.
func TestReleases_ListCursor(t *testing.T) {
	e := newEnv(t)
	e.rpSetup()
	for _, v := range []string{"1", "2", "3", "4", "5"} {
		e.must(http.StatusCreated, e.do("POST", relPath, e.chen, map[string]any{"name": "R" + v, "version": v}))
	}
	var seen []string
	cur := ""
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("cursor never ends")
		}
		var page struct {
			Items      []tracker.Release `json:"items"`
			NextCursor *string           `json:"nextCursor"`
		}
		p := relPath + "?limit=2"
		if cur != "" {
			p += "&cursor=" + cur
		}
		e.must(http.StatusOK, e.do("GET", p, e.claude, nil)).json(t, &page)
		for _, r := range page.Items {
			seen = append(seen, r.Version)
		}
		if page.NextCursor == nil {
			break
		}
		if len(page.Items) != 2 {
			t.Fatalf("a page with a cursor holds %d items", len(page.Items))
		}
		cur = *page.NextCursor
	}
	if strings.Join(seen, ",") != "5,4,3,2,1" {
		t.Fatalf("seen = %v", seen)
	}
	e.must(http.StatusBadRequest, e.do("GET", relPath+"?cursor=nonsense", e.chen, nil))
	// A WELL-FORMED cursor (valid time and id) of another list kind is refused by the kind check.
	other := base64.RawURLEncoding.EncodeToString([]byte(`{"o":"updatedAt","t":"2026-12-01T00:00:00Z","id":"` + uuid.NewString() + `"}`))
	e.must(http.StatusBadRequest, e.do("GET", relPath+"?cursor="+other, e.chen, nil))
	own := base64.RawURLEncoding.EncodeToString([]byte(`{"o":"release","t":"2999-01-01T00:00:00Z","id":"` + uuid.NewString() + `"}`))
	e.must(http.StatusOK, e.do("GET", relPath+"?cursor="+own, e.chen, nil))
	// A hidden or other-org team stays 404 with a cursor.
	e.newOrg("other", "OTH")
	e.must(http.StatusNotFound, e.do("GET", "/api/v1/orgs/other/teams/ORB/releases?cursor="+cur, e.chen, nil))
}

// Two releases with the same created_at straddle a page boundary: none is lost or repeated.
func TestReleases_ListCursorEqualTimes(t *testing.T) {
	e := newEnv(t)
	e.rpSetup()
	for _, v := range []string{"1", "2", "3", "4"} {
		e.must(http.StatusCreated, e.do("POST", relPath, e.chen, map[string]any{"name": "R" + v, "version": v}))
	}
	e.exec(`UPDATE releases SET created_at = '2026-12-01T00:00:00Z' WHERE org_id = $1 AND version IN ('2', '3')`, e.orgID)
	seen := map[string]int{}
	cur := ""
	for pages := 0; pages < 6; pages++ {
		var page struct {
			Items      []tracker.Release `json:"items"`
			NextCursor *string           `json:"nextCursor"`
		}
		p := relPath + "?limit=1"
		if cur != "" {
			p += "&cursor=" + cur
		}
		e.must(http.StatusOK, e.do("GET", p, e.chen, nil)).json(t, &page)
		for _, r := range page.Items {
			seen[r.Version]++
		}
		if page.NextCursor == nil {
			break
		}
		cur = *page.NextCursor
	}
	if len(seen) != 4 {
		t.Fatalf("seen = %v", seen)
	}
	for v, n := range seen {
		if n != 1 {
			t.Fatalf("release %s seen %d times", v, n)
		}
	}
}

// A member who cannot see team HID gets 404 on its release list, with and without a cursor.
func TestReleases_HiddenTeamWithCursor(t *testing.T) {
	f := newTeamFixture(t)
	cur := base64.RawURLEncoding.EncodeToString([]byte(`{"o":"release","t":"2026-12-01T00:00:00Z","id":"` + uuid.NewString() + `"}`))
	for _, q := range []string{"", "?cursor=" + cur, "?limit=1"} {
		if r := f.e.do("GET", f.orgPath("/teams/HID/releases"+q), f.restricted, nil); r.status != http.StatusNotFound {
			t.Errorf("hidden team %q: %d %s", q, r.status, r.body)
		}
	}
	if r := f.e.do("GET", f.orgPath("/teams/ORB/releases"), f.restricted, nil); r.status != http.StatusOK {
		t.Errorf("visible team: %d", r.status)
	}
}
