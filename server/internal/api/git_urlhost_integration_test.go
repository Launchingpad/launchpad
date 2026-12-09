package api

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"devops/internal/bitbucket"
	"devops/internal/tracker"
)

// LAUN-243: a change request URL from a webhook payload is stored only when its
// host is the connection's web host. Otherwise the change request is linked
// with no web URL and no link attachment. The pure host rules have their own
// table test (internal/scm); these tests check the wiring for the three
// parsers against a real database.

type urlCase struct {
	name, url string
	stored    bool
}

// ghURLCases use the github.com connection of newGHEnv.
func ghURLCases() []urlCase {
	return []urlCase{
		{"match", "https://github.com/example-org/example-app/pull/17", true},
		{"uppercase host", "https://GitHub.com/example-org/example-app/pull/17", true},
		{"mismatch", "https://evil.example/example-org/example-app/pull/17", false},
		{"lookalike suffix", "https://github.com.evil.example/example-org/example-app/pull/17", false},
		{"lookalike prefix", "https://evilgithub.com/example-org/example-app/pull/17", false},
		{"other port", "https://github.com:8443/example-org/example-app/pull/17", false},
		{"idn lookalike", "https://gıthub.com/example-org/example-app/pull/17", false},
	}
}

// linkedAsWanted: the harness counts a link by its attachment, which only a
// stored URL makes (the mr_links row is checked by assertUnlinkedURL). The issue
// moves in every case.
func linkedAsWanted(r hookOutcome, stored bool) bool {
	wantLinked := 0
	if stored {
		wantLinked = 1
	}
	return r.Status == tracker.WebhookProcessed && len(r.Linked) == wantLinked && len(r.Moved) == 1
}

func assertUnlinkedURL(t *testing.T, e *env, is tracker.Issue, got tracker.Issue, wantURL string, stored bool) {
	t.Helper()
	if stored {
		if n := e.count(`SELECT count(*) FROM mr_links WHERE issue_id = $1 AND url = $2`, is.ID, wantURL); n != 1 {
			t.Fatalf("mr_links with url %q = %d, want 1", wantURL, n)
		}
		if len(got.Attachments) != 1 {
			t.Fatalf("attachments = %d, want 1", len(got.Attachments))
		}
		return
	}
	if n := e.count(`SELECT count(*) FROM mr_links WHERE issue_id = $1 AND url = ''`, is.ID); n != 1 {
		t.Fatalf("mr_links with an empty url = %d, want 1 (linked without a web URL)", n)
	}
	if len(got.Attachments) != 0 {
		t.Fatalf("attachments = %+v, want none", got.Attachments)
	}
}

func TestGithubWebhook_URLHost(t *testing.T) {
	for _, tc := range ghURLCases() {
		t.Run(tc.name, func(t *testing.T) {
			g := newGHEnv(t, 0, 0, true, envOpts{})
			g.setup()
			is := g.createIssue(g.chen, map[string]any{"title": "Fix login redirect"})
			g.setState(is.Identifier, "Todo")
			body := ghFixture(t, "pr_ready_for_review.json", func(m map[string]any) {
				ghNaming(is.Identifier, "")(m)
				m["pull_request"].(map[string]any)["html_url"] = tc.url
			})
			r := g.ghResult(g.ghHook("orbit", ghSecret, uuid.NewString(), body), http.StatusOK)
			if !linkedAsWanted(r, tc.stored) {
				t.Fatalf("result = %+v, want the issue moved whatever the URL (and a link attachment only for a stored URL)", r)
			}
			assertUnlinkedURL(t, g.env, is, g.issueFull(is.Identifier), tc.url, tc.stored)
			if g.issueFull(is.Identifier).State.Name != "In Review" {
				t.Fatal("the issue did not move")
			}
		})
	}
}

// An event with a foreign URL on a link that has a good URL keeps the stored one.
func TestGithubWebhook_ForeignURLKeepsStoredURL(t *testing.T) {
	g := newGHEnv(t, 0, 0, true, envOpts{})
	g.setup()
	is := g.createIssue(g.chen, map[string]any{"title": "Fix login redirect"})
	good := "https://github.com/example-org/example-app/pull/17"
	g.ghResult(g.ghHook("orbit", ghSecret, uuid.NewString(), ghFixture(t, "pr_ready_for_review.json", ghNaming(is.Identifier, ""))), http.StatusOK)
	g.ghResult(g.ghHook("orbit", ghSecret, uuid.NewString(), ghFixture(t, "pr_closed_merged.json", func(m map[string]any) {
		ghNaming(is.Identifier, "")(m)
		m["pull_request"].(map[string]any)["html_url"] = "https://evil.example/x/pull/17"
	})), http.StatusOK)
	if n := g.count(`SELECT count(*) FROM mr_links WHERE issue_id = $1 AND url = $2 AND state = 'merged'`, is.ID, good); n != 1 {
		t.Fatalf("merged link with the stored URL = %d, want 1", n)
	}
}

func TestGitlabWebhook_URLHost(t *testing.T) {
	cases := []urlCase{
		{"match", "https://gitlab.example.com/example-org/example-app/-/merge_requests/17", true},
		{"uppercase host", "https://GitLab.Example.COM/example-org/example-app/-/merge_requests/17", true},
		{"mismatch", "https://evil.example/example-org/example-app/-/merge_requests/17", false},
		{"lookalike", "https://gitlab.example.com.evil.example/example-org/example-app/-/merge_requests/17", false},
		{"other port", "https://gitlab.example.com:8443/example-org/example-app/-/merge_requests/17", false},
		{"idn lookalike", "https://gitlab.exаmple.com/example-org/example-app/-/merge_requests/17", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.glSetup("orbit", e.chen)
			is := e.createIssue(e.chen, map[string]any{"title": "Fix login redirect"})
			e.setState(is.Identifier, "Todo")
			r := e.hookResult(e.hook("orbit", glSecret, uuid.NewString(), glFixture(t, "mr_open.json", func(a map[string]any) {
				naming(is.Identifier, "")(a)
				a["url"] = tc.url
			})), http.StatusOK)
			if !linkedAsWanted(r, tc.stored) {
				t.Fatalf("result = %+v, want the issue moved whatever the URL (and a link attachment only for a stored URL)", r)
			}
			assertUnlinkedURL(t, e, is, e.issueFull(is.Identifier), tc.url, tc.stored)
		})
	}
}

// User info stays a 400 (the syntax check comes first and rolls back).
func TestGitlabWebhook_URLUserInfoRefused(t *testing.T) {
	e := newEnv(t)
	e.glSetup("orbit", e.chen)
	is := e.createIssue(e.chen, map[string]any{"title": "x"})
	e.must(http.StatusBadRequest, e.hook("orbit", glSecret, uuid.NewString(), glFixture(t, "mr_open.json", func(a map[string]any) {
		naming(is.Identifier, "")(a)
		a["url"] = "https://user@gitlab.example.com/example-org/example-app/-/merge_requests/17"
	})))
}

func TestBitbucketWebhook_URLHost(t *testing.T) {
	cases := []urlCase{
		{"match", "https://bitbucket.org/example-org/example-app/pull-requests/17", true},
		{"uppercase host", "https://BitBucket.org/example-org/example-app/pull-requests/17", true},
		{"mismatch", "https://evil.example/example-org/example-app/pull-requests/17", false},
		{"lookalike", "https://bitbucket.org.evil.example/example-org/example-app/pull-requests/17", false},
		{"other port", "https://bitbucket.org:7990/example-org/example-app/pull-requests/17", false},
		{"idn lookalike", "https://bitbucket.пrg/example-org/example-app/pull-requests/17", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := newBBEnv(t, envOpts{})
			b.setup()
			is := b.createIssue(b.chen, map[string]any{"title": "Fix login redirect"})
			b.setState(is.Identifier, "Todo")
			r := b.send(bitbucket.EventCloudCreated, "cloud_pr_created.json", func(m map[string]any) {
				bbNaming(is.Identifier, "")(m)
				pr := m["pullrequest"].(map[string]any)
				pr["links"].(map[string]any)["html"].(map[string]any)["href"] = tc.url
			})
			if !linkedAsWanted(r, tc.stored) {
				t.Fatalf("result = %+v, want the issue moved whatever the URL (and a link attachment only for a stored URL)", r)
			}
			assertUnlinkedURL(t, b.env, is, b.issueFull(is.Identifier), tc.url, tc.stored)
		})
	}
}
