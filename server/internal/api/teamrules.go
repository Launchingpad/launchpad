package api

import "strings"

// Team rules (decisions-T20-team-access.md #17): every route declares how its
// team access is decided, so a new route cannot merge without a decision.
//
// teamRules holds the routes under /orgs/{org} (keyed "METHOD pattern", with
// the pattern relative to /api/v1/orgs/{org}); outsideRules holds every other
// route, keyed by the full pattern (public and install-level routes, and the
// three webhooks, the only routes under /orgs/{org} outside Authenticate).
// TestTeamRulesCoverRouter (Test A) fails on a route with no entry and on an
// entry with no route.
//
// Enforced says the route already filters by the caller's visible teams. Each
// build ticket flips the flags of its routes (Ticket names it) and adds the
// Test B samples of the rule and its Refs. TestNoSelectedWriterWhileUnenforced
// fails while anything can write team access (the spec, the SQL, a Go request
// struct) and any flag, inside or outside /orgs/{org}, is false (#19). Since
// ticket 8 every flag is true (TestTeamRules_AllEnforced), so a new route must
// be enforced, with its samples, when it is added.

// ruleKind is the kind of a team rule (#17).
type ruleKind string

const (
	ruleList   ruleKind = "list"   // a list: rows of hidden teams are left out
	rulePath   ruleKind = "path"   // a path parameter names the object: hidden is 404
	ruleBody   ruleKind = "body"   // a body field names the object: hidden is 400 unknown
	ruleFilter ruleKind = "filter" // a query parameter names the object: as unknown
	ruleFeed   ruleKind = "feed"   // the change feed (#55, #56)
	ruleOwn    ruleKind = "own"    // the caller's own rows (#62, #64)
	ruleAdmin  ruleKind = "admin"  // org admin only: a restricted member gets 403
	ruleNone   ruleKind = "none"   // no team data; Reason says why
)

// teamRule is the rule of one route.
type teamRule struct {
	Kind ruleKind
	// Resource is what the route reads or writes (list, path, body, filter).
	Resource string
	// Param is the path parameter (path), the body field (body) or the query
	// parameter (filter) that names the object.
	Param string
	// Refs are the other body fields or query parameters that name a
	// team-owned object; the same rule covers them (#10, #21).
	Refs []string
	// Reason says why a none, own or admin route reads no hidden row.
	Reason string
	// Ticket is the build ticket of the note's ticket list that enforces the
	// rule and flips Enforced.
	Ticket string
	// Enforced is true once the route filters by the visible set and Test B
	// has a sample for it.
	Enforced bool
}

func listRule(resource, ticket string, refs ...string) teamRule {
	return teamRule{Kind: ruleList, Resource: resource, Ticket: ticket, Refs: refs}
}

func pathRule(resource, param, ticket string, refs ...string) teamRule {
	return teamRule{Kind: rulePath, Resource: resource, Param: param, Ticket: ticket, Refs: refs}
}

func bodyRule(resource, field, ticket string, refs ...string) teamRule {
	return teamRule{Kind: ruleBody, Resource: resource, Param: field, Ticket: ticket, Refs: refs}
}

func feedRule(ticket string) teamRule {
	return teamRule{Kind: ruleFeed, Resource: "event", Ticket: ticket}
}

func ownRule(reason, ticket string) teamRule {
	return teamRule{Kind: ruleOwn, Reason: reason, Ticket: ticket}
}

// admin routes need the org admin role (auth.RequireScope(admin)); admins see
// every team (#2, #12). Ticket 8 flipped their flags with the last ones: Test
// B checks that a restricted member gets 403 forbidden on each.
func adminRule() teamRule {
	return teamRule{Kind: ruleAdmin, Reason: "org admin only (#2)", Ticket: "8", Enforced: true}
}

// enforced marks a rule whose route filters by the visible set and whose
// Test B samples (the rule and each Ref) pass.
func (r teamRule) enforced() teamRule {
	r.Enforced = true
	return r
}

// noneRule: the route reads or writes no team-owned row (Reason says why).
// Ticket 8 reviewed every one and flipped their flags with the last ones.
func noneRule(reason string) teamRule {
	return teamRule{Kind: ruleNone, Reason: reason, Ticket: "8", Enforced: true}
}

// webhookRule: a public webhook acts with system authority (#65). Its answer
// is a status only (tracker.WebhookResult), which never depends on whether an
// issue matched; a repository with a team matches that team only, and the
// guard (tracker.CheckWebhookGuard) keeps a repository with no team from
// existing next to restricted access. Ticket 8.
func webhookRule() teamRule {
	return teamRule{Kind: ruleNone, Reason: "public webhook, system authority; the answer is a status only and a mapped team limits the match (#65)", Ticket: "8", Enforced: true}
}

// refusesLimitedToken says whether a route under /orgs/{org} answers 403 to a
// team-limited token (LAUN-300, decisions-T67 #10). Delivery (webhooks, push,
// mail, follows, subscriptions) follows the OWNER's access, so everything the
// owner can configure or read as a person is refused here, in the same place
// as the agents' refusal (refuseAgentsWith). key is "METHOD pattern".
// TestTeamRules_LimitedToken probes each such route and checks the answer.
func refusesLimitedToken(key string) bool {
	_, pattern, _ := strings.Cut(key, " ")
	return strings.HasPrefix(pattern, "/me/") || strings.HasPrefix(pattern, "/notifications") ||
		strings.HasSuffix(pattern, "/subscription") ||
		// Reminders are per-user and follow the owner's access (decisions-T86).
		pattern == "/reminders" || strings.HasPrefix(pattern, "/reminders/") || strings.HasSuffix(pattern, "/reminder") ||
		key == "GET /teams/{team}/git-workflow" ||
		// Merged from develop, behind refuseAgentsSavedViews / the export's own
		// refuseAgentsWith: saved views and the org export are refused here too.
		pattern == "/views" || strings.HasPrefix(pattern, "/views/") || key == "GET /export" ||
		// A triage snooze is the owner's private row (LAUN-281, decisions-T94 #12): refused behind refuseAgentsTriageSnooze.
		pattern == "/issues/{issue}/triage/snooze" ||
		// The Pulse feed follows the owner's follows and leads (LAUN-296, decisions-T87): refused behind refuseAgents.
		key == "GET /pulse" ||
		// Dashboards are the owner's saved queries (LAUN-305, decisions-T120): refused to a team-limited token.
		pattern == "/dashboards" || strings.HasPrefix(pattern, "/dashboards/") ||
		// Triage rules are refused to agents and to a team-limited token alike (LAUN-282, decisions-T105).
		key == "GET /teams/{team}/triage-rules" || key == "POST /teams/{team}/triage-rules/preview" ||
		// Recurring issues run with the creator's own access (LAUN-263, decisions-T103): refused behind refuseRecurringAgents.
		strings.HasPrefix(pattern, "/teams/{team}/recurring-issues")
}

// teamRules: the routes under /orgs/{org}, in the order of router.go.
var teamRules = map[string]teamRule{
	// The org row carries the default team's key (GetOrgFull): a hidden
	// default team is not named (#9); the key is null. Ticket 3.
	"GET /":                                  listRule("org row (default team key)", "3").enforced(),
	"PATCH /":                                adminRule(),
	"GET /avatar":                            noneRule("the org avatar (#7)"),
	"POST /avatar/prepare":                   adminRule(),
	"PUT /avatar":                            adminRule(),
	"DELETE /avatar":                         adminRule(),
	"GET /onboarding":                        adminRule(),
	"PUT /onboarding/skip":                   adminRule(),
	"GET /export":                            listRule("export (issues, comments, projects, cycles)", "56", "team").enforced(),
	"GET /agent-guidance":                    listRule("agent guidance", "3", "team").enforced(),
	"PUT /agent-guidance":                    adminRule(),
	"DELETE /agent-guidance":                 adminRule(),
	"GET /chat-services":                     adminRule(),
	"POST /chat-services":                    adminRule(),
	"GET /chat-services/{service}":           adminRule(),
	"PATCH /chat-services/{service}":         adminRule(),
	"DELETE /chat-services/{service}":        adminRule(),
	"POST /chat-services/{service}/test":     adminRule(),
	"GET /webhooks":                          adminRule(),
	"POST /webhooks":                         adminRule(),
	"GET /webhooks/{webhook}":                adminRule(),
	"PATCH /webhooks/{webhook}":              adminRule(),
	"DELETE /webhooks/{webhook}":             adminRule(),
	"POST /webhooks/{webhook}/rotate-secret": adminRule(),
	"GET /webhooks/{webhook}/deliveries":     adminRule(),
	"POST /webhooks/{webhook}/test":          adminRule(),
	"POST /webhooks/{webhook}/deliveries/{delivery}/redeliver": adminRule(),
	"GET /push":       adminRule(),
	"PUT /push":       adminRule(),
	"DELETE /push":    adminRule(),
	"POST /push/test": adminRule(),

	"GET /teams":                                listRule("team", "3").enforced(),
	"POST /teams":                               adminRule(),
	"GET /teams/{team}":                         pathRule("team", "team", "3").enforced(),
	"PATCH /teams/{team}":                       adminRule(),
	"DELETE /teams/{team}":                      adminRule(),
	"GET /teams/{team}/states":                  pathRule("team", "team", "3").enforced(),
	"POST /teams/{team}/states":                 adminRule(),
	"PUT /teams/{team}/states/order":            adminRule(),
	"PATCH /teams/{team}/states/{state}":        adminRule(),
	"DELETE /teams/{team}/states/{state}":       adminRule(),
	"GET /teams/{team}/products":                pathRule("team", "team", "5").enforced(),
	"GET /teams/{team}/git-workflow":            pathRule("team", "team", "LAUN-244").enforced(),
	"PUT /teams/{team}/git-workflow":            adminRule(),
	"GET /teams/{team}/inbound-hooks":           adminRule(),
	"POST /teams/{team}/inbound-hooks":          adminRule(),
	"PATCH /teams/{team}/inbound-hooks/{hook}":  adminRule(),
	"DELETE /teams/{team}/inbound-hooks/{hook}": adminRule(),
	"GET /teams/{team}/triage-rules":            pathRule("team", "team", "LAUN-282").enforced(),
	"PUT /teams/{team}/triage-rules":            adminRule(),
	"GET /teams/{team}/triage":                  pathRule("team", "team", "LAUN-283").enforced(),
	"PUT /teams/{team}/triage":                  adminRule(),
	"POST /teams/{team}/triage-rules/preview":   pathRule("team", "team", "LAUN-282").enforced(),

	// LAUN-263: a team's recurring issues. A hidden team is the 404 of a made-up one;
	// the POST body names a source issue (a hidden one is 400).
	"GET /teams/{team}/recurring-issues":                pathRule("team", "team", "LAUN-263").enforced(),
	"POST /teams/{team}/recurring-issues":               pathRule("team", "team", "LAUN-263", "issue").enforced(),
	"PATCH /teams/{team}/recurring-issues/{recurring}":  pathRule("team", "team", "LAUN-263").enforced(),
	"DELETE /teams/{team}/recurring-issues/{recurring}": pathRule("team", "team", "LAUN-263").enforced(),

	// LAUN-308 (decisions-T119): a hidden team's pipeline and releases are the 404 of a made-up team.
	"GET /teams/{team}/release-pipeline":                     pathRule("team", "team", "LAUN-308").enforced(),
	"PUT /teams/{team}/release-pipeline":                     adminRule(),
	"GET /teams/{team}/releases":                             pathRule("team", "team", "LAUN-308").enforced(),
	"POST /teams/{team}/releases":                            pathRule("team", "team", "LAUN-308").enforced(),
	"POST /teams/{team}/releases/sync":                       pathRule("team", "team", "LAUN-308").enforced(),
	"GET /teams/{team}/releases/{release}":                   pathRule("team", "team", "LAUN-308").enforced(),
	"PATCH /teams/{team}/releases/{release}":                 pathRule("team", "team", "LAUN-308").enforced(),
	"DELETE /teams/{team}/releases/{release}":                adminRule(),
	"POST /teams/{team}/releases/{release}/issues":           pathRule("team", "team", "LAUN-308").enforced(),
	"DELETE /teams/{team}/releases/{release}/issues/{issue}": pathRule("team", "team", "LAUN-308").enforced(),

	// Products follow the project rule (#69). The ticket list names no
	// product ticket; ticket 5 (planning objects) takes them.
	"GET /products":                           listRule("product", "5").enforced(),
	"POST /products":                          adminRule(),
	"GET /products/{product}":                 pathRule("product", "product", "5").enforced(),
	"PATCH /products/{product}":               adminRule(),
	"DELETE /products/{product}":              adminRule(),
	"PUT /products/{product}/teams":           adminRule(),
	"PUT /products/{product}/teams/{team}":    adminRule(),
	"DELETE /products/{product}/teams/{team}": adminRule(),

	// lead and labelIds name no team-owned object: any member may lead (#46),
	// and project labels are org-wide (decisions-T28). They are not Refs.
	"GET /projects":                             listRule("project", "5", "team", "label", "member", "initiative").enforced(),
	"POST /projects":                            bodyRule("project", "teams", "5", "templateId").enforced(),
	"GET /projects/{project}":                   pathRule("project", "project", "5").enforced(),
	"PATCH /projects/{project}":                 pathRule("project", "project", "5", "teams").enforced(),
	"DELETE /projects/{project}":                adminRule(),
	"POST /projects/{project}/save-as-template": adminRule(),
	// LAUN-278 (decisions-T98): a template that names a hidden team is not listed and is 404.
	"GET /project-templates":               listRule("project template", "LAUN-278", "team").enforced(),
	"POST /project-templates":              adminRule(),
	"GET /project-templates/{template}":    pathRule("project template", "template", "LAUN-278").enforced(),
	"PATCH /project-templates/{template}":  adminRule(),
	"DELETE /project-templates/{template}": adminRule(),
	// The catalogue is org-wide (decisions-T28); projectCount counts visible
	// projects only (#36).
	// LAUN-255 (decisions-T79): templates of a hidden team are not listed and are 404.
	"GET /document-templates":                   listRule("document template", "LAUN-383", "team").enforced(),
	"POST /document-templates":                  adminRule(),
	"GET /document-templates/{template}":        pathRule("document template", "template", "LAUN-383").enforced(),
	"PATCH /document-templates/{template}":      adminRule(),
	"DELETE /document-templates/{template}":     adminRule(),
	"GET /issue-templates":                      listRule("issue template", "LAUN-255", "team").enforced(),
	"POST /issue-templates":                     adminRule(),
	"GET /issue-templates/{template}":           pathRule("issue template", "template", "LAUN-255").enforced(),
	"PATCH /issue-templates/{template}":         adminRule(),
	"DELETE /issue-templates/{template}":        adminRule(),
	"GET /project-labels":                       listRule("project label (projectCount)", "3").enforced(),
	"POST /project-labels":                      adminRule(),
	"PATCH /project-labels/{label}":             adminRule(),
	"DELETE /project-labels/{label}":            adminRule(),
	"GET /projects/{project}/avatar":            pathRule("project", "project", "5").enforced(),
	"POST /projects/{project}/avatar/prepare":   pathRule("project", "project", "5").enforced(),
	"PUT /projects/{project}/avatar":            pathRule("project", "project", "5").enforced(),
	"DELETE /projects/{project}/avatar":         pathRule("project", "project", "5").enforced(),
	"GET /projects/{project}/graph":             pathRule("project", "project", "5").enforced(),
	"GET /projects/{project}/members":           pathRule("project", "project", "LAUN-357").enforced(),
	"POST /projects/{project}/members":          pathRule("project", "project", "LAUN-357").enforced(),
	"DELETE /projects/{project}/members/{user}": pathRule("project", "project", "LAUN-357").enforced(),
	"GET /projects/{project}/updates":           pathRule("project", "project", "5").enforced(),
	"POST /projects/{project}/updates":          pathRule("project", "project", "5").enforced(),
	"GET /projects/{project}/updates/{update}":  pathRule("project", "project", "5").enforced(),
	// LAUN-274: dependencies follow the project in the path; the other end is a body reference (hidden is 400).
	"GET /projects/{project}/dependencies":                 pathRule("project", "project", "5").enforced(),
	"POST /projects/{project}/dependencies":                pathRule("project", "project", "5", "projectId").enforced(),
	"DELETE /projects/{project}/dependencies/{dependency}": pathRule("project", "project", "5").enforced(),
	"PATCH /projects/{project}/updates/{update}":           pathRule("project", "project", "5").enforced(),
	"DELETE /projects/{project}/updates/{update}":          pathRule("project", "project", "5").enforced(),
	// LAUN-276: a resource follows its project (a hidden project is 404).
	"GET /projects/{project}/resources":               pathRule("project", "project", "5").enforced(),
	"POST /projects/{project}/resources":              pathRule("project", "project", "5").enforced(),
	"PUT /projects/{project}/resources/order":         pathRule("project", "project", "5").enforced(),
	"PATCH /projects/{project}/resources/{resource}":  pathRule("project", "project", "5").enforced(),
	"DELETE /projects/{project}/resources/{resource}": pathRule("project", "project", "5").enforced(),
	// LAUN-260: a reaction follows its target (a hidden target is 404).
	"POST /projects/{project}/updates/{update}/reactions":   pathRule("project", "project", "5").enforced(),
	"DELETE /projects/{project}/updates/{update}/reactions": pathRule("project", "project", "5").enforced(),
	// LAUN-287 (decisions-T110): a customer is org-wide; its requests follow the
	// issue or project they are attached to (a hidden one is left out of a list
	// and a count, and is 404 by path, 400 in a body).
	"GET /customers":                            listRule("customer (requestCount)", "LAUN-287").enforced(),
	"POST /customers":                           noneRule("a customer is org-wide and holds no team row (T110 #5)"),
	"GET /customers/{customer}":                 listRule("customer (requestCount)", "LAUN-287").enforced(),
	"PATCH /customers/{customer}":               noneRule("a customer is org-wide and holds no team row (T110 #5)"),
	"DELETE /customers/{customer}":              adminRule(),
	"POST /customers/{customer}/merge":          adminRule(),
	"GET /customers/{customer}/requests":        listRule("customer request", "LAUN-287").enforced(),
	"POST /customers/{customer}/requests":       bodyRule("customer request", "issue", "LAUN-287", "project").enforced(),
	"GET /customer-requests/export":             adminRule(),
	"GET /customer-requests/{request}":          pathRule("customer request", "request", "LAUN-287").enforced(),
	"PATCH /customer-requests/{request}":        pathRule("customer request", "request", "LAUN-287", "issue", "project").enforced(),
	"DELETE /customer-requests/{request}":       pathRule("customer request", "request", "LAUN-287").enforced(),
	"GET /issues/{issue}/customer-requests":     pathRule("issue", "issue", "LAUN-287").enforced(),
	"GET /projects/{project}/customer-requests": pathRule("project", "project", "LAUN-287").enforced(),
	"GET /project-statuses":                     noneRule("org-wide catalogue (decisions-T29)"),
	"POST /project-statuses":                    adminRule(),
	"PUT /project-statuses/order":               adminRule(),
	"PATCH /project-statuses/{status}":          adminRule(),
	"DELETE /project-statuses/{status}":         adminRule(),

	// LAUN-271 (decisions-T99 #12 to #14): an initiative is visible with no lead team or when the caller sees
	// it; its projects, rollup and document resources are the caller's visible ones. Every write is admin.
	"GET /initiatives":                                      listRule("initiative", "LAUN-271", "team", "project", "parent").enforced(),
	"POST /initiatives":                                     adminRule(),
	"GET /initiatives/{initiative}":                         pathRule("initiative", "initiative", "LAUN-271").enforced(),
	"PATCH /initiatives/{initiative}":                       adminRule(),
	"DELETE /initiatives/{initiative}":                      adminRule(),
	"GET /initiatives/{initiative}/projects":                pathRule("initiative", "initiative", "LAUN-271").enforced(),
	"GET /initiatives/{initiative}/resources":               pathRule("initiative", "initiative", "LAUN-271").enforced(),
	"POST /initiatives/{initiative}/resources":              adminRule(),
	"PATCH /initiatives/{initiative}/resources/{resource}":  adminRule(),
	"DELETE /initiatives/{initiative}/resources/{resource}": adminRule(),
	// LAUN-272 (decisions-T136 #8): an update follows its initiative; a hidden initiative is the 404 of a missing one.
	"GET /initiatives/{initiative}/updates":             pathRule("initiative", "initiative", "LAUN-272").enforced(),
	"POST /initiatives/{initiative}/updates":            pathRule("initiative", "initiative", "LAUN-272").enforced(),
	"GET /initiatives/{initiative}/updates/{update}":    pathRule("initiative", "initiative", "LAUN-272").enforced(),
	"PATCH /initiatives/{initiative}/updates/{update}":  pathRule("initiative", "initiative", "LAUN-272").enforced(),
	"DELETE /initiatives/{initiative}/updates/{update}": pathRule("initiative", "initiative", "LAUN-272").enforced(),

	"GET /milestones":                      listRule("milestone", "5", "project").enforced(),
	"POST /milestones":                     bodyRule("milestone", "projectId", "5").enforced(),
	"GET /milestones/{milestone}":          pathRule("milestone", "milestone", "5").enforced(),
	"PATCH /milestones/{milestone}":        pathRule("milestone", "milestone", "5").enforced(),
	"DELETE /milestones/{milestone}":       pathRule("milestone", "milestone", "5").enforced(),
	"POST /milestones/{milestone}/convert": pathRule("milestone", "milestone", "5").enforced(),

	"GET /cycles":                   listRule("cycle", "5", "team").enforced(),
	"GET /cycles/{cycle}":           pathRule("cycle", "cycle", "5").enforced(),
	"PATCH /cycles/{cycle}":         pathRule("cycle", "cycle", "5").enforced(),
	"POST /cycles/{cycle}/complete": adminRule(),
	"DELETE /cycles/{cycle}":        adminRule(),
	"GET /cycles/{cycle}/snapshots": pathRule("cycle", "cycle", "5").enforced(),
	"GET /cycles/{cycle}/capacity":  pathRule("cycle", "cycle", "5").enforced(),

	"GET /documents":                      listRule("document", "5", "project", "team", "issue", "cycle", "initiative").enforced(),
	"POST /documents":                     bodyRule("document", "projectId", "5", "teamId", "issueId", "cycleId", "initiativeId", "templateId").enforced(),
	"GET /documents/{document}":           pathRule("document", "document", "5").enforced(),
	"PATCH /documents/{document}":         pathRule("document", "document", "5", "projectId", "teamId", "issueId", "cycleId", "initiativeId").enforced(),
	"GET /documents/{document}/comments":  pathRule("document", "document", "5").enforced(),
	"POST /documents/{document}/comments": pathRule("document", "document", "5", "parentId").enforced(),
	// LAUN-303: the history follows its document (a hidden document is 404).
	"GET /documents/{document}/versions":                    pathRule("document", "document", "5").enforced(),
	"GET /documents/{document}/versions/{version}":          pathRule("document", "document", "5").enforced(),
	"DELETE /documents/{document}/versions":                 adminRule(),
	"POST /documents/{document}/versions/{version}/restore": pathRule("document", "document", "5").enforced(),

	// Labels are org-wide or of one team (LAUN-54): a team label follows its
	// team (#8); issueCount counts visible issues only.
	"GET /labels":  listRule("label", "3", "team").enforced(),
	"POST /labels": bodyRule("label", "team", "3").enforced(),
	// LAUN-406: admin scope (org admins see every team); other org is 404.
	"PATCH /labels/{label}":  adminRule(),
	"DELETE /labels/{label}": adminRule(),

	// LAUN-291: search reads issues, projects, documents and their comments through the same scopes.
	"GET /search":         listRule("search", "5", "team", "state", "assignee").enforced(),
	"GET /issues":         listRule("issue", "3", "team", "project", "milestone", "cycle", "parent", "assignee", "delegate", "label", "state", "query", "product", "filter").enforced(),
	"POST /issues/search": listRule("issue", "3", "filter").enforced(),
	"POST /issues":        bodyRule("issue", "team", "5", "parent", "projectId", "milestoneId", "cycleId", "state", "labels", "templateId").enforced(),
	"GET /insights":       listRule("issue", "304", "team", "project", "cycle", "parent", "assignee", "label", "state", "query", "product", "filter").enforced(),
	// LAUN-345: a hidden issue in the list is the per-issue 404 of a missing one.
	"POST /issues/bulk-update": bodyRule("issue", "issues", "5", "cycleId", "state", "labels", "addLabels", "removeLabels").enforced(),
	// LAUN-267: the shared fields are those of POST /issues; one team, one transaction.
	// LAUN-256 (decisions-T93 #5): the issue is the path (hidden is 404); the target team is a body reference
	// (hidden, unknown and other-org read alike, 400); the state, labels and cycle must belong to the target.
	"POST /issues/bulk-move":    bodyRule("issue", "issues", "5", "team").enforced(),
	"POST /issues/{issue}/move": pathRule("issue", "issue", "5", "team", "state", "labels", "cycleId").enforced(),
	"POST /issues/bulk-create":  bodyRule("issue", "team", "5", "parent", "projectId", "milestoneId", "cycleId", "state", "labels").enforced(),
	"GET /issues/{issue}":       pathRule("issue", "issue", "4", "include").enforced(),
	"PATCH /issues/{issue}":     pathRule("issue", "issue", "5", "parent", "projectId", "milestoneId", "cycleId", "state", "labels", "addLabels", "removeLabels", "placeAfter", "placeBefore").enforced(),
	"DELETE /issues/{issue}":    adminRule(),
	// LAUN-257: a hidden issue is 404 like a missing one.
	"POST /issues/{issue}/archive":   pathRule("issue", "issue", "4").enforced(),
	"POST /issues/{issue}/unarchive": pathRule("issue", "issue", "4").enforced(),
	// LAUN-281: a hidden issue is 404; a hidden duplicateOf is 400 unknown (the body rule).
	"POST /issues/{issue}/triage":          pathRule("issue", "issue", "4", "duplicateOf").enforced(),
	"PUT /issues/{issue}/triage/snooze":    pathRule("issue", "issue", "4").enforced(),
	"DELETE /issues/{issue}/triage/snooze": pathRule("issue", "issue", "4").enforced(),
	// The counts name only visible teams (the team predicate in the SQL).
	"GET /triage/counts": listRule("issue", "4").enforced(),

	// Snapshots that name a hidden issue, project, milestone or cycle are
	// null for a restricted viewer (#43).
	"GET /issues/{issue}/activity": pathRule("issue", "issue", "4").enforced(),
	// LAUN-262: the description history follows its issue (a hidden issue is 404).
	"GET /issues/{issue}/description-versions":                    pathRule("issue", "issue", "4").enforced(),
	"GET /issues/{issue}/description-versions/{version}":          pathRule("issue", "issue", "4").enforced(),
	"DELETE /issues/{issue}/description-versions":                 adminRule(),
	"POST /description-history/purge":                             adminRule(),
	"POST /issues/{issue}/description-versions/{version}/restore": pathRule("issue", "issue", "5").enforced(),
	"GET /issues/{issue}/comments":                                pathRule("issue", "issue", "4").enforced(),
	"POST /issues/{issue}/comments":                               pathRule("issue", "issue", "4", "parentId").enforced(),
	// A comment on an issue or on a document (GetCommentForUpdate judges
	// either); the samples hold one of each.
	"PATCH /comments/{comment}":            pathRule("comment", "comment", "4").enforced(),
	"POST /comments/{comment}/reactions":   pathRule("comment", "comment", "4").enforced(),
	"DELETE /comments/{comment}/reactions": pathRule("comment", "comment", "4").enforced(),
	"POST /issues/{issue}/reactions":       pathRule("issue", "issue", "4").enforced(),
	"DELETE /issues/{issue}/reactions":     pathRule("issue", "issue", "4").enforced(),
	// LAUN-314: the hints follow the issue (hidden is 404); every source row is scoped to the caller (T118 #6).
	"GET /issues/{issue}/suggestions":          pathRule("issue", "issue", "4").enforced(),
	"POST /issues/{issue}/suggestions/accept":  pathRule("issue", "issue", "4").enforced(),
	"POST /issues/{issue}/suggestions/dismiss": pathRule("issue", "issue", "4").enforced(),
	"DELETE /comments/{comment}":               pathRule("comment", "comment", "4").enforced(),
	"POST /comments/{comment}/resolve":         pathRule("comment", "comment", "4").enforced(),
	"POST /comments/{comment}/unresolve":       pathRule("comment", "comment", "4").enforced(),
	"POST /comments/{comment}/issues":          pathRule("comment", "comment", "4").enforced(), // LAUN-261

	"POST /attachments/prepare": noneRule("no issue yet: the upload key is bound to an issue at attach time"),
	// The issue is resolved under the caller's teams first (a hidden issue is
	// 404, T20); the link must belong to that issue (else 404). LAUN-333.
	"GET /issues/{issue}/change-requests/{link}/diff": pathRule("issue", "issue", "4").enforced(),
	"GET /issues/{issue}/attachments":                 pathRule("issue", "issue", "4").enforced(),
	"POST /issues/{issue}/attachments":                pathRule("issue", "issue", "4").enforced(),
	"GET /attachments/{attachment}":                   pathRule("attachment", "attachment", "4").enforced(),
	"DELETE /attachments/{attachment}":                pathRule("attachment", "attachment", "4").enforced(),
	// The scoped lookup runs before the presign: no URL is signed for a
	// hidden attachment.
	"GET /attachments/{attachment}/download": pathRule("attachment", "attachment", "4").enforced(),

	// Edges to a hidden issue are left out, and cannot be made or removed (#41).
	"GET /issues/{issue}/relations":  pathRule("issue", "issue", "4").enforced(),
	"POST /issues/{issue}/relations": pathRule("issue", "issue", "4", "issue").enforced(),
	// Ref relation: an edge of a visible issue whose other side is hidden.
	"DELETE /issues/{issue}/relations/{relation}": pathRule("issue", "issue", "4", "relation").enforced(),

	"GET /users": noneRule("the member roster (#7)"),
	// The team access setter (#48, ticket 9): org admins only.
	"PUT /users/{user}/team-access": adminRule(),
	// Remove a member (T54): org admins only.
	"DELETE /users/{user}": adminRule(),
	// Change a member's role (T54 #12): org admins only.
	"PUT /users/{user}/role": adminRule(),
	// Leave the org (T88): the caller's own membership, no team row.
	"POST /leave": noneRule("the caller's own membership (decisions-T88); no team row"),

	"GET /me/notification-settings":                   ownRule("the caller's settings; lists visible teams only (#64)", "7").enforced(),
	"PUT /me/notification-settings":                   ownRule("the caller's global setting, no team", "7").enforced(),
	"PUT /me/notification-settings/teams/{team}":      pathRule("team", "team", "7").enforced(),
	"PUT /me/teams/{team}/follow":                     pathRule("team", "team", "7").enforced(),
	"DELETE /me/teams/{team}/follow":                  pathRule("team", "team", "7").enforced(),
	"GET /pulse":                                      listRule("project update", "LAUN-296").enforced(),
	"GET /me/pulse":                                   ownRule("the caller's own settings; the unseen count only counts updates of projects the caller sees (T20 #36)", "LAUN-296").enforced(),
	"PUT /me/pulse":                                   ownRule("the caller's own settings row (no team data)", "LAUN-296").enforced(),
	"POST /me/pulse/seen":                             noneRule("the caller's own seen mark: one timestamp, no team data"),
	"PUT /pulse/default":                              adminRule(),
	"GET /me/search-recents":                          ownRule("the caller's recent searches; recent issues pass the team scope in the query (T123)", "LAUN-371").enforced(),
	"POST /me/search-recents":                         bodyRule("issue", "issueId", "LAUN-371").enforced(),
	"DELETE /me/search-recents":                       noneRule("deletes the caller's own recents (decisions-T123); no team row"),
	"GET /me/drafts":                                  ownRule("the caller's own drafts; one whose team is hidden is left out by the query (decisions-T62)", "8").enforced(),
	"PUT /me/drafts/{draft}":                          bodyRule("team", "team", "8").enforced(),
	"DELETE /me/drafts/{draft}":                       noneRule("the caller's own draft by id; deleting it reads no team row (decisions-T62)"),
	"GET /me/comment-drafts":                          ownRule("the caller's own comment drafts; one whose issue is hidden is left out by the query (decisions-T113)", "LAUN-351").enforced(),
	"PUT /me/comment-drafts/{issue}":                  pathRule("issue", "issue", "LAUN-351").enforced(),
	"DELETE /me/comment-drafts/{issue}":               pathRule("issue", "issue", "LAUN-351").enforced(),
	"GET /me/project-follows":                         ownRule("the caller's own follows; a hidden project is not listed (T20 #36)", "LAUN-277").enforced(),
	"PUT /me/projects/{project}/follow":               pathRule("project", "project", "LAUN-277").enforced(),
	"DELETE /me/projects/{project}/follow":            pathRule("project", "project", "LAUN-277").enforced(),
	"GET /me/views":                                   ownRule("the caller's remembered views; no team row", "8").enforced(),
	"PUT /me/views/{place}":                           ownRule("the caller's remembered views; no team row", "8").enforced(),
	"GET /views":                                      ownRule("saved views hold no issue; the web re-runs the filters as the viewer (T58)", "LAUN-253").enforced(),
	"POST /views":                                     ownRule("saved views hold no issue; the web re-runs the filters as the viewer (T58)", "LAUN-253").enforced(),
	"GET /views/{view}":                               ownRule("saved views hold no issue; the web re-runs the filters as the viewer (T58)", "LAUN-253").enforced(),
	"PATCH /views/{view}":                             ownRule("saved views hold no issue; the web re-runs the filters as the viewer (T58)", "LAUN-253").enforced(),
	"DELETE /views/{view}":                            ownRule("saved views hold no issue; the web re-runs the filters as the viewer (T58)", "LAUN-253").enforced(),
	"GET /dashboards":                                 ownRule("dashboards hold queries, never an issue or a result; the web runs each widget as the viewer, and a team dashboard of a hidden team is no row (T120)", "LAUN-305").enforced(),
	"POST /dashboards":                                ownRule("dashboards hold queries, never an issue or a result; the web runs each widget as the viewer, and a team dashboard of a hidden team is no row (T120)", "LAUN-305").enforced(),
	"GET /dashboards/{dashboard}":                     ownRule("dashboards hold queries, never an issue or a result; the web runs each widget as the viewer, and a team dashboard of a hidden team is no row (T120)", "LAUN-305").enforced(),
	"PATCH /dashboards/{dashboard}":                   ownRule("dashboards hold queries, never an issue or a result; the web runs each widget as the viewer, and a team dashboard of a hidden team is no row (T120)", "LAUN-305").enforced(),
	"DELETE /dashboards/{dashboard}":                  ownRule("dashboards hold queries, never an issue or a result; the web runs each widget as the viewer, and a team dashboard of a hidden team is no row (T120)", "LAUN-305").enforced(),
	"POST /dashboards/{dashboard}/widgets":            ownRule("dashboards hold queries, never an issue or a result; the web runs each widget as the viewer, and a team dashboard of a hidden team is no row (T120)", "LAUN-305").enforced(),
	"PATCH /dashboards/{dashboard}/widgets/{widget}":  ownRule("dashboards hold queries, never an issue or a result; the web runs each widget as the viewer, and a team dashboard of a hidden team is no row (T120)", "LAUN-305").enforced(),
	"DELETE /dashboards/{dashboard}/widgets/{widget}": ownRule("dashboards hold queries, never an issue or a result; the web runs each widget as the viewer, and a team dashboard of a hidden team is no row (T120)", "LAUN-305").enforced(),
	// LAUN-309 (decisions-T57): the Reviews page. The rows are change requests of
	// visible teams only, and ?team= is a filter: a hidden team is the 404 of an
	// unknown one.
	"GET /me/reviews":                           listRule("change request", "8", "team").enforced(),
	"GET /me/git-accounts":                      ownRule("the caller's git handles (decisions-T34)", "8").enforced(),
	"PUT /me/git-accounts/{integration}":        noneRule("the caller's own git handle on one integration (decisions-T34); no team row"),
	"DELETE /me/git-accounts/{integration}":     noneRule("the caller's own git handle on one integration (decisions-T34); no team row"),
	"GET /me/push-devices":                      noneRule("the caller's own devices (decisions-T35); no team row"),
	"PUT /me/push-devices/{device}":             noneRule("the caller's own device row (decisions-T35); no team row"),
	"DELETE /me/push-devices/{device}":          noneRule("the caller's own device row (decisions-T35); no team row"),
	"GET /me/calendar-feed":                     noneRule("the caller's own feed state (decisions-T77); no team row"),
	"PUT /me/calendar-feed":                     noneRule("the caller's own feed token (decisions-T77); no team row"),
	"DELETE /me/calendar-feed":                  noneRule("the caller's own feed token (decisions-T77); no team row"),
	"GET /cycles.ics":                           listRule("cycle calendar (.ics download)", "269").enforced(),
	"GET /me/favorites":                         ownRule("the caller's favourites; a hidden project or team is left out (decisions-T53)", "8").enforced(),
	"POST /me/favorites":                        bodyRule("favorite target", "targetId", "8").enforced(),
	"PUT /me/favorites/order":                   noneRule("the caller's own favourite ids; the answer is the filtered list (decisions-T53)"),
	"DELETE /me/favorites/{favorite}":           noneRule("the caller's own favourite row (decisions-T53); no team row read"),
	"GET /me/webhooks":                          noneRule("the caller's own webhooks (decisions-T40); no team row"),
	"POST /me/webhooks":                         noneRule("the caller's own webhook row (decisions-T40); no team row"),
	"PATCH /me/webhooks/{webhook}":              noneRule("the caller's own webhook row (decisions-T40); no team row"),
	"DELETE /me/webhooks/{webhook}":             noneRule("the caller's own webhook row (decisions-T40); no team row"),
	"POST /me/webhooks/{webhook}/test":          noneRule("the caller's own webhook; a fixed test sentence, no team row (decisions-T40)"),
	"GET /audit-log":                            adminRule(),
	"GET /audit-log/export":                     adminRule(),
	"GET /audit-log/settings":                   adminRule(),
	"PUT /audit-log/settings":                   adminRule(),
	"GET /git-identities":                       adminRule(),
	"DELETE /git-identities/{identity}":         adminRule(),
	"GET /issues/{issue}/subscription":          pathRule("issue", "issue", "7").enforced(),
	"PUT /issues/{issue}/subscription":          pathRule("issue", "issue", "7").enforced(),
	"DELETE /issues/{issue}/subscription":       pathRule("issue", "issue", "7").enforced(),
	"GET /documents/{document}/subscription":    pathRule("document", "document", "7").enforced(),
	"PUT /documents/{document}/subscription":    pathRule("document", "document", "7").enforced(),
	"DELETE /documents/{document}/subscription": pathRule("document", "document", "7").enforced(),
	"GET /notifications":                        ownRule("the caller's inbox; the issue join is filtered (#62)", "7").enforced(),
	"GET /notifications/unread-count":           ownRule("the caller's inbox; the issue join is filtered (#62)", "7").enforced(),
	"GET /notifications/stream":                 ownRule("the caller's inbox; the issue join is filtered (#62)", "7").enforced(),
	"POST /notifications/read-all":              ownRule("the caller's inbox; the issue join is filtered (#62)", "7").enforced(),
	"PATCH /notifications/{id}":                 ownRule("the caller's inbox; the issue join is filtered (#62)", "7").enforced(),
	"POST /notifications/delete-read":           ownRule("the caller's inbox; the issue, project and document joins are filtered (#62)", "7").enforced(),
	// LAUN-293 (decisions-T86): reminders are the caller's own rows; a hidden item is 404.
	"GET /reminders":                     ownRule("the caller's reminders; each target join is filtered (#62)", "7").enforced(),
	"DELETE /reminders/{reminder}":       noneRule("the caller's own reminder row by id (decisions-T86); no team row"),
	"PUT /issues/{issue}/reminder":       pathRule("issue", "issue", "7").enforced(),
	"PUT /projects/{project}/reminder":   pathRule("project", "project", "7").enforced(),
	"PUT /documents/{document}/reminder": pathRule("document", "document", "7").enforced(),
	"POST /agents":                       adminRule(),
	"DELETE /agents/{user}":              adminRule(),
	"PATCH /agents/{user}":               adminRule(),

	"GET /signups":                   adminRule(),
	"DELETE /signups/unconfirmed":    adminRule(),
	"POST /signups/{signup}/approve": adminRule(),
	"POST /signups/{signup}/reject":  adminRule(),
	"GET /invites":                   adminRule(),
	"POST /invites":                  adminRule(),
	"DELETE /invites/{invite}":       adminRule(),

	// Token routes are admin only, so a team-limited token (T67), which acts as a
	// member and has no admin scope, gets 403 on all three. Their body names
	// teams (POST teams), resolved with the caller's own access: a hidden
	// team is "unknown team", 400 (TestTokenTeams_API).
	"GET /tokens":            adminRule(),
	"POST /tokens":           adminRule(),
	"DELETE /tokens/{token}": adminRule(),

	"GET /integrations":                                          adminRule(),
	"POST /integrations":                                         adminRule(),
	"GET /integrations/{integration}":                            adminRule(),
	"POST /integrations/{integration}/check":                     adminRule(),
	"GET /integrations/{integration}/deliveries":                 adminRule(),
	"PATCH /integrations/{integration}":                          adminRule(),
	"DELETE /integrations/{integration}":                         adminRule(),
	"POST /integrations/{integration}/rotate-secret":             adminRule(),
	"DELETE /integrations/{integration}/rotate-secret":           adminRule(),
	"POST /integrations/{integration}/rotate-secret/commit":      adminRule(),
	"GET /integrations/{integration}/available-repos":            adminRule(),
	"GET /integrations/{integration}/repos":                      adminRule(),
	"POST /integrations/{integration}/repos":                     adminRule(),
	"PATCH /integrations/{integration}/repos/{repo}":             adminRule(),
	"DELETE /integrations/{integration}/repos/{repo}":            adminRule(),
	"POST /integrations/{integration}/repos/{repo}/hook/refresh": adminRule(),
	"POST /integrations/{integration}/repos/{repo}/backfill":     adminRule(),

	"POST /import/file":                       adminRule(),
	"POST /import/sessions":                   adminRule(),
	"GET /import/sessions/current":            adminRule(),
	"POST /import/sessions/{session}/export":  adminRule(),
	"GET /import/sessions/{session}/users":    adminRule(),
	"PUT /import/sessions/{session}/usermap":  adminRule(),
	"POST /import/sessions/{session}/dry-run": adminRule(),
	"POST /import/sessions/{session}/run":     adminRule(),
	"POST /import/sessions/{session}/verify":  adminRule(),
	"DELETE /import/sessions/{session}":       adminRule(),
	"GET /import/jobs/{job}":                  adminRule(),
	"POST /import/jobs/{job}/cancel":          adminRule(),

	"GET /events":        feedRule("6a").enforced(),
	"GET /events/stream": feedRule("6a").enforced(),
}

// outsideRules: every route that is not under the RequireOrgMember group (#17,
// "Routes outside /orgs/{org}"). Only the three unauthenticated webhooks may sit
// under /orgs/{org} here (ruleProblems checks it). They have flags and tickets
// too, so the guard of #19 waits for them.
var outsideRules = map[string]teamRule{
	"GET /healthz":                                           noneRule("health check"),
	"GET /api/v1/openapi.yaml":                               noneRule("the published spec"),
	"POST /api/v1/auth/otp":                                  noneRule("login, before any org"),
	"POST /api/v1/auth/otp/verify":                           noneRule("login, before any org"),
	"POST /api/v1/platform/move/export":                      noneRule("install-level, no tenant row"),
	"GET /api/v1/platform/move/export/{ticket}":              noneRule("install-level, no tenant row"),
	"POST /api/v1/setup/restore":                             noneRule("first-run restore: the bundle brings its own orgs"),
	"GET /api/v1/setup":                                      noneRule("first-run setup"),
	"POST /api/v1/setup":                                     noneRule("first-run setup: the first admin sees every team"),
	"POST /api/v1/signups":                                   noneRule("a sign-up request names no team"),
	"POST /api/v1/signups/confirm":                           noneRule("a sign-up request names no team"),
	"POST /api/v1/email-change/old-address":                  noneRule("the old-address link of an email change names no team (decisions-T88)"),
	"GET /api/v1/me/email-change":                            noneRule("the caller's own pending email change"),
	"POST /api/v1/me/email-change":                           noneRule("the caller's own pending email change"),
	"POST /api/v1/me/email-change/confirm":                   noneRule("the caller's own pending email change"),
	"POST /api/v1/me/email-change/resend":                    noneRule("the caller's own pending email change"),
	"DELETE /api/v1/me/email-change":                         noneRule("the caller's own pending email change"),
	"POST /api/v1/invites/accept":                            noneRule("creates the membership with the invite's access (#27)"),
	"POST /api/v1/notifications/unsubscribe/{token}":         noneRule("one-click unsubscribe: the token names one user's mail settings"),
	"HEAD /api/v1/calendar/{file}":                           noneRule("cycle calendar feed, HEAD: the same token check, no body (decisions-T77)"),
	"GET /api/v1/calendar/{file}":                            noneRule("cycle calendar feed: the token names one member; the cycles are read with that member's team access at each fetch (decisions-T77)"),
	"POST /api/v1/orgs/{org}/integrations/gitlab/webhook":    webhookRule(),
	"POST /api/v1/orgs/{org}/integrations/github/webhook":    webhookRule(),
	"POST /api/v1/orgs/{org}/integrations/bitbucket/webhook": webhookRule(),
	"POST /api/v1/hooks/{hook}":                              noneRule("public inbound webhook: the hook id names ONE team; the answer is a status and the new issue's identifier"),
	"POST /api/v1/auth/logout":                               noneRule("the caller's own session"),
	"GET /api/v1/auth/session":                               noneRule("the caller's own session"),
	"GET /api/v1/me":                                         noneRule("the caller's own user"),
	// Each org carries its default team's key (ListOrgsForUser): a hidden
	// default team is not named (#9); the key is null. Ticket 3.
	"GET /api/v1/orgs":                                              ownRule("the caller's orgs; each has its default team key", "3").enforced(),
	"GET /api/v1/me/sessions":                                       noneRule("the caller's own sessions"),
	"POST /api/v1/me/sessions/revoke-others":                        noneRule("the caller's own sessions"),
	"DELETE /api/v1/me/sessions/{id}":                               noneRule("the caller's own sessions"),
	"GET /api/v1/me/preferences":                                    noneRule("the caller's own display preferences (no org row)"),
	"PUT /api/v1/me/preferences":                                    noneRule("the caller's own display preferences (no org row)"),
	"GET /api/v1/platform/settings":                                 noneRule("install-level, no tenant row"),
	"PUT /api/v1/platform/settings":                                 noneRule("install-level, no tenant row"),
	"POST /api/v1/platform/mail/test":                               noneRule("install-level, no tenant row"),
	"GET /api/v1/platform/audit-log":                                noneRule("install-level, no tenant row"),
	"GET /api/v1/platform/admins":                                   noneRule("install-level, no tenant row"),
	"POST /api/v1/platform/admins":                                  noneRule("install-level, no tenant row"),
	"DELETE /api/v1/platform/admins/{user}":                         noneRule("install-level, no tenant row"),
	"GET /api/v1/platform/backups/settings":                         noneRule("install-level, no tenant row"),
	"PUT /api/v1/platform/backups/settings":                         noneRule("install-level, no tenant row"),
	"GET /api/v1/platform/backups/status":                           noneRule("install-level, no tenant row"),
	"GET /api/v1/platform/backups/recipients":                       noneRule("install-level, no tenant row"),
	"POST /api/v1/platform/backups/recipients":                      noneRule("install-level, no tenant row"),
	"DELETE /api/v1/platform/backups/recipients/{fingerprint}":      noneRule("install-level, no tenant row"),
	"POST /api/v1/platform/backups/recipients/{fingerprint}/cancel": noneRule("install-level, no tenant row"),
	"GET /api/v1/platform/backups/destinations":                     noneRule("install-level, no tenant row"),
	"POST /api/v1/platform/backups/destinations":                    noneRule("install-level, no tenant row"),
	"POST /api/v1/platform/backups/destinations/probe":              noneRule("install-level, no tenant row"),
	"POST /api/v1/platform/backups/destinations/test":               noneRule("install-level, no tenant row"),
	"GET /api/v1/platform/backups/destinations/{id}":                noneRule("install-level, no tenant row"),
	"PATCH /api/v1/platform/backups/destinations/{id}":              noneRule("install-level, no tenant row"),
	"DELETE /api/v1/platform/backups/destinations/{id}":             noneRule("install-level, no tenant row"),
	"POST /api/v1/platform/backups/destinations/{id}/probe":         noneRule("install-level, no tenant row"),
	"POST /api/v1/platform/backups/destinations/{id}/test":          noneRule("install-level, no tenant row"),
	"POST /api/v1/platform/backups/destinations/{id}/exchange":      noneRule("install-level, no tenant row"),
	"POST /api/v1/platform/backups/destinations/{id}/run":           noneRule("install-level, no tenant row"),
	"GET /api/v1/platform/backups/runs":                             noneRule("install-level, no tenant row"),
	"GET /api/v1/platform/backups/runs/{id}":                        noneRule("install-level, no tenant row"),
	"GET /api/v1/platform/backups/changes":                          noneRule("install-level, no tenant row"),
}
