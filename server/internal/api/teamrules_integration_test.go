package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/dbq"
	"devops/internal/storage/storagetest"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// Test B of decisions-T20 #18 (the skeleton of ticket 2b): every Enforced rule
// is called by a restricted member with a sample that names a hidden object,
// and so is every reference the rule covers (Refs). Build tickets 3 to 8 add
// the samples when they flip a rule's Enforced flag; an Enforced rule, or one
// of its Refs, with no sample fails.

// teamFixture: team A (ORB) is visible to the restricted member, team B (HID)
// is hidden, and B holds one object of each kind the samples name.
type teamFixture struct {
	e *env
	// restricted sees team ORB only; member sees every team (team_access
	// 'all'); outsider is an admin of another org. Each token has every
	// scope, so a refusal comes from the role or the team, not the scope.
	restricted, member, outsider string
	// hidden maps a path parameter to the reference of an object in team B.
	hidden map[string]string
	// marks are strings of team B's objects that no list for the restricted
	// member may contain.
	marks []string
	// visible is an issue of team ORB, the target of the body-reference samples.
	visible string
	// hiddenState and hiddenLabel are a workflow state and a team label of HID.
	hiddenState, hiddenLabel string
	// child is an ORB issue whose parent is the hidden issue and whose project
	// and milestone are the hidden ones: the restricted member reads it with
	// parent, projectId and milestoneId null (#40, #42).
	child string
	// hiddenAssignee is a member assigned only to the hidden issue.
	hiddenAssignee string
	// hiddenDelegate is an agent delegated only the hidden issue (LAUN-265).
	hiddenDelegate string
	// plan holds the planning objects of ticket 5 (addPlanningFixture).
	plan *planningFixture
	// inits holds the initiatives of LAUN-271 (addInitiativeFixture).
	inits *initiativeFixture
	// inbox holds the restricted member's notification rows and settings of
	// ticket 7 (addNotifyFixture).
	inbox *notifyFixture
	// restrictedID is the restricted member's user id; orbID and hidID are
	// the two teams.
	restrictedID, orbID, hidID uuid.UUID
	// limited: f.restricted is a team-limited token (limitRestricted), which
	// the delivery and notification routes refuse (T67 #10).
	limited bool
}

// teamSample is one request that names a hidden object, and the same request
// with a made-up reference in its place.
type teamSample struct {
	// Kind is how the answer is judged: path (404), body (400), filter (200
	// or 400, never 5xx) or list (no mark of team B). Empty: the rule's kind.
	Kind              ruleKind
	Method            string
	Path, MissingPath string
	Body, MissingBody any
	HiddenRef, Made   string // the echoed references, replaced before the bodies are compared
	// Snapshot reads the row a refused write must leave as it was (#18, "the
	// hidden row unchanged"). Test B also checks that no event was written.
	Snapshot func() string
	// Check, when set, judges the hidden answer's body further (a count, a
	// redacted field) and returns a problem or "".
	Check func(body []byte) string
	// Also are more samples of the same rule or Ref, judged the same way.
	Also []teamSample
	// Status, when set, is the status a body sample's two answers must have
	// instead of 400: the answer an unknown reference gets today (#10).
	Status int
	// Stream: the route is an SSE stream; it is read from seq 0 up to a
	// marker event the caller can see (readStream).
	Stream bool
}

// teamRuleSamples: one per Enforced rule that is not none or admin, keyed as
// teamRules, and one per Ref, keyed "<rule key> <ref>". A sample may exist
// before its rule is Enforced; Test B runs it only once the flag is on, and
// TestTeamRules_SamplesRun runs every sample today to show it is well formed.
var teamRuleSamples = map[string]func(f *teamFixture) teamSample{
	"GET /teams/{team}": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/teams/" + f.hidden["team"]), MissingPath: f.orgPath("/teams/ZZZ"),
			HiddenRef: f.hidden["team"], Made: "ZZZ"}
	},
	// The fixture's default team is the hidden team: these find its key if
	// GetOrgFull or ListOrgsForUser names it.
	"GET /": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("")}
	},
	"GET /api/v1/orgs": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: "/api/v1/orgs"}
	},
	"GET /teams": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/teams")}
	},
	"GET /teams/{team}/states": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/teams/" + f.hidden["team"] + "/states"), MissingPath: f.orgPath("/teams/ZZZ/states"),
			HiddenRef: f.hidden["team"], Made: "ZZZ"}
	},
	// LAUN-244: a hidden team's git workflow is the 404 of a made-up team.
	"GET /teams/{team}/git-workflow": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/teams/" + f.hidden["team"] + "/git-workflow"), MissingPath: f.orgPath("/teams/ZZZ/git-workflow"),
			HiddenRef: f.hidden["team"], Made: "ZZZ"}
	},
	// LAUN-308: a hidden team's pipeline and releases are the 404 of a made-up team.
	"GET /teams/{team}/release-pipeline": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/teams/" + f.hidden["team"] + "/release-pipeline"), MissingPath: f.orgPath("/teams/ZZZ/release-pipeline"),
			HiddenRef: f.hidden["team"], Made: "ZZZ"}
	},
	"GET /teams/{team}/releases": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/teams/" + f.hidden["team"] + "/releases"), MissingPath: f.orgPath("/teams/ZZZ/releases"),
			HiddenRef: f.hidden["team"], Made: "ZZZ"}
	},
	"POST /teams/{team}/releases": func(f *teamFixture) teamSample {
		return teamSample{Method: "POST", Path: f.orgPath("/teams/" + f.hidden["team"] + "/releases"), MissingPath: f.orgPath("/teams/ZZZ/releases"),
			Body: map[string]any{"name": "r", "version": "1"}, MissingBody: map[string]any{"name": "r", "version": "1"},
			HiddenRef: f.hidden["team"], Made: "ZZZ"}
	},
	"POST /teams/{team}/releases/sync": func(f *teamFixture) teamSample {
		return teamSample{Method: "POST", Path: f.orgPath("/teams/" + f.hidden["team"] + "/releases/sync"), MissingPath: f.orgPath("/teams/ZZZ/releases/sync"),
			Body: map[string]any{"version": "1"}, MissingBody: map[string]any{"version": "1"}, HiddenRef: f.hidden["team"], Made: "ZZZ"}
	},
	"GET /teams/{team}/releases/{release}": func(f *teamFixture) teamSample {
		id := "01900000-0000-7000-8000-000000000001"
		return teamSample{Method: "GET", Path: f.orgPath("/teams/" + f.hidden["team"] + "/releases/" + id), MissingPath: f.orgPath("/teams/ZZZ/releases/" + id),
			HiddenRef: f.hidden["team"], Made: "ZZZ"}
	},
	"PATCH /teams/{team}/releases/{release}": func(f *teamFixture) teamSample {
		id := "01900000-0000-7000-8000-000000000001"
		return teamSample{Method: "PATCH", Path: f.orgPath("/teams/" + f.hidden["team"] + "/releases/" + id), MissingPath: f.orgPath("/teams/ZZZ/releases/" + id),
			Body: map[string]any{"name": "x"}, MissingBody: map[string]any{"name": "x"}, HiddenRef: f.hidden["team"], Made: "ZZZ"}
	},
	"POST /teams/{team}/releases/{release}/issues": func(f *teamFixture) teamSample {
		id := "01900000-0000-7000-8000-000000000001"
		return teamSample{Method: "POST", Path: f.orgPath("/teams/" + f.hidden["team"] + "/releases/" + id + "/issues"), MissingPath: f.orgPath("/teams/ZZZ/releases/" + id + "/issues"),
			Body: map[string]any{"issues": []string{"HID-1"}}, MissingBody: map[string]any{"issues": []string{"HID-1"}}, HiddenRef: f.hidden["team"], Made: "ZZZ"}
	},
	"DELETE /teams/{team}/releases/{release}/issues/{issue}": func(f *teamFixture) teamSample {
		id := "01900000-0000-7000-8000-000000000001"
		return teamSample{Method: "DELETE", Path: f.orgPath("/teams/" + f.hidden["team"] + "/releases/" + id + "/issues/HID-1"), MissingPath: f.orgPath("/teams/ZZZ/releases/" + id + "/issues/HID-1"),
			HiddenRef: f.hidden["team"], Made: "ZZZ"}
	},
	// LAUN-283: a hidden team's Triage settings are the 404 of a made-up team.
	"GET /teams/{team}/triage": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/teams/" + f.hidden["team"] + "/triage"), MissingPath: f.orgPath("/teams/ZZZ/triage"),
			HiddenRef: f.hidden["team"], Made: "ZZZ"}
	},
	// LAUN-282: a hidden team's triage rules, and their preview, are the 404 of a made-up team.
	"GET /teams/{team}/triage-rules": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/teams/" + f.hidden["team"] + "/triage-rules"), MissingPath: f.orgPath("/teams/ZZZ/triage-rules"),
			HiddenRef: f.hidden["team"], Made: "ZZZ"}
	},
	"POST /teams/{team}/triage-rules/preview": func(f *teamFixture) teamSample {
		body := map[string]any{"issue": "ZZZ-1"}
		return teamSample{Method: "POST", Path: f.orgPath("/teams/" + f.hidden["team"] + "/triage-rules/preview"), MissingPath: f.orgPath("/teams/ZZZ/triage-rules/preview"),
			Body: body, MissingBody: body, HiddenRef: f.hidden["team"], Made: "ZZZ"}
	},
	// LAUN-309: the Reviews page. A hidden team filter is the 404 of a made-up one.
	"GET /me/reviews": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/me/reviews?role=reviewer")}
	},
	"GET /me/reviews team": func(f *teamFixture) teamSample {
		s := f.filter("/me/reviews?role=author&team=", f.hidden["team"], "ZZZ")
		s.Kind = rulePath
		return s
	},
	"GET /agent-guidance": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/agent-guidance")}
	},
	// An unknown ?team= on these two lists is 404 today; a hidden team is the
	// same 404, byte for byte.
	"GET /agent-guidance team": func(f *teamFixture) teamSample {
		s := f.filter("/agent-guidance?team=", f.hidden["team"], "ZZZ")
		s.Kind = rulePath
		return s
	},
	// LAUN-278: a template that names a hidden team is not listed and is the 404 of a made-up id.
	"GET /project-templates": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/project-templates")}
	},
	"GET /project-templates team": func(f *teamFixture) teamSample {
		s := f.filter("/project-templates?team=", f.hidden["team"], "ZZZ")
		s.Kind = rulePath
		return s
	},
	"GET /project-templates/{template}": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		return teamSample{Method: "GET", Path: f.orgPath("/project-templates/" + f.hidden["ptemplate"]), MissingPath: f.orgPath("/project-templates/" + made),
			HiddenRef: f.hidden["ptemplate"], Made: made}
	},
	// LAUN-383: a hidden team's document template is not listed and is the 404 of a made-up id.
	"GET /document-templates": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/document-templates")}
	},
	"GET /document-templates team": func(f *teamFixture) teamSample {
		s := f.filter("/document-templates?team=", f.hidden["team"], "ZZZ")
		s.Kind = rulePath
		return s
	},
	"GET /document-templates/{template}": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		return teamSample{Method: "GET", Path: f.orgPath("/document-templates/" + f.hidden["dtemplate"]), MissingPath: f.orgPath("/document-templates/" + made),
			HiddenRef: f.hidden["dtemplate"], Made: made}
	},
	// LAUN-255: a hidden team's template is not listed and is the 404 of a made-up id.
	"GET /issue-templates": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/issue-templates")}
	},
	"GET /issue-templates team": func(f *teamFixture) teamSample {
		s := f.filter("/issue-templates?team=", f.hidden["team"], "ZZZ")
		s.Kind = rulePath
		return s
	},
	"GET /issue-templates/{template}": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		return teamSample{Method: "GET", Path: f.orgPath("/issue-templates/" + f.hidden["template"]), MissingPath: f.orgPath("/issue-templates/" + made),
			HiddenRef: f.hidden["template"], Made: made}
	},
	// The catalogue is org-wide; the count leaves out the hidden project.
	"GET /project-labels": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/project-labels"), Check: f.projectLabelCount("secret-pl", 0)}
	},
	"GET /labels": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/labels")}
	},
	"GET /labels team": func(f *teamFixture) teamSample {
		s := f.filter("/labels?team=", f.hidden["team"], "ZZZ")
		s.Kind = rulePath
		return s
	},
	"POST /labels": func(f *teamFixture) teamSample {
		return teamSample{Method: "POST", Path: f.orgPath("/labels"), MissingPath: f.orgPath("/labels"),
			Body: map[string]any{"name": "probe", "team": f.hidden["team"]}, MissingBody: map[string]any{"name": "probe", "team": "ZZZ"},
			HiddenRef: f.hidden["team"], Made: "ZZZ", Snapshot: f.labelRows}
	},
	// LAUN-324: the export holds f.child (parent, project, milestone hidden)
	// and every hidden object the restricted member must not read.
	"GET /export": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/export")}
	},
	"GET /export team": func(f *teamFixture) teamSample {
		return f.filter("/export?team=", f.hidden["team"], "ZZZ")
	},
	// The list holds f.child: its parent, project and milestone are hidden,
	// so a mark in the list would also catch a redaction miss (#40, #42).
	"GET /issues": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/issues?limit=200")}
	},
	// project=none: an issue in a hidden project is in "no project" for the
	// caller, as its redacted projectId says (#40).
	"GET /issues project": func(f *teamFixture) teamSample {
		s := f.filter("/issues?project=", f.hidden["project"], uuid.NewString())
		s.Also = []teamSample{{Kind: ruleList, Method: "GET", Path: f.orgPath("/issues?project=none&limit=200"),
			Check: f.listHolds(f.child, func(is tracker.Issue) bool { return is.ProjectID == nil && is.MilestoneID == nil })}}
		return s
	},
	// LAUN-279: a hidden milestone's id is the empty list of an unknown one.
	"GET /issues milestone": func(f *teamFixture) teamSample {
		return f.filter("/issues?milestone=", f.hidden["milestone"], uuid.NewString())
	},
	// LAUN-288: the typed filter names a hidden team, project, cycle or issue as an unknown one.
	"GET /issues filter": func(f *teamFixture) teamSample {
		of := func(field, v string) string {
			b, _ := json.Marshal(map[string]any{"field": field, "op": "in", "value": []string{v}})
			return f.orgPath("/issues?filter=" + url.QueryEscape(string(b)))
		}
		s := teamSample{Kind: ruleFilter, Method: "GET", Path: of("team", f.hidden["team"]), MissingPath: of("team", "ZZZ"),
			HiddenRef: f.hidden["team"], Made: "ZZZ"}
		for _, c := range []struct{ field, hidden, made string }{
			{"project", f.hidden["project"], uuid.NewString()},
			{"state", f.hiddenState, uuid.NewString()},
			{"assignee", f.hiddenAssignee, "nobody"},
			{"parent", f.hidden["issue"], "HID-999"},
			{"cycle", f.hidden["cycle"], uuid.NewString()},
		} {
			s.Also = append(s.Also, teamSample{Kind: ruleFilter, Method: "GET", Path: of(c.field, c.hidden), MissingPath: of(c.field, c.made),
				HiddenRef: c.hidden, Made: c.made})
		}
		return s
	},
	// LAUN-288: the same list with the filter in the body; no mark of team B.
	"POST /issues/search": func(f *teamFixture) teamSample {
		return teamSample{Kind: ruleList, Method: "POST", Path: f.orgPath("/issues/search"), Body: map[string]any{"limit": 200}}
	},
	// LAUN-413: the body filter names a hidden team, project, state, assignee, parent or cycle
	// as an unknown one, like the query filter (the handler hands the body to the same parser).
	"POST /issues/search filter": func(f *teamFixture) teamSample {
		path := f.orgPath("/issues/search")
		of := func(field, v string) map[string]any {
			return map[string]any{"filter": map[string]any{"field": field, "op": "in", "value": []string{v}}}
		}
		s := teamSample{Kind: ruleFilter, Method: "POST", Path: path, MissingPath: path,
			Body: of("team", f.hidden["team"]), MissingBody: of("team", "ZZZ"),
			HiddenRef: f.hidden["team"], Made: "ZZZ"}
		for _, c := range []struct{ field, hidden, made string }{
			{"project", f.hidden["project"], uuid.NewString()},
			{"state", f.hiddenState, uuid.NewString()},
			{"assignee", f.hiddenAssignee, "nobody"},
			{"parent", f.hidden["issue"], "HID-999"},
			{"cycle", f.hidden["cycle"], uuid.NewString()},
		} {
			s.Also = append(s.Also, teamSample{Kind: ruleFilter, Method: "POST", Path: path, MissingPath: path,
				Body: of(c.field, c.hidden), MissingBody: of(c.field, c.made), HiddenRef: c.hidden, Made: c.made})
		}
		return s
	},
	"GET /issues assignee": func(f *teamFixture) teamSample {
		return f.filter("/issues?assignee=", f.hiddenAssignee, "nobody")
	},
	"GET /issues delegate": func(f *teamFixture) teamSample {
		return f.filter("/issues?delegate=", f.hiddenDelegate, "nobody")
	},
	"GET /issues label": func(f *teamFixture) teamSample {
		return f.filter("/issues?label=", "hidden-label", "made-label")
	},
	"GET /issues state": func(f *teamFixture) teamSample {
		return f.filter("/issues?state=", f.hiddenState, uuid.NewString())
	},
	// A ticket reference as the search text: the match-first path (LAUN-133).
	"GET /issues query": func(f *teamFixture) teamSample {
		return f.filter("/issues?query=", f.hidden["issue"], "HID-999")
	},
	// LAUN-291: the text of every hidden object is in the fixture ("Hidden ...",
	// "hidden doc talk"); none may reach the restricted member's hits or snippets.
	"GET /search": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/search?limit=100&q=hidden+OR+secret+OR+plan+OR+step+OR+talk+OR+doc+OR+issue")}
	},
	"GET /search team": func(f *teamFixture) teamSample {
		return f.filter("/search?q=hidden&team=", f.hidden["team"], "ZZZ")
	},
	// LAUN-372: a state name or an assignee that only the hidden team has answers as a made-up one
	// (the exact case is in TestSearch_FiltersNoOracleAndCap).
	"GET /search state": func(f *teamFixture) teamSample {
		return f.filter("/search?q=hidden&state=", "Backlog", "zzmadestate")
	},
	"GET /search assignee": func(f *teamFixture) teamSample {
		return f.filter("/search?q=hidden&assignee=", "chen", "zzmadeuser")
	},
	"GET /issues team": func(f *teamFixture) teamSample {
		return f.filter("/issues?team=", f.hidden["team"], "ZZZ")
	},
	"GET /issues cycle": func(f *teamFixture) teamSample {
		return f.filter("/issues?cycle=", f.hidden["cycle"], uuid.NewString())
	},
	"GET /issues parent": func(f *teamFixture) teamSample {
		return f.filter("/issues?parent=", f.hidden["issue"], "HID-999")
	},
	// LAUN-304: the aggregate reads the rows of GET /issues, so a hidden
	// reference in a filter answers as a made-up one, and no group names team B.
	"GET /insights": func(f *teamFixture) teamSample {
		s := teamSample{Method: "GET", Path: f.orgPath("/insights?slice=team")}
		for _, q := range []string{"slice=project&segment=label", "slice=label&segment=assignee", "slice=cycle", "slice=milestone&segment=state",
			"measure=cycleTime&points=true&slice=creator", "measure=triageTime&slice=priority", "measure=estimate&slice=created&segment=team", "measure=age&slice=stateType"} {
			s.Also = append(s.Also, teamSample{Kind: ruleList, Method: "GET", Path: f.orgPath("/insights?" + q)})
		}
		return s
	},
	"GET /insights team": func(f *teamFixture) teamSample {
		return f.filter("/insights?team=", f.hidden["team"], "ZZZ")
	},
	"GET /insights project": func(f *teamFixture) teamSample {
		return f.filter("/insights?project=", f.hidden["project"], uuid.NewString())
	},
	"GET /insights cycle": func(f *teamFixture) teamSample {
		return f.filter("/insights?cycle=", f.hidden["cycle"], uuid.NewString())
	},
	"GET /insights parent": func(f *teamFixture) teamSample {
		return f.filter("/insights?parent=", f.hidden["issue"], "HID-999")
	},
	"GET /insights assignee": func(f *teamFixture) teamSample {
		return f.filter("/insights?assignee=", f.hiddenAssignee, "nobody")
	},
	"GET /insights label": func(f *teamFixture) teamSample {
		return f.filter("/insights?label=", "hidden-label", "made-label")
	},
	"GET /insights state": func(f *teamFixture) teamSample {
		return f.filter("/insights?state=", f.hiddenState, uuid.NewString())
	},
	"GET /insights query": func(f *teamFixture) teamSample {
		return f.filter("/insights?query=", f.hidden["issue"], "HID-999")
	},
	// LAUN-388: the typed filter on insights names a hidden team, project, state, assignee, parent or cycle as an unknown one.
	"GET /insights filter": func(f *teamFixture) teamSample {
		of := func(field, v string) string {
			b, _ := json.Marshal(map[string]any{"field": field, "op": "in", "value": []string{v}})
			return f.orgPath("/insights?filter=" + url.QueryEscape(string(b)))
		}
		s := teamSample{Kind: ruleFilter, Method: "GET", Path: of("team", f.hidden["team"]), MissingPath: of("team", "ZZZ"),
			HiddenRef: f.hidden["team"], Made: "ZZZ"}
		for _, c := range []struct{ field, hidden, made string }{
			{"project", f.hidden["project"], uuid.NewString()},
			{"state", f.hiddenState, uuid.NewString()},
			{"assignee", f.hiddenAssignee, "nobody"},
			{"parent", f.hidden["issue"], "HID-999"},
			{"cycle", f.hidden["cycle"], uuid.NewString()},
		} {
			s.Also = append(s.Also, teamSample{Kind: ruleFilter, Method: "GET", Path: of(c.field, c.hidden), MissingPath: of(c.field, c.made),
				HiddenRef: c.hidden, Made: c.made})
		}
		return s
	},
	"PATCH /issues/{issue}": func(f *teamFixture) teamSample {
		id := f.hidden["issue"]
		return teamSample{Method: "PATCH", Path: f.orgPath("/issues/" + id), MissingPath: f.orgPath("/issues/HID-999"),
			Body: map[string]any{"title": "changed"}, MissingBody: map[string]any{"title": "changed"},
			HiddenRef: id, Made: "HID-999", Snapshot: f.issueRow(id)}
	},
	// LAUN-345: a hidden issue in the bulk list is the per-issue 404 of a made-up
	// one (a 200 answer, so Status is 200).
	"POST /issues/bulk-update": func(f *teamFixture) teamSample {
		id := f.hidden["issue"]
		path := f.orgPath("/issues/bulk-update")
		return teamSample{Kind: ruleBody, Method: "POST", Path: path, MissingPath: path, Status: http.StatusOK,
			Body:        map[string]any{"issues": []string{id}, "changes": map[string]any{"priority": 2}},
			MissingBody: map[string]any{"issues": []string{"HID-999"}, "changes": map[string]any{"priority": 2}},
			HiddenRef:   id, Made: "HID-999", Snapshot: f.issueRow(id)}
	},
	// LAUN-256 (decisions-T93 #5): a hidden issue is the 404 of a missing one; the
	// target team, state, labels and cycle are body references (400, alike for
	// hidden and made up). The visible issue is in ORB, the only team the member
	// sees, so the overrides are checked before the same-team no-op.
	"POST /issues/{issue}/move": func(f *teamFixture) teamSample {
		return f.issuePath("POST", "/move", "", map[string]any{"team": "ORB"}, f.issueRow(f.hidden["issue"]))
	},
	"POST /issues/{issue}/move team":    func(f *teamFixture) teamSample { return f.moveRef("team", "HID", "ZZZ") },
	"POST /issues/{issue}/move state":   func(f *teamFixture) teamSample { return f.moveRef("state", f.hiddenState, uuid.NewString()) },
	"POST /issues/{issue}/move cycleId": func(f *teamFixture) teamSample { return f.moveRef("cycleId", f.hidden["cycle"], uuid.NewString()) },
	"POST /issues/{issue}/move labels": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		s := f.moveRef("labels", f.hiddenLabel, made)
		s.Body, s.MissingBody = map[string]any{"team": "ORB", "labels": []string{f.hiddenLabel}}, map[string]any{"team": "ORB", "labels": []string{made}}
		return s
	},
	"POST /issues/bulk-move": func(f *teamFixture) teamSample {
		id := f.hidden["issue"]
		path := f.orgPath("/issues/bulk-move")
		return teamSample{Kind: ruleBody, Method: "POST", Path: path, MissingPath: path, Status: http.StatusOK,
			Body:        map[string]any{"issues": []string{id}, "team": "ORB"},
			MissingBody: map[string]any{"issues": []string{"HID-999"}, "team": "ORB"},
			HiddenRef:   id, Made: "HID-999", Snapshot: f.issueRow(id)}
	},
	"POST /issues/bulk-move team": func(f *teamFixture) teamSample {
		path := f.orgPath("/issues/bulk-move")
		return teamSample{Kind: ruleBody, Method: "POST", Path: path, MissingPath: path,
			Body:        map[string]any{"issues": []string{f.visible}, "team": "HID"},
			MissingBody: map[string]any{"issues": []string{f.visible}, "team": "ZZZ"},
			HiddenRef:   "HID", Made: "ZZZ", Snapshot: f.issueRow(f.visible)}
	},
	// Ticket 4: the issue by path and its children.
	"GET /issues/{issue}": func(f *teamFixture) teamSample { return f.issuePath("GET", "", "", nil, nil) },
	// Every include of a hidden issue is the 404 of a missing one; the
	// includes of the visible issue (an edge to the hidden one) and of the
	// child (a hidden parent, project and milestone) hold nothing of team B.
	"GET /issues/{issue} include": func(f *teamFixture) teamSample {
		const inc = "?include=relations,attachments,stateHistory,comments,changeRequests"
		s := f.issuePath("GET", "", inc, nil, nil)
		s.Also = []teamSample{
			{Kind: ruleList, Method: "GET", Path: f.orgPath("/issues/" + f.visible + inc)},
			{Kind: ruleList, Method: "GET", Path: f.orgPath("/issues/" + f.child + inc)},
		}
		return s
	},
	// The child's activity names the hidden parent, project, milestone and a
	// removed edge to the hidden issue: each snapshot is null (#43).
	"GET /issues/{issue}/activity": func(f *teamFixture) teamSample {
		s := f.issuePath("GET", "/activity", "", nil, nil)
		s.Also = []teamSample{{Kind: ruleList, Method: "GET", Path: f.orgPath("/issues/" + f.child + "/activity"), Check: f.activityRedacted}}
		return s
	},
	// LAUN-262: the description history of a hidden issue is 404, and a restore writes nothing.
	"GET /issues/{issue}/description-versions": func(f *teamFixture) teamSample {
		return f.issuePath("GET", "/description-versions", "", nil, f.rows("issue_description_versions"))
	},
	"GET /issues/{issue}/description-versions/{version}": func(f *teamFixture) teamSample {
		return f.issuePath("GET", "/description-versions/"+uuid.NewString(), "", nil, f.rows("issue_description_versions"))
	},
	"POST /issues/{issue}/description-versions/{version}/restore": func(f *teamFixture) teamSample {
		return f.issuePath("POST", "/description-versions/"+uuid.NewString()+"/restore", "", nil, f.rows("issue_description_versions"))
	},
	"GET /issues/{issue}/comments": func(f *teamFixture) teamSample { return f.issuePath("GET", "/comments", "", nil, nil) },
	"POST /issues/{issue}/comments": func(f *teamFixture) teamSample {
		return f.issuePath("POST", "/comments", "", map[string]any{"body": "probe"}, f.rows("comments"))
	},
	// LAUN-351: comment drafts of a hidden issue are 404 like a made-up issue.
	"PUT /me/comment-drafts/{issue}": func(f *teamFixture) teamSample {
		return f.commentDraftPath("PUT", map[string]any{"body": "probe"})
	},
	"DELETE /me/comment-drafts/{issue}": func(f *teamFixture) teamSample {
		return f.commentDraftPath("DELETE", nil)
	},
	"GET /me/comment-drafts": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/me/comment-drafts")}
	},
	// A reply to a hidden issue's comment, or to a hidden document's comment,
	// is "unknown parentId", as a made-up id (#23).
	"POST /issues/{issue}/comments parentId": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		path := f.orgPath("/issues/" + f.visible + "/comments")
		s := teamSample{Kind: ruleBody, Method: "POST", Path: path, MissingPath: path,
			Body: map[string]any{"body": "probe", "parentId": f.hidden["comment"]}, MissingBody: map[string]any{"body": "probe", "parentId": made},
			HiddenRef: f.hidden["comment"], Made: made, Snapshot: f.rows("comments")}
		doc := s
		doc.Body, doc.HiddenRef = map[string]any{"body": "probe", "parentId": f.hidden["docComment"]}, f.hidden["docComment"]
		s.Also = []teamSample{doc}
		return s
	},
	"PATCH /comments/{comment}": func(f *teamFixture) teamSample {
		return f.commentPath("PATCH", map[string]any{"body": "changed"})
	},
	"DELETE /comments/{comment}": func(f *teamFixture) teamSample { return f.commentPath("DELETE", nil) },
	// LAUN-303: resolving a thread on a hidden comment is the 404 of a missing one.
	"POST /comments/{comment}/resolve":   func(f *teamFixture) teamSample { return f.commentPath2("/resolve") },
	"POST /comments/{comment}/unresolve": func(f *teamFixture) teamSample { return f.commentPath2("/unresolve") },
	// LAUN-261: making an issue from a hidden comment is the 404 of a missing one; no issue is made.
	"POST /comments/{comment}/issues": func(f *teamFixture) teamSample {
		return f.commentIssuesPath()
	},
	// LAUN-257: archive and restore of a hidden issue are the 404 of a missing one.
	"POST /issues/{issue}/archive":   func(f *teamFixture) teamSample { return f.issuePath("POST", "/archive", "", nil, nil) },
	"POST /issues/{issue}/unarchive": func(f *teamFixture) teamSample { return f.issuePath("POST", "/unarchive", "", nil, nil) },
	// LAUN-281: a Triage decision or snooze on a hidden issue is the 404 of a missing one; the
	// original of a duplicate that is hidden is the 400 of an unknown one.
	"POST /issues/{issue}/triage": func(f *teamFixture) teamSample {
		return f.issuePath("POST", "/triage", "", map[string]any{"action": "accept"}, f.rows("issues"))
	},
	"POST /issues/{issue}/triage duplicateOf": func(f *teamFixture) teamSample {
		path := f.orgPath("/issues/" + f.child + "/triage")
		return teamSample{Kind: ruleBody, Method: "POST", Path: path, MissingPath: path,
			Body:        map[string]any{"action": "duplicate", "duplicateOf": f.hidden["issue"]},
			MissingBody: map[string]any{"action": "duplicate", "duplicateOf": "HID-999"},
			HiddenRef:   f.hidden["issue"], Made: "HID-999", Snapshot: f.rows("issues")}
	},
	"PUT /issues/{issue}/triage/snooze": func(f *teamFixture) teamSample {
		return f.issuePath("PUT", "/triage/snooze", "", map[string]any{"untilActivity": true}, f.rows("triage_snoozes"))
	},
	"DELETE /issues/{issue}/triage/snooze": func(f *teamFixture) teamSample {
		return f.issuePath("DELETE", "/triage/snooze", "", nil, f.rows("triage_snoozes"))
	},
	// The counts hold a team id only for a visible team.
	"GET /triage/counts": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/triage/counts")}
	},
	// LAUN-260: a reaction on a hidden target is the 404 of a missing one, and no row appears.
	"POST /issues/{issue}/reactions": func(f *teamFixture) teamSample {
		return f.issuePath("POST", "/reactions", "", map[string]any{"emoji": "\U0001F44D"}, f.rows("reactions"))
	},
	"DELETE /issues/{issue}/reactions": func(f *teamFixture) teamSample {
		return f.issuePath("DELETE", "/reactions", "?emoji=%F0%9F%91%8D", nil, f.rows("reactions"))
	},
	// LAUN-314: suggestions on a hidden issue are the 404 of a missing one, and no decision row appears.
	"GET /issues/{issue}/suggestions": func(f *teamFixture) teamSample {
		return f.issuePath("GET", "/suggestions", "", nil, nil)
	},
	"POST /issues/{issue}/suggestions/accept": func(f *teamFixture) teamSample {
		return f.issuePath("POST", "/suggestions/accept", "", map[string]any{"kind": "label", "value": uuid.NewString()}, f.rows("triage_suggestion_decisions"))
	},
	"POST /issues/{issue}/suggestions/dismiss": func(f *teamFixture) teamSample {
		return f.issuePath("POST", "/suggestions/dismiss", "", map[string]any{"kind": "label", "value": uuid.NewString()}, f.rows("triage_suggestion_decisions"))
	},
	"POST /comments/{comment}/reactions": func(f *teamFixture) teamSample {
		return f.commentReactionPath("POST", "", map[string]any{"emoji": "\U0001F44D"})
	},
	"DELETE /comments/{comment}/reactions": func(f *teamFixture) teamSample {
		return f.commentReactionPath("DELETE", "?emoji=%F0%9F%91%8D", nil)
	},
	// LAUN-287: a customer is org-wide; its requests follow their issue or project.
	"GET /customers": func(f *teamFixture) teamSample {
		return teamSample{Kind: ruleList, Method: "GET", Path: f.orgPath("/customers"), Check: f.customerCount(1)}
	},
	"GET /customers/{customer}": func(f *teamFixture) teamSample {
		return teamSample{Kind: ruleList, Method: "GET", Path: f.orgPath("/customers/" + f.hidden["customer"]), Check: f.customerCount(1)}
	},
	"GET /customers/{customer}/requests": func(f *teamFixture) teamSample {
		return teamSample{Kind: ruleList, Method: "GET", Path: f.orgPath("/customers/" + f.hidden["customer"] + "/requests"), Check: f.requestCount(1)}
	},
	"POST /customers/{customer}/requests": func(f *teamFixture) teamSample {
		return f.requestBody("POST", "/customers/"+f.hidden["customer"]+"/requests", "issue", f.hidden["issue"], "HID-999")
	},
	"POST /customers/{customer}/requests project": func(f *teamFixture) teamSample {
		return f.requestBody("POST", "/customers/"+f.hidden["customer"]+"/requests", "project", f.hidden["project"], uuid.NewString())
	},
	"GET /customer-requests/{request}": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		return f.path("GET", "/customer-requests/"+f.hidden["request"], "/customer-requests/"+made, f.hidden["request"], made, nil, nil)
	},
	"PATCH /customer-requests/{request}": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		return f.path("PATCH", "/customer-requests/"+f.hidden["request"], "/customer-requests/"+made, f.hidden["request"], made,
			map[string]any{"important": true}, f.rows("customer_requests"))
	},
	"PATCH /customer-requests/{request} issue": func(f *teamFixture) teamSample {
		return f.requestBody("PATCH", "/customer-requests/"+f.hidden["visibleRequest"], "issue", f.hidden["issue"], "HID-999")
	},
	"PATCH /customer-requests/{request} project": func(f *teamFixture) teamSample {
		return f.requestBody("PATCH", "/customer-requests/"+f.hidden["visibleRequest"], "project", f.hidden["project"], uuid.NewString())
	},
	"DELETE /customer-requests/{request}": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		return f.path("DELETE", "/customer-requests/"+f.hidden["request"], "/customer-requests/"+made, f.hidden["request"], made,
			nil, f.rows("customer_requests"))
	},
	"GET /issues/{issue}/customer-requests": func(f *teamFixture) teamSample {
		return f.issuePath("GET", "/customer-requests", "", nil, nil)
	},
	"GET /projects/{project}/customer-requests": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		return f.path("GET", "/projects/"+f.hidden["project"]+"/customer-requests", "/projects/"+made+"/customer-requests",
			f.hidden["project"], made, nil, nil)
	},
	"GET /issues/{issue}/attachments": func(f *teamFixture) teamSample {
		return f.issuePath("GET", "/attachments", "", nil, nil)
	},
	"POST /issues/{issue}/attachments": func(f *teamFixture) teamSample {
		return f.issuePath("POST", "/attachments", "", map[string]any{"kind": "link", "url": "https://example.com/probe"}, f.rows("attachments"))
	},
	// LAUN-333: the hidden issue is 404 before any link or host is looked at.
	"GET /issues/{issue}/change-requests/{link}/diff": func(f *teamFixture) teamSample {
		return f.issuePath("GET", "/change-requests/"+uuid.NewString()+"/diff", "", nil, nil)
	},
	"GET /attachments/{attachment}": func(f *teamFixture) teamSample { return f.attachmentPath("GET", "") },
	// A 404 here is the scoped lookup (the visible path is a 302).
	// TestTeamAccess_AttachmentDownload has the store spy.
	// LAUN-331: a hidden attachment is 404, and its row stays.
	"DELETE /attachments/{attachment}":       func(f *teamFixture) teamSample { return f.attachmentPath("DELETE", "") },
	"GET /attachments/{attachment}/download": func(f *teamFixture) teamSample { return f.attachmentPath("GET", "/download") },
	"GET /issues/{issue}/relations": func(f *teamFixture) teamSample {
		s := f.issuePath("GET", "/relations", "", nil, nil)
		s.Also = []teamSample{{Kind: ruleList, Method: "GET", Path: f.orgPath("/issues/" + f.visible + "/relations")}}
		return s
	},
	"POST /issues/{issue}/relations": func(f *teamFixture) teamSample {
		return f.issuePath("POST", "/relations", "", map[string]any{"type": "related", "issue": f.child}, f.rows("issue_relations"))
	},
	"POST /issues/{issue}/relations issue": func(f *teamFixture) teamSample {
		path := f.orgPath("/issues/" + f.child + "/relations")
		return teamSample{Kind: ruleBody, Method: "POST", Path: path, MissingPath: path,
			Body: map[string]any{"type": "blocks", "issue": f.hidden["issue"]}, MissingBody: map[string]any{"type": "blocks", "issue": "HID-999"},
			HiddenRef: f.hidden["issue"], Made: "HID-999", Snapshot: f.rows("issue_relations")}
	},
	"DELETE /issues/{issue}/relations/{relation}": func(f *teamFixture) teamSample {
		return f.issuePath("DELETE", "/relations/"+f.hidden["relation"], "", nil, f.rows("issue_relations"))
	},
	// The edge of a visible issue whose other side is hidden: the 404 of an
	// unknown relation, and the edge stays (#41).
	"DELETE /issues/{issue}/relations/{relation} relation": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		base := "/issues/" + f.visible + "/relations/"
		return teamSample{Kind: rulePath, Method: "DELETE", Path: f.orgPath(base + f.hidden["relation"]), MissingPath: f.orgPath(base + made),
			HiddenRef: f.hidden["relation"], Made: made, Snapshot: f.rows("issue_relations")}
	},
	"PATCH /issues/{issue} parent":    func(f *teamFixture) teamSample { return f.bodyRef("parent", f.hidden["issue"], "HID-999") },
	"PATCH /issues/{issue} projectId": func(f *teamFixture) teamSample { return f.bodyRef("projectId", f.hidden["project"], uuid.NewString()) },
	"PATCH /issues/{issue} milestoneId": func(f *teamFixture) teamSample {
		return f.bodyRef("milestoneId", f.hidden["milestone"], uuid.NewString())
	},
	"PATCH /issues/{issue} cycleId": func(f *teamFixture) teamSample { return f.bodyRef("cycleId", f.hidden["cycle"], uuid.NewString()) },
	"PATCH /issues/{issue} state":   func(f *teamFixture) teamSample { return f.bodyRef("state", f.hiddenState, uuid.NewString()) },
	"PATCH /issues/{issue} labels": func(f *teamFixture) teamSample {
		made := uuid.NewString()
		s := f.bodyRef("labels", f.hiddenLabel, made)
		s.Body, s.MissingBody = map[string]any{"labels": []string{f.hiddenLabel}}, map[string]any{"labels": []string{made}}
		return s
	},
	"POST /issues/bulk-update state":   func(f *teamFixture) teamSample { return f.bulkRef("state", f.hiddenState, uuid.NewString()) },
	"POST /issues/bulk-update cycleId": func(f *teamFixture) teamSample { return f.bulkRef("cycleId", f.hidden["cycle"], uuid.NewString()) },
	"POST /issues/bulk-update labels": func(f *teamFixture) teamSample {
		return f.bulkRef("labels", []string{f.hiddenLabel}, []string{uuid.NewString()})
	},
	"POST /issues/bulk-update addLabels": func(f *teamFixture) teamSample {
		return f.bulkRef("addLabels", []string{f.hiddenLabel}, []string{uuid.NewString()})
	},
	"POST /issues/bulk-update removeLabels": func(f *teamFixture) teamSample {
		return f.bulkRef("removeLabels", []string{f.hiddenLabel}, []string{uuid.NewString()})
	},
	// Ticket 6a: the feed and its stream, from the first event on. The
	// fixture made every hidden object through its route, so the feed holds
	// their events; none may reach the restricted member.
	"GET /events": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/events?after=0&limit=500")}
	},
	"GET /events/stream": func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/events/stream"), Stream: true}
	},
	// An unknown neighbour is 409 stale_placement today (rank.go); a hidden
	// one is the same 409.
	"PATCH /issues/{issue} placeAfter": func(f *teamFixture) teamSample {
		s := f.bodyRef("placeAfter", f.hidden["issue"], "HID-999")
		s.Status = http.StatusConflict
		return s
	},
	"PATCH /issues/{issue} placeBefore": func(f *teamFixture) teamSample {
		s := f.bodyRef("placeBefore", f.hidden["issue"], "HID-999")
		s.Status = http.StatusConflict
		return s
	},
}

// issuePath is a request on the hidden issue (suffix after the issue, query
// after that) and the same on HID-999, an issue that does not exist.
func (f *teamFixture) issuePath(method, suffix, query string, body any, snap func() string) teamSample {
	id := f.hidden["issue"]
	return teamSample{Kind: rulePath, Method: method, Path: f.orgPath("/issues/" + id + suffix + query),
		MissingPath: f.orgPath("/issues/HID-999" + suffix + query), Body: body, MissingBody: body,
		HiddenRef: id, Made: "HID-999", Snapshot: snap}
}

// commentPath is a write of the hidden issue's comment, and (Also) of the
// hidden document's comment, against a made-up comment id.
func (f *teamFixture) commentPath(method string, body any) teamSample {
	one := func(ref string) teamSample {
		made := uuid.NewString()
		return teamSample{Kind: rulePath, Method: method, Path: f.orgPath("/comments/" + ref), MissingPath: f.orgPath("/comments/" + made),
			Body: body, MissingBody: body, HiddenRef: ref, Made: made, Snapshot: f.rows("comments")}
	}
	s := one(f.hidden["comment"])
	s.Also = []teamSample{one(f.hidden["docComment"])}
	return s
}

// threadRows is every thread row of the org (the table has no id column).
func (f *teamFixture) threadRows() string {
	var out string
	if err := f.e.pool.QueryRow(context.Background(), `SELECT coalesce(string_agg(row_to_json(x)::text, ',' ORDER BY x.comment_id), '')
		FROM document_comment_threads x WHERE x.org_id = $1`, f.e.orgID).Scan(&out); err != nil {
		f.e.t.Fatalf("thread rows: %v", err)
	}
	return out
}

// commentPath2 is a POST to a sub-route of the hidden comments (issue and document).
func (f *teamFixture) commentPath2(suffix string) teamSample {
	one := func(ref string) teamSample {
		made := uuid.NewString()
		return teamSample{Kind: rulePath, Method: "POST", Path: f.orgPath("/comments/" + ref + suffix),
			MissingPath: f.orgPath("/comments/" + made + suffix), HiddenRef: ref, Made: made, Snapshot: f.threadRows}
	}
	s := one(f.hidden["comment"])
	s.Also = []teamSample{one(f.hidden["docComment"])}
	return s
}

// commentReactionPath is a reaction write on the hidden issue's comment, and
// (Also) on the hidden document's comment, against a made-up comment id.
func (f *teamFixture) commentReactionPath(method, query string, body any) teamSample {
	one := func(ref string) teamSample {
		made := uuid.NewString()
		return teamSample{Kind: rulePath, Method: method, Path: f.orgPath("/comments/" + ref + "/reactions" + query),
			MissingPath: f.orgPath("/comments/" + made + "/reactions" + query),
			Body:        body, MissingBody: body, HiddenRef: ref, Made: made, Snapshot: f.rows("reactions")}
	}
	s := one(f.hidden["comment"])
	s.Also = []teamSample{one(f.hidden["docComment"])}
	return s
}

// attachmentPath calls the hidden attachment (suffix "" or "/download").
func (f *teamFixture) attachmentPath(method, suffix string) teamSample {
	made := uuid.NewString()
	s := teamSample{Kind: rulePath, Method: method, Path: f.orgPath("/attachments/" + f.hidden["attachment"] + suffix),
		MissingPath: f.orgPath("/attachments/" + made + suffix), HiddenRef: f.hidden["attachment"], Made: made}
	if method == "DELETE" {
		s.Snapshot = f.rows("attachments")
	}
	return s
}

// rows reads every row of an org table: a refused write changes none.
func (f *teamFixture) rows(table string) func() string {
	return func() string {
		var out string
		if err := f.e.pool.QueryRow(context.Background(), `SELECT coalesce(string_agg(row_to_json(x)::text, ',' ORDER BY row_to_json(x)::text), '')
			FROM `+table+` x WHERE x.org_id = $1`, f.e.orgID).Scan(&out); err != nil {
			f.e.t.Fatalf("rows of %s: %v", table, err)
		}
		return out
	}
}

// requestBody is a customer request write whose body field names a hidden
// issue or project: 400 as for a made-up one, and no request row changes.
func (f *teamFixture) requestBody(method, path, field string, hidden, made string) teamSample {
	body := func(v string) map[string]any { return map[string]any{"body": "probe", field: v} }
	if method == "PATCH" {
		body = func(v string) map[string]any { return map[string]any{field: v} }
	}
	return teamSample{Kind: ruleBody, Method: method, Path: f.orgPath(path), MissingPath: f.orgPath(path),
		Body: body(hidden), MissingBody: body(made), HiddenRef: hidden, Made: made, Snapshot: f.rows("customer_requests")}
}

// customerCount judges a customer's requestCount for the restricted member.
func (f *teamFixture) customerCount(want int) func([]byte) string {
	return func(body []byte) string {
		var c struct {
			Items []tracker.Customer `json:"items"`
			tracker.Customer
		}
		if err := json.Unmarshal(body, &c); err != nil {
			return err.Error()
		}
		all := append(c.Items, c.Customer)
		for _, it := range all {
			if it.Name == "Zeta Corp" && it.RequestCount != want {
				return fmt.Sprintf("requestCount %d, want %d", it.RequestCount, want)
			}
		}
		return ""
	}
}

// requestCount judges the length of a customer's request list for the restricted member.
func (f *teamFixture) requestCount(want int) func([]byte) string {
	return func(body []byte) string {
		var p struct {
			Items []tracker.CustomerRequest `json:"items"`
		}
		if err := json.Unmarshal(body, &p); err != nil {
			return err.Error()
		}
		if len(p.Items) != want {
			return fmt.Sprintf("%d requests, want %d", len(p.Items), want)
		}
		return ""
	}
}

// activityRedacted checks the child's activity: a parent, project,
// milestone and relationRemoved row are each listed with both sides null.
func (f *teamFixture) activityRedacted(body []byte) string {
	var page struct {
		Items []tracker.Activity `json:"items"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return err.Error()
	}
	seen := map[string]bool{}
	for _, a := range page.Items {
		switch a.Kind {
		case tracker.ActParent, tracker.ActProject, tracker.ActMilestone, tracker.ActRelationRemove:
			seen[a.Kind] = true
			if string(a.From) != "null" || string(a.To) != "null" {
				return fmt.Sprintf("activity %s is not redacted: from %s to %s", a.Kind, a.From, a.To)
			}
		}
	}
	for _, k := range []string{tracker.ActParent, tracker.ActProject, tracker.ActMilestone, tracker.ActRelationRemove} {
		if !seen[k] {
			return fmt.Sprintf("the child's activity has no %s row: %s", k, body)
		}
	}
	return ""
}

// filter is a list request with a query parameter naming a hidden object.
func (f *teamFixture) filter(prefix, hidden, made string) teamSample {
	return teamSample{Kind: ruleFilter, Method: "GET", Path: f.orgPath(prefix + hidden), MissingPath: f.orgPath(prefix + made),
		HiddenRef: hidden, Made: made}
}

// bodyRef is a PATCH of a visible issue whose body field names a hidden
// object: 400 as for a made-up one, and the visible issue unchanged.
func (f *teamFixture) bodyRef(field, hidden, made string) teamSample {
	return teamSample{Kind: ruleBody, Method: "PATCH", Path: f.orgPath("/issues/" + f.visible), MissingPath: f.orgPath("/issues/" + f.visible),
		Body: map[string]any{field: hidden}, MissingBody: map[string]any{field: made},
		HiddenRef: hidden, Made: made, Snapshot: f.issueRow(f.visible)}
}

// moveRef is a move of the visible issue whose body names a hidden object
// (the target team, or a state, label or cycle of the hidden team): the 400 of a
// made-up one.
func (f *teamFixture) moveRef(field, hidden, made string) teamSample {
	path := f.orgPath("/issues/" + f.visible + "/move")
	body := func(v string) map[string]any {
		b := map[string]any{"team": "ORB"}
		b[field] = v
		return b
	}
	return teamSample{Kind: ruleBody, Method: "POST", Path: path, MissingPath: path,
		Body: body(hidden), MissingBody: body(made), HiddenRef: hidden, Made: made, Snapshot: f.issueRow(f.visible)}
}

// bulkRef is a bulk update of a visible issue whose change names a hidden
// object: a 200 with the per-issue failure of a made-up one (LAUN-345).
func (f *teamFixture) bulkRef(field string, hidden, made any) teamSample {
	path := f.orgPath("/issues/bulk-update")
	echo := func(v any) string {
		if s, ok := v.(string); ok {
			return s
		}
		return v.([]string)[0]
	}
	return teamSample{Kind: ruleBody, Method: "POST", Path: path, MissingPath: path, Status: http.StatusOK,
		Body:        map[string]any{"issues": []string{f.visible}, "changes": map[string]any{field: hidden}},
		MissingBody: map[string]any{"issues": []string{f.visible}, "changes": map[string]any{field: made}},
		HiddenRef:   echo(hidden), Made: echo(made), Snapshot: f.issueRow(f.visible)}
}

// issueRow reads every field of an issue a PATCH could change, and its labels.
func (f *teamFixture) issueRow(identifier string) func() string {
	return func() string {
		var out string
		err := f.e.pool.QueryRow(context.Background(), `SELECT row_to_json(i)::text || coalesce((SELECT string_agg(label_id::text, ',' ORDER BY label_id)
			FROM issue_labels l WHERE l.org_id = i.org_id AND l.issue_id = i.id), '')
			FROM issues i JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
			WHERE i.org_id = $1 AND t.key || '-' || i.number = $2`, f.e.orgID, identifier).Scan(&out)
		if err != nil {
			f.e.t.Fatalf("issue row %s: %v", identifier, err)
		}
		return out
	}
}

// listHolds checks that an issue list holds identifier, and that ok holds for it.
func (f *teamFixture) listHolds(identifier string, ok func(tracker.Issue) bool) func([]byte) string {
	return func(body []byte) string {
		var page struct {
			Items []tracker.Issue `json:"items"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return err.Error()
		}
		for _, is := range page.Items {
			if is.Identifier == identifier {
				if !ok(is) {
					return fmt.Sprintf("%s is listed but not as expected: %+v", identifier, is)
				}
				return ""
			}
		}
		return fmt.Sprintf("the list does not hold %s: %s", identifier, body)
	}
}

// projectLabelCount checks the projectCount of one project label.
func (f *teamFixture) projectLabelCount(name string, want int) func([]byte) string {
	return func(body []byte) string {
		var page struct {
			Items []tracker.ProjectLabel `json:"items"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return err.Error()
		}
		for _, l := range page.Items {
			if l.Name == name {
				if l.ProjectCount != want {
					return fmt.Sprintf("project label %s: projectCount %d, want %d", name, l.ProjectCount, want)
				}
				return ""
			}
		}
		return fmt.Sprintf("no project label %s: %s", name, body)
	}
}

// labelRows reads every label of the org: a refused POST /labels adds none.
func (f *teamFixture) labelRows() string {
	var out string
	if err := f.e.pool.QueryRow(context.Background(), `SELECT coalesce(string_agg(row_to_json(l)::text, ',' ORDER BY l.created_at, l.name), '')
		FROM labels l WHERE l.org_id = $1`, f.e.orgID).Scan(&out); err != nil {
		f.e.t.Fatalf("label rows: %v", err)
	}
	return out
}

func (f *teamFixture) commentDraftPath(method string, body any) teamSample {
	id := f.hidden["issue"]
	return teamSample{Kind: rulePath, Method: method, Path: f.orgPath("/me/comment-drafts/" + id),
		MissingPath: f.orgPath("/me/comment-drafts/HID-999"), Body: body, MissingBody: body, HiddenRef: id, Made: "HID-999"}
}

func (f *teamFixture) orgPath(p string) string { return "/api/v1/orgs/" + testdb.OrgSlug + p }

func newTeamFixture(t *testing.T) *teamFixture { return newTeamFixtureWith(t, envOpts{}) }

// newTeamFixtureWith builds the fixture on a server made with o (a store spy,
// for example). With no store the server gets the test store, so a download
// that passes the scope is a 302, not a 503.
func newTeamFixtureWith(t *testing.T, o envOpts) *teamFixture {
	t.Helper()
	if o.store == nil {
		o.store = storagetest.New(t)
	}
	e := newEnvWith(t, o)
	f := &teamFixture{e: e, hidden: map[string]string{}}
	ctx := context.Background()
	all := tokenOpts{scopes: []string{"read", "write", "admin"}}

	var hid tracker.Team
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/teams"), e.chen, map[string]any{"key": "HID", "name": "Hidden"})).json(t, &hid)
	issue := e.createIssue(e.chen, map[string]any{"team": "HID", "title": "hidden issue"})
	var project struct {
		ID uuid.UUID `json:"id"`
	}
	// A project label on the hidden project only: its projectCount is 0 for
	// the restricted member (the name is org-wide, decisions-T28).
	var plabel struct {
		ID uuid.UUID `json:"id"`
	}
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/project-labels"), e.chen, map[string]any{"name": "secret-pl"})).json(t, &plabel)
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/projects"), e.chen,
		map[string]any{"name": "Hidden plan", "teams": []string{"HID"}, "labelIds": []string{plabel.ID.String()}})).json(t, &project)
	var milestone, document, comment struct {
		ID uuid.UUID `json:"id"`
	}
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/milestones"), e.chen, map[string]any{"projectId": project.ID, "name": "Hidden step"})).json(t, &milestone)
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/documents"), e.chen, map[string]any{"projectId": project.ID, "title": "Hidden doc"})).json(t, &document)
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/issues/"+issue.Identifier+"/comments"), e.chen, map[string]any{"body": "hidden comment"})).json(t, &comment)
	// Cycles are made by the cycle job only; the fixture inserts one.
	var cycle uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO cycles (org_id, team_id, number, starts_at, ends_at)
		VALUES ($1, $2, 1, now(), now() + interval '7 days') RETURNING id`, e.orgID, hid.ID).Scan(&cycle); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `SELECT id::text FROM workflow_states WHERE org_id = $1 AND team_id = $2 ORDER BY position LIMIT 1`,
		e.orgID, hid.ID).Scan(&f.hiddenState); err != nil {
		t.Fatal(err)
	}
	label, err := e.q.InsertLabel(ctx, dbq.InsertLabelParams{OrgID: e.orgID, Name: "hidden-label", Color: "#112233", TeamID: &hid.ID})
	if err != nil {
		t.Fatal(err)
	}
	f.hiddenLabel = label.ID.String()
	// The org's default team is the hidden one: GET / and GET /orgs name it
	// to everyone who sees it.
	testdb.MustExec(t, e.pool, `UPDATE orgs SET default_team_id = $2 WHERE id = $1`, e.orgID, hid.ID)
	// A member assigned only to the hidden issue, which carries the hidden label.
	testdb.AddMember(t, e.pool, e.orgID, "hank", "member")
	f.hiddenAssignee = "hank"
	f.hiddenDelegate = "claude"
	e.must(http.StatusOK, e.do("PATCH", f.orgPath("/issues/"+issue.Identifier), e.chen,
		map[string]any{"assignee": "hank", "delegate": f.hiddenDelegate, "labels": []string{label.ID.String()}}))
	// Guidance for the hidden team (T31): not listed to the restricted member.
	e.must(http.StatusOK, e.do("PUT", f.orgPath("/agent-guidance"), e.chen, map[string]any{"team": "HID", "text": "hidden guidance"}))
	f.visible = e.createIssue(e.chen, map[string]any{"team": testdb.TeamKey, "title": "visible issue"}).Identifier
	// A visible issue under the hidden parent, in the hidden project and
	// milestone (an issue may sit in a project that lists none of its team, #40).
	f.child = e.createIssue(e.chen, map[string]any{"team": testdb.TeamKey, "title": "orb child"}).Identifier
	e.must(http.StatusOK, e.do("PATCH", f.orgPath("/issues/"+f.child), e.chen,
		map[string]any{"parent": issue.Identifier, "projectId": project.ID, "milestoneId": milestone.ID}))
	// Ticket 4: a comment on the hidden document; a file attachment of the
	// hidden issue (a row with no object: a download only signs a URL); an edge from the visible issue to the
	// hidden one; and an edge from the child to the hidden issue that the
	// admin removed, so the child's activity names the hidden issue (#43)
	// next to its parent, project and milestone rows.
	var docComment struct {
		ID uuid.UUID `json:"id"`
	}
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/documents/"+document.ID.String()+"/comments"), e.chen,
		map[string]any{"body": "hidden doc comment"})).json(t, &docComment)
	key, fname, ctype, size := "org/"+e.orgID.String()+"/2026/"+uuid.NewString()+"/hidden.txt", "hidden.txt", "text/plain", int64(5)
	att, err := e.q.InsertAttachment(ctx, dbq.InsertAttachmentParams{OrgID: e.orgID, IssueID: issue.ID, Kind: "file", Title: "hidden file",
		ObjectKey: &key, Filename: &fname, ContentType: &ctype, SizeBytes: &size})
	if err != nil {
		t.Fatal(err)
	}
	var rel, gone tracker.Relation
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/issues/"+f.visible+"/relations"), e.chen,
		map[string]any{"type": "related", "issue": issue.Identifier})).json(t, &rel)
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/issues/"+f.child+"/relations"), e.chen,
		map[string]any{"type": "blocks", "issue": issue.Identifier})).json(t, &gone)
	e.must(http.StatusNoContent, e.do("DELETE", f.orgPath("/issues/"+f.child+"/relations/"+gone.ID.String()), e.chen, nil))
	// LAUN-287: a customer with a request on the hidden issue, and one on the
	// visible issue. The customer is org-wide; the hidden request is not.
	var cust tracker.Customer
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/customers"), e.chen, map[string]any{"name": "Zeta Corp"})).json(t, &cust)
	var hidReq, visReq tracker.CustomerRequest
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/customers/"+cust.ID.String()+"/requests"), e.chen,
		map[string]any{"body": "hidden request text", "issue": issue.Identifier})).json(t, &hidReq)
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/customers/"+cust.ID.String()+"/requests"), e.chen,
		map[string]any{"body": "visible request text", "issue": f.visible})).json(t, &visReq)
	// LAUN-278: a template of the hidden team, and one that names a visible and the
	// hidden team (the restricted member sees neither: decisions-T98 #9).
	var hiddenPT, mixedPT tracker.ProjectTemplate
	orbTeam, err := e.q.GetTeamByKeySystem(ctx, dbq.GetTeamByKeySystemParams{OrgID: e.orgID, Key: testdb.TeamKey})
	if err != nil {
		t.Fatal(err)
	}
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/project-templates"), e.chen,
		map[string]any{"team": "HID", "name": "secret-ptemplate", "description": "secret-ptemplate text",
			"issues": []map[string]any{{"teamId": hid.ID, "title": "secret-ptemplate issue", "description": ""}}})).json(t, &hiddenPT)
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/project-templates"), e.chen,
		map[string]any{"name": "mixed-ptemplate", "teamIds": []uuid.UUID{hid.ID, orbTeam.ID}})).json(t, &mixedPT)
	// LAUN-255: a template of the hidden team (never listed, 404 by id).
	var hiddenTpl tracker.IssueTemplate
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/issue-templates"), e.chen,
		map[string]any{"team": "HID", "name": "secret-template", "description": "secret-template text"})).json(t, &hiddenTpl)
	// LAUN-383: a document template of the hidden team.
	var hiddenDT tracker.DocumentTemplate
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/document-templates"), e.chen,
		map[string]any{"team": "HID", "name": "secret-dtemplate", "content": "secret-dtemplate text"})).json(t, &hiddenDT)
	f.hidden = map[string]string{
		"dtemplate": hiddenDT.ID.String(),
		"ptemplate": hiddenPT.ID.String(), "team": "HID", "issue": issue.Identifier, "project": project.ID.String(),
		"milestone": milestone.ID.String(), "document": document.ID.String(), "comment": comment.ID.String(),
		"template": hiddenTpl.ID.String(),
		"customer": cust.ID.String(), "request": hidReq.ID.String(), "visibleRequest": visReq.ID.String(),
		"cycle": cycle.String(), "attachment": att.ID.String(), "relation": rel.ID.String(), "docComment": docComment.ID.String(),
	}
	f.marks = []string{hiddenDT.ID.String(), "secret-dtemplate", hiddenTpl.ID.String(), "secret-template", hiddenPT.ID.String(), mixedPT.ID.String(), "secret-ptemplate", "mixed-ptemplate", hid.ID.String(), "HID", issue.ID.String(), issue.Identifier, "hidden issue", project.ID.String(), "Hidden plan",
		milestone.ID.String(), document.ID.String(), comment.ID.String(), "hidden comment", cycle.String(), f.hiddenState,
		f.hiddenLabel, "hidden-label", "hidden guidance", "Hidden step",
		att.ID.String(), "hidden file", "hidden.txt", rel.ID.String(), docComment.ID.String(), "hidden doc comment",
		hidReq.ID.String(), "hidden request text"}

	orb, err := e.q.GetTeamByKeySystem(ctx, dbq.GetTeamByKeySystemParams{OrgID: e.orgID, Key: testdb.TeamKey})
	if err != nil {
		t.Fatal(err)
	}
	rid := testdb.AddMember(t, e.pool, e.orgID, "rita", "member")
	testdb.MakeRestricted(t, e.pool, e.orgID, rid, orb.ID)
	f.restrictedID, f.orbID, f.hidID = rid, orb.ID, hid.ID
	f.restricted, _ = e.newToken(rid, all)
	mid := testdb.AddMember(t, e.pool, e.orgID, "mona", "member")
	f.member, _ = e.newToken(mid, all)

	other := e.newOrg("elsewhere", "ELS")
	oid := testdb.AddMember(t, e.pool, other, "otto", "admin")
	f.outsider, _ = e.newToken(oid, all)
	f.addPlanningFixture(t)
	f.addInitiativeFixture(t)
	f.addNotifyFixture(t)
	return f
}

// fillPath puts a hidden reference (or a made-up id) in every path parameter.
func (f *teamFixture) fillPath(pattern string) string {
	re := regexp.MustCompile(`\{(\w+)\}`)
	return f.orgPath(strings.TrimSuffix(re.ReplaceAllStringFunc(pattern, func(m string) string {
		if v, ok := f.hidden[m[1:len(m)-1]]; ok {
			return v
		}
		return uuid.NewString()
	}), "/"))
}

// refKeys are the sample keys of a rule's Refs.
func refKeys(key string, r teamRule) []string {
	var out []string
	for _, ref := range r.Refs {
		out = append(out, key+" "+ref)
	}
	return out
}

// sampleRule finds the rule of a sample key ("GET /issues", "GET /issues team"
// or an outsideRules key such as "GET /api/v1/orgs").
func sampleRule(sk string) (teamRule, bool) {
	rules := allRules()
	if r, ok := rules[sk]; ok {
		return r, true
	}
	i := strings.LastIndexByte(sk, ' ')
	r, ok := rules[sk[:i]]
	if !ok || !slices.Contains(r.Refs, sk[i+1:]) {
		return teamRule{}, false
	}
	return r, true
}

func ruleKeys() []string {
	keys := make([]string, 0, len(teamRules))
	for k := range teamRules {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// methodBody is an empty JSON body for a method that takes one.
func methodBody(method string) any {
	if method == "POST" || method == "PUT" || method == "PATCH" {
		return map[string]any{}
	}
	return nil
}

// eventSeq is the org's newest event seq.
func (f *teamFixture) eventSeq() int64 {
	var n int64
	if err := f.e.pool.QueryRow(context.Background(), `SELECT coalesce(max(seq), 0) FROM events WHERE org_id = $1`, f.e.orgID).Scan(&n); err != nil {
		f.e.t.Fatal(err)
	}
	return n
}

// checkSample runs a sample by its kind (#18): a path or body reference to a
// hidden object answers as a made-up one, byte for byte once the echoed
// reference is replaced; a filter does the same with 200 or 400 (never 5xx);
// a list, feed or own route shows nothing of team B. A refused write changes
// neither the row (Snapshot) nor the change feed.
func (f *teamFixture) sampleProblem(key string, r teamRule, s teamSample) string {
	e := f.e
	kind := s.Kind
	if kind == "" {
		kind = r.Kind
	}
	var before string
	if s.Snapshot != nil {
		before = s.Snapshot()
	}
	seq := f.eventSeq()
	var got resp
	if s.Stream {
		got = f.readStream(f.restricted, s.Path)
	} else {
		got = e.do(s.Method, s.Path, f.restricted, s.Body)
	}
	switch kind {
	case rulePath, ruleBody, ruleFilter:
		want := e.do(s.Method, s.MissingPath, f.restricted, s.MissingBody)
		switch kind {
		case rulePath:
			if got.status != http.StatusNotFound || want.status != http.StatusNotFound {
				return fmt.Sprintf("%s: hidden = %d, made-up = %d, want 404; body %s", key, got.status, want.status, got.body)
			}
		case ruleBody:
			status := http.StatusBadRequest
			if s.Status != 0 {
				status = s.Status
			}
			if got.status != status || want.status != status {
				return fmt.Sprintf("%s: hidden = %d, made-up = %d, want %d; body %s", key, got.status, want.status, status, got.body)
			}
		case ruleFilter:
			if (want.status != http.StatusOK && want.status != http.StatusBadRequest) || got.status != want.status {
				return fmt.Sprintf("%s: hidden = %d, made-up = %d, want both 200 or both 400; body %s", key, got.status, want.status, got.body)
			}
		}
		gb := bytes.ReplaceAll(got.body, []byte(s.HiddenRef), []byte("<ref>"))
		wb := bytes.ReplaceAll(want.body, []byte(s.Made), []byte("<ref>"))
		if !bytes.Equal(gb, wb) {
			return fmt.Sprintf("%s: a hidden object answers differently from a made-up one:\nhidden  %s\nmade-up %s", key, gb, wb)
		}
		for _, h := range []string{"Content-Type", "Location"} {
			if got.header.Get(h) != want.header.Get(h) {
				return fmt.Sprintf("%s: header %s differs: %q vs %q", key, h, got.header.Get(h), want.header.Get(h))
			}
		}
	case ruleList, ruleFeed, ruleOwn:
		if got.status != http.StatusOK {
			return fmt.Sprintf("%s: status %d; body %s", key, got.status, got.body)
		}
		for _, m := range f.marks {
			if bytes.Contains(got.body, []byte(m)) {
				return fmt.Sprintf("%s: the restricted member's answer holds %q of the hidden team: %s", key, m, got.body)
			}
		}
	default:
		return fmt.Sprintf("%s: a %s rule has no sample check", key, kind)
	}
	if s.Snapshot != nil {
		if after := s.Snapshot(); after != before {
			return fmt.Sprintf("%s: a refused write changed the row:\nbefore %s\nafter  %s", key, before, after)
		}
	}
	if s.Method != "GET" {
		if n := f.eventSeq(); n != seq {
			return fmt.Sprintf("%s: a refused write emitted %d events", key, n-seq)
		}
	}
	if s.Check != nil {
		if p := s.Check(got.body); p != "" {
			return key + ": " + p
		}
	}
	for i, a := range s.Also {
		if p := f.sampleProblem(fmt.Sprintf("%s (also %d)", key, i+1), r, a); p != "" {
			return p
		}
	}
	return ""
}

// readStream reads an event stream from seq 0. It first makes a marker
// (an issue of the visible team, by the admin), so every caller of the
// fixture can see the newest event; it returns everything the stream wrote up
// to the end of that event. A stream that does not reach it in 15 s fails.
// The inbox stream (ticket 7) is read up to the end of its first count
// event, which ends its first drain.
func (f *teamFixture) readStream(token, path string) resp {
	e := f.e
	e.t.Helper()
	e.createIssue(e.chen, map[string]any{"team": testdb.TeamKey, "title": "stream marker"})
	want := fmt.Sprintf("id: %d\n", f.eventSeq())
	if strings.Contains(path, "/notifications/stream") {
		want = "event: count\n"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", e.srv.URL+path, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.authorize(req, token)
	req.Header.Set("Last-Event-ID", "0")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		return resp{status: res.StatusCode, body: b, header: res.Header}
	}
	var buf bytes.Buffer
	br := bufio.NewReader(res.Body)
	seen := false
	for {
		line, err := br.ReadString('\n')
		buf.WriteString(line)
		if err != nil {
			e.t.Fatalf("stream %s ended before the marker (%v); read:\n%s", path, err, buf.String())
		}
		if line == want {
			seen = true
		}
		if seen && line == "\n" {
			return resp{status: res.StatusCode, body: buf.Bytes(), header: res.Header}
		}
	}
}

// checkSample fails the test on the sample's problem.
func (f *teamFixture) checkSample(t *testing.T, key string, r teamRule, s teamSample) {
	t.Helper()
	if p := f.sampleProblem(key, r, s); p != "" {
		t.Fatal(p)
	}
}

// TestTeamRules_RestrictedMember is Test B. An admin rule answers 403 to a
// restricted member today (the org role decides, #2), so its case runs whatever
// the flag says; every other Enforced rule runs its sample.
func TestTeamRules_RestrictedMember(t *testing.T) {
	newTeamFixture(t).runRestrictedRules(t)
}

// runRestrictedRules is Test B for the fixture's f.restricted token. The
// limited-token run (TestTeamRules_LimitedToken, LAUN-300) swaps that token
// for one of an all-teams user that lists team ORB only, and runs it again.
func (f *teamFixture) runRestrictedRules(t *testing.T) {
	e := f.e
	var enforced int
	rules := allRules()
	keys := make([]string, 0, len(rules))
	for k := range rules {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		r := rules[key]
		method, pattern, _ := strings.Cut(key, " ")
		if f.limited && refusesLimitedToken(key) {
			res := e.do(method, f.fillPath(pattern), f.restricted, methodBody(method))
			if res.status != http.StatusForbidden || res.errCode(t) != "forbidden" || !strings.Contains(string(res.body), "team-limited token") {
				t.Errorf("%s: a team-limited token got %d %s, want 403 forbidden (team-limited token)", key, res.status, res.body)
			}
			continue
		}
		switch {
		case r.Kind == ruleAdmin && teamRules[key].Kind == ruleAdmin:
			res := e.do(method, f.fillPath(pattern), f.restricted, methodBody(method))
			if res.status != http.StatusForbidden || res.errCode(t) != "forbidden" {
				t.Errorf("admin rule %s: a restricted member got %d %s, want 403 forbidden", key, res.status, res.body)
			}
		case r.Kind == ruleNone || !r.Enforced:
		default:
			enforced++
			for _, sk := range append([]string{key}, refKeys(key, r)...) {
				sample, ok := teamRuleSamples[sk]
				if !ok {
					t.Errorf("rule %s is Enforced but has no Test B sample %q in teamRuleSamples", key, sk)
					continue
				}
				t.Run(sk, func(t *testing.T) { f.checkSample(t, sk, r, sample(f)) })
			}
		}
	}
	for k := range teamRuleSamples {
		if _, ok := sampleRule(k); !ok {
			t.Errorf("teamRuleSamples has %q, which names no rule or Ref in teamRules or outsideRules", k)
		}
	}
	t.Logf("%d of %d rules are Enforced", enforced, len(rules))
}

// TestTeamRules_Harness shows the harness works: the sample of GET
// /teams/{team} passes and an all-teams member and an admin still read the
// team; the body-ref samples of PATCH /issues (flipped in ticket 5) pass
// already; and the list marks are real.
func TestTeamRules_Harness(t *testing.T) {
	f := newTeamFixture(t)
	key := "GET /teams/{team}"
	s := teamRuleSamples[key](f)
	f.checkSample(t, key, teamRules[key], s)
	for who, tok := range map[string]string{"member": f.member, "admin": f.e.chen} {
		if res := f.e.do("GET", s.Path, tok, nil); res.status != http.StatusOK {
			t.Errorf("%s reads the team: %d %s", who, res.status, res.body)
		}
	}
	// The write and filter paths of the harness: these refs are scoped since 2a
	// (checkPlanningRefs, resolveIssueID), so they pass before their flags.
	for _, k := range []string{"PATCH /issues/{issue} projectId", "PATCH /issues/{issue} parent", "GET /issues parent", "GET /issues cycle"} {
		r, _ := sampleRule(k)
		t.Run(k, func(t *testing.T) { f.checkSample(t, k, r, teamRuleSamples[k](f)) })
	}
	// The marks are real: every list sample of the restricted member, read
	// by the all-teams member, holds team B (so the mark check can fail).
	for _, k := range []string{"GET /", "GET /api/v1/orgs", "GET /teams", "GET /agent-guidance", "GET /labels", "GET /issues"} {
		s := teamRuleSamples[k](f)
		res := f.e.do("GET", s.Path, f.member, nil)
		if res.status != http.StatusOK || !bytes.Contains(res.body, []byte("HID")) {
			t.Errorf("%s: the all-teams member does not see team B: %d %s", k, res.status, res.body)
		}
	}
	// Ticket 4: the all-teams member reads team B in the includes, the
	// relations and the activity the restricted member reads without it.
	for _, k := range []string{"GET /issues/{issue} include", "GET /issues/{issue}/activity", "GET /issues/{issue}/relations"} {
		a := teamRuleSamples[k](f).Also[0]
		res := f.e.do("GET", a.Path, f.member, nil)
		if res.status != http.StatusOK || !bytes.Contains(res.body, []byte(f.hidden["issue"])) {
			t.Errorf("%s: the all-teams member does not see the hidden issue: %d %s", k, res.status, res.body)
		}
		if a.Check != nil && a.Check(res.body) == "" {
			t.Errorf("%s: the Check passes for the all-teams member, so it cannot fail", k)
		}
	}
	// The Check functions are real: for the all-teams member the project
	// label counts the hidden project, and project=none leaves the child out.
	pl := teamRuleSamples["GET /project-labels"](f)
	if p := pl.Check(f.e.do("GET", pl.Path, f.member, nil).body); !strings.Contains(p, "projectCount 1") {
		t.Errorf("GET /project-labels as the all-teams member: %q, want a count of 1", p)
	}
	none := teamRuleSamples["GET /issues project"](f).Also[0]
	if p := none.Check(f.e.do("GET", none.Path, f.member, nil).body); !strings.Contains(p, "does not hold") {
		t.Errorf("project=none as the all-teams member: %q, want the child left out", p)
	}
}

// TestTeamRules_CrossOrg: every route under /orgs/{org} answers 404 not_found
// to an admin of another org, whatever the rule (the cross-org rule of
// AGENTS.md, over the whole rule table).
func TestTeamRules_CrossOrg(t *testing.T) {
	f := newTeamFixture(t)
	for _, key := range ruleKeys() {
		method, pattern, _ := strings.Cut(key, " ")
		res := f.e.do(method, f.fillPath(pattern), f.outsider, methodBody(method))
		if res.status != http.StatusNotFound || res.errCode(t) != "not_found" {
			t.Errorf("%s: an admin of another org got %d %s, want 404 not_found", key, res.status, res.body)
		}
	}
}

// TestTeamRules_SamplesRun runs every sample today, before its rule is
// Enforced, to show it is well formed: as the admin and as the restricted
// member, no answer is a 5xx, and each sample key names a rule or a Ref.
func TestTeamRules_SamplesRun(t *testing.T) {
	f := newTeamFixture(t)
	keys := make([]string, 0, len(teamRuleSamples))
	for k := range teamRuleSamples {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, ok := sampleRule(k); !ok {
			t.Errorf("sample %q names no rule or Ref", k)
		}
		s := teamRuleSamples[k](f)
		for who, tok := range map[string]string{"admin": f.e.chen, "restricted": f.restricted} {
			for _, req := range []struct {
				path string
				body any
			}{{s.Path, s.Body}, {s.MissingPath, s.MissingBody}} {
				if req.path == "" {
					continue
				}
				if s.Stream {
					if res := f.readStream(tok, req.path); res.status != http.StatusOK {
						t.Errorf("%s as %s: stream %s answered %d %s", k, who, req.path, res.status, res.body)
					}
					continue
				}
				if res := f.e.do(s.Method, req.path, tok, req.body); res.status >= 500 {
					t.Errorf("%s as %s: %s %s answered %d %s", k, who, s.Method, req.path, res.status, res.body)
				}
			}
		}
	}
}

// commentIssuesPath is POST /comments/{comment}/issues on the hidden issue's
// comment, and (Also) on the hidden document's comment, against a made-up id (LAUN-261).
func (f *teamFixture) commentIssuesPath() teamSample {
	body := map[string]any{"asSubIssue": true}
	one := func(ref string) teamSample {
		made := uuid.NewString()
		return teamSample{Kind: rulePath, Method: "POST", Path: f.orgPath("/comments/" + ref + "/issues"),
			MissingPath: f.orgPath("/comments/" + made + "/issues"),
			Body:        body, MissingBody: body, HiddenRef: ref, Made: made, Snapshot: f.rows("issues")}
	}
	s := one(f.hidden["comment"])
	s.Also = []teamSample{one(f.hidden["docComment"])}
	return s
}
