package api

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"devops/internal/gitapi/gitapitest"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// LAUN-333 (decisions-T55): the diff of a linked change request.

const diffSecretLine = "+launchpad_secret_source_line_0123456789"

// diffHost is a GitHub Enterprise shaped host: /user and the pull request
// files of repository 4242.
type diffHost struct {
	*gitapitest.Fake
	status atomic.Int32
	auth   atomic.Value
}

func newDiffHost(t *testing.T) *diffHost {
	t.Helper()
	h := &diffHost{}
	h.status.Store(200)
	h.Fake = gitapitest.NewFake(t, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/api/v3/user":
			w.Header().Set("X-OAuth-Scopes", "repo, admin:repo_hook")
			gitapitest.JSON(w, 200, map[string]string{"login": "octo"})
			return true
		case "/api/v3/repositories/4242/pulls/7/files":
			h.auth.Store(r.Header.Get("Authorization"))
			if st := int(h.status.Load()); st != 200 {
				gitapitest.JSON(w, st, map[string]string{"message": "secret host text must never be echoed"})
				return true
			}
			// The shape of GitHub's "List pull requests files" documentation.
			gitapitest.JSON(w, 200, []map[string]any{
				{"filename": "src/app.go", "status": "modified", "additions": 1, "deletions": 1,
					"patch": "@@ -1,2 +1,2 @@\n context\n-old line\n" + diffSecretLine},
				{"filename": "logo.png", "status": "added", "additions": 0, "deletions": 0},
			})
			return true
		}
		return false
	})
	return h
}

type diffEnv struct {
	*gitEnv
	host  *diffHost
	issue tracker.Issue
	other tracker.Issue
	link  uuid.UUID
	integ uuid.UUID
}

func newDiffEnv(t *testing.T) *diffEnv {
	t.Helper()
	g := newGitEnv(t, gitEnvOpts{})
	d := &diffEnv{gitEnv: g, host: newDiffHost(t)}
	gi := g.tokenCreate(&fakeHost{Fake: d.host.Fake})
	d.integ = gi.ID
	d.issue = g.createIssue(g.chen, map[string]any{"title": "has a change request"})
	d.other = g.createIssue(g.chen, map[string]any{"title": "has none"})
	d.link = d.addLink(d.issue.ID, "sha-1")
	return d
}

func (d *diffEnv) addLink(issue uuid.UUID, sha string) uuid.UUID {
	d.t.Helper()
	var id uuid.UUID
	err := d.pool.QueryRow(context.Background(), `INSERT INTO mr_links
		(org_id, issue_id, integration_id, repo_key, repo_path, number, url, title, state, head_sha)
		VALUES ($1, $2, $3, '4242', 'octo/app', 7, 'https://git.example.com/octo/app/pull/7', 'Fix it', 'opened', $4) RETURNING id`,
		d.orgID, issue, d.integ, sha).Scan(&id)
	if err != nil {
		d.t.Fatal(err)
	}
	return id
}

func (d *diffEnv) path(issue string, link uuid.UUID) string {
	return "/api/v1/orgs/orbit/issues/" + issue + "/change-requests/" + link.String() + "/diff"
}

func TestChangeRequestDiff_ReadsCachesAndKeepsNoSource(t *testing.T) {
	d := newDiffEnv(t)
	events := d.count(`SELECT count(*) FROM events`)
	r := d.must(http.StatusOK, d.do("GET", d.path(d.issue.Identifier, d.link), d.chen, nil))
	if cc := r.header.Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	var got tracker.ChangeRequestDiff
	r.json(t, &got)
	if len(got.Files) != 2 || got.Truncated || got.HeadSHA != "sha-1" || got.URL == "" {
		t.Fatalf("diff = %+v", got)
	}
	if f := got.Files[0]; f.Path != "src/app.go" || f.Patch == nil || !strings.Contains(*f.Patch, diffSecretLine) || f.Additions != 1 || f.Deletions != 1 {
		t.Fatalf("file 0 = %+v", f)
	}
	if got.Files[1].Patch != nil || got.Files[1].Status != "added" {
		t.Fatalf("a file with no patch: %+v", got.Files[1])
	}
	// The connection's token went to the host, not the caller's.
	if a, _ := d.host.auth.Load().(string); a != "Bearer "+gitToken && a != "token "+gitToken {
		t.Fatalf("host got %q", a)
	}
	// An agent token (write scope) may read it; a second read is the cache.
	d.must(http.StatusOK, d.do("GET", d.path(d.issue.ID.String(), d.link), d.claude, nil))
	if n := d.host.Count("GET /api/v3/repositories/4242/pulls/7/files"); n != 1 {
		t.Fatalf("host reads = %d, want 1 (cache)", n)
	}
	// A new head sha is a new key.
	if _, err := d.pool.Exec(context.Background(), `UPDATE mr_links SET head_sha = 'sha-2' WHERE id = $1`, d.link); err != nil {
		t.Fatal(err)
	}
	d.must(http.StatusOK, d.do("GET", d.path(d.issue.Identifier, d.link), d.chen, nil))
	if n := d.host.Count("GET /api/v3/repositories/4242/pulls/7/files"); n != 2 {
		t.Fatalf("host reads = %d, want 2 after a new head", n)
	}
	// No source in the log, no event, no stored copy.
	if strings.Contains(d.logs.String(), "launchpad_secret_source_line") || strings.Contains(d.logs.String(), gitToken) {
		t.Fatal("source text or token in the server log")
	}
	if n := d.count(`SELECT count(*) FROM events`); n != events {
		t.Fatalf("the diff route emitted %d events", n-events)
	}
	if rawContains(d.gitEnv, `SELECT count(*) FROM mr_links m WHERE m::text LIKE '%launchpad_secret_source_line%'`) {
		t.Fatal("source text is stored")
	}
}

func TestChangeRequestDiff_NotFoundCases(t *testing.T) {
	d := newDiffEnv(t)
	// A link that is not on this issue, a made-up link, a malformed link, a made-up issue.
	d.must(http.StatusNotFound, d.do("GET", d.path(d.other.Identifier, d.link), d.chen, nil))
	d.must(http.StatusNotFound, d.do("GET", d.path(d.issue.Identifier, uuid.New()), d.chen, nil))
	d.must(http.StatusNotFound, d.do("GET", "/api/v1/orgs/orbit/issues/"+d.issue.Identifier+"/change-requests/nope/diff", d.chen, nil))
	d.must(http.StatusNotFound, d.do("GET", d.path("ORB-999", d.link), d.chen, nil))
	// Cross-org: another org's admin, by its own path and by orbit's.
	org2 := d.newOrg("acme", "ACME")
	admin2 := d.newUser("acmeadmin")
	d.addMember(org2, admin2.ID, "admin")
	tok2, _ := d.newToken(admin2.ID, tokenOpts{pin: &org2})
	d.must(http.StatusNotFound, d.do("GET", d.path(d.issue.Identifier, d.link), tok2, nil))
	d.must(http.StatusNotFound, d.do("GET", "/api/v1/orgs/acme/issues/"+d.issue.ID.String()+"/change-requests/"+d.link.String()+"/diff", tok2, nil))
	if n := d.host.Count("GET /api/v3/repositories/"); n != 0 {
		t.Fatalf("a 404 reached the host %d times", n)
	}
}

func TestChangeRequestDiff_ProviderFailuresAreFixed(t *testing.T) {
	d := newDiffEnv(t)
	d.host.status.Store(401)
	r := d.must(http.StatusBadGateway, d.do("GET", d.path(d.issue.Identifier, d.link), d.chen, nil))
	if code := r.errCode(t); code != "provider_unauthorized" {
		t.Fatalf("code = %s", code)
	}
	for _, s := range []string{"secret host text", gitToken} {
		if strings.Contains(string(r.body), s) || strings.Contains(d.logs.String(), s) {
			t.Fatalf("%q leaked", s)
		}
	}
	// A failure is not cached: the host mends, the next read works.
	d.host.status.Store(200)
	d.must(http.StatusOK, d.do("GET", d.path(d.issue.Identifier, d.link), d.chen, nil))
}

func TestChangeRequestDiff_WebhookOnlyConnectionIs409(t *testing.T) {
	d := newDiffEnv(t)
	var web tracker.GitIntegrationCreated
	d.must(http.StatusCreated, d.create(map[string]any{"provider": "github", "baseUrl": "https://github.com"})).json(t, &web)
	var link uuid.UUID
	if err := d.pool.QueryRow(context.Background(), `INSERT INTO mr_links (org_id, issue_id, integration_id, repo_key, number, url, state)
		VALUES ($1, $2, $3, '9', 1, 'https://github.com/o/r/pull/1', 'opened') RETURNING id`, d.orgID, d.other.ID, web.ID).Scan(&link); err != nil {
		t.Fatal(err)
	}
	d.must(http.StatusConflict, d.do("GET", d.path(d.other.Identifier, link), d.chen, nil))
}

// The cache sits AFTER the visibility check: an admin fills it, then a member
// who cannot see the issue's team still gets the 404 of a missing issue.
func TestChangeRequestDiff_CacheNeverServesAHiddenTeam(t *testing.T) {
	d := newDiffEnv(t)
	d.must(http.StatusCreated, d.do("POST", "/api/v1/orgs/orbit/teams", d.chen, map[string]any{"key": "HID", "name": "Hidden"}))
	hid := d.createIssue(d.chen, map[string]any{"team": "HID", "title": "hidden plan"})
	link := d.addLink(hid.ID, "sha-hid")
	rita := testdb.AddMember(t, d.pool, d.orgID, "rita", "member")
	ritaTok, _ := d.newToken(rita, tokenOpts{pin: &d.orgID})

	d.must(http.StatusOK, d.do("GET", d.path(hid.Identifier, link), ritaTok, nil)) // visible while access is "all"; fills the cache
	d.must(http.StatusOK, d.do("PUT", accessPath("rita"), d.chen, map[string]any{"teamAccess": "selected", "teams": []string{testdb.TeamKey}}))
	for _, ref := range []string{hid.Identifier, hid.ID.String()} {
		d.must(http.StatusNotFound, d.do("GET", d.path(ref, link), ritaTok, nil))
	}
	d.must(http.StatusOK, d.do("GET", d.path(hid.Identifier, link), d.chen, nil))
	if n := d.host.Count("GET /api/v3/repositories/4242/pulls/7/files"); n != 1 {
		t.Fatalf("host reads = %d, want 1 (the cache served the admin)", n)
	}
}
