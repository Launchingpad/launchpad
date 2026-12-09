package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"devops/internal/audit"
	"devops/internal/auth"
	"devops/internal/httpx"
	"devops/internal/tracker"
)

func (s *Server) getMe(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	httpx.WriteJSON(w, http.StatusOK, tracker.MeFrom(p))
}

func (s *Server) listOrgs(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	orgs, err := s.svc.ListOrgs(r.Context(), p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page[tracker.Org]{Items: orgs})
}

func (s *Server) getOrg(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	out, err := s.svc.GetOrg(r.Context(), o)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// --- teams and states ------------------------------------------------------

func (s *Server) listTeams(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	teams, err := s.svc.ListTeams(r.Context(), o)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page[tracker.Team]{Items: teams})
}

func (s *Server) createTeam(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.TeamInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	t, err := s.svc.CreateTeam(r.Context(), o, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, t)
}

func (s *Server) getTeam(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	t, err := s.svc.GetTeam(r.Context(), o, chi.URLParam(r, "team"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, t)
}

func (s *Server) listStates(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	states, err := s.svc.ListStates(r.Context(), o, chi.URLParam(r, "team"), r.URL.Query().Get("includeArchived") == "true")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page[tracker.WorkflowState]{Items: states})
}

// --- labels ----------------------------------------------------------------

func (s *Server) listLabels(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	labels, err := s.svc.ListLabels(r.Context(), o, r.URL.Query().Get("team"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page[tracker.Label]{Items: labels})
}

func (s *Server) createLabel(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.LabelInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	l, err := s.svc.CreateLabel(r.Context(), o, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, l)
}

func (s *Server) updateLabel(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "label")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.UpdateLabelInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	l, err := s.svc.UpdateLabel(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, l)
}

func (s *Server) deleteLabel(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "label")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteLabel(r.Context(), o, p, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- issues ----------------------------------------------------------------

func (s *Server) listIssues(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	f, err := tracker.ParseListFilter(r.URL.Query(), timeNow())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.svc.ListIssues(r.Context(), o, p, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

// searchIssues is POST /issues/search (LAUN-288): the issue list with the typed
// filter in the body, for a filter too long for a URL. It reads and changes nothing.
func (s *Server) searchIssues(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in struct {
		Filter          json.RawMessage `json:"filter"`
		OrderBy         string          `json:"orderBy"`
		IncludeArchived bool            `json:"includeArchived"`
		Archived        bool            `json:"archived"`
		Full            bool            `json:"full"`
		Limit           int             `json:"limit"`
		Cursor          string          `json:"cursor"`
	}
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	q := url.Values{}
	if len(in.Filter) > 0 && string(in.Filter) != "null" {
		q.Set("filter", string(in.Filter))
	}
	if in.OrderBy != "" {
		q.Set("orderBy", in.OrderBy)
	}
	for k, v := range map[string]bool{"includeArchived": in.IncludeArchived, "archived": in.Archived, "full": in.Full} {
		if v {
			q.Set(k, "true")
		}
	}
	if in.Limit != 0 {
		q.Set("limit", strconv.Itoa(in.Limit))
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	f, err := tracker.ParseListFilter(q, timeNow())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.svc.ListIssues(r.Context(), o, p, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

// getInsights is the aggregate of LAUN-304 (decisions-T101).
func (s *Server) getInsights(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	vals := r.URL.Query()
	// format=csv (LAUN-426) is the same numbers as a table; it is not a filter, so it is taken out first.
	format := vals.Get("format")
	vals.Del("format")
	if format == "csv" {
		vals.Del("points") // the table holds no points: not computed, not validated
	}
	if format != "" && format != "json" && format != "csv" {
		s.fail(w, r, httpx.Invalid("format must be one of json, csv"))
		return
	}
	q, err := tracker.ParseInsightsQuery(vals, timeNow())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	release, ok := s.insights.acquire(p.UserID)
	if !ok {
		e := httpx.Errorf(http.StatusServiceUnavailable, httpx.CodeOverloaded, "too many insights are running; retry shortly")
		e.RetryAfter = 5
		s.fail(w, r, e)
		return
	}
	defer release()
	out, err := s.svc.Insights(r.Context(), o, p, q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if format == "csv" {
		writeInsightsCSV(w, out)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) createIssue(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.CreateIssueInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	is, err := s.svc.CreateIssue(r.Context(), o, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, is)
}

// bulkCreateIssues: POST /issues/bulk-create. 201 with the new issues, or nothing (decisions-T72).
func (s *Server) bulkCreateIssues(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.BulkCreateInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.svc.BulkCreateIssues(r.Context(), o, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (s *Server) getIssue(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	inc, err := tracker.ParseIncludes(r.URL.Query().Get("include"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	is, err := s.svc.GetIssue(r.Context(), o, p, chi.URLParam(r, "issue"), inc)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, is)
}

func (s *Server) updateIssue(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.UpdateIssueInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	is, err := s.svc.UpdateIssue(r.Context(), o, p, chi.URLParam(r, "issue"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, is)
}

// batchUpdateIssues: POST /issues/bulk-update. 200 with one result per issue.
func (s *Server) batchUpdateIssues(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.BatchUpdateInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.svc.BatchUpdateIssues(r.Context(), o, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

// moveIssue: POST /issues/{issue}/move. 200 with the issue and what the move
// dropped (LAUN-256, decisions-T93).
func (s *Server) moveIssue(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.MoveIssueInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.svc.MoveIssue(r.Context(), o, p, chi.URLParam(r, "issue"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

// bulkMoveIssues: POST /issues/bulk-move. 200 with one result per issue.
func (s *Server) bulkMoveIssues(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.BulkMoveInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.svc.BulkMoveIssues(r.Context(), o, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (s *Server) deleteIssue(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	if err := s.svc.DeleteIssue(r.Context(), o, p, chi.URLParam(r, "issue")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// archiveIssue is POST /issues/{issue}/archive and /unarchive (LAUN-257).
func (s *Server) archiveIssue(archive bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		o, p := ctxOrgPrincipal(r)
		is, err := s.svc.SetIssueArchived(r.Context(), o, p, chi.URLParam(r, "issue"), archive)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, is)
	}
}

// --- comments --------------------------------------------------------------

func (s *Server) listComments(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	cs, err := s.svc.ListComments(r.Context(), o, chi.URLParam(r, "issue"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page[tracker.Comment]{Items: cs})
}

func (s *Server) listActivity(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	lq, err := tracker.ParseActivityQuery(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.svc.ListActivity(r.Context(), o, chi.URLParam(r, "issue"), lq)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

func (s *Server) createComment(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.CommentInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	c, err := s.svc.CreateComment(r.Context(), o, p, chi.URLParam(r, "issue"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, c)
}

func pathUUID(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		return uuid.Nil, httpx.NotFound(name)
	}
	return id, nil
}

func (s *Server) updateComment(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "comment")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.CommentInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	c, err := s.svc.UpdateComment(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

func (s *Server) deleteComment(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "comment")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteComment(r.Context(), o, p, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- relations -------------------------------------------------------------

func (s *Server) listRelations(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	rel, err := s.svc.ListRelations(r.Context(), o, chi.URLParam(r, "issue"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, rel)
}

func (s *Server) createRelation(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.RelationInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	rel, err := s.svc.CreateRelation(r.Context(), o, p, chi.URLParam(r, "issue"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, rel)
}

func (s *Server) deleteRelation(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "relation")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteRelation(r.Context(), o, p, chi.URLParam(r, "issue"), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- users and tokens ------------------------------------------------------

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	ms, err := s.svc.ListMembers(r.Context(), o, p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page[tracker.Member]{Items: ms})
}

// setTeamAccess: PUT /orgs/{org}/users/{user}/team-access (admin scope,
// decisions-T20 #48). ?dryRun=true answers what would change and writes
// nothing. A change that is written logs one audit line: ids and counts, no
// IP and no User-Agent.
func (s *Server) setTeamAccess(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var dryRun bool
	switch v := r.URL.Query().Get("dryRun"); v {
	case "", "false":
	case "true":
		dryRun = true
	default:
		s.fail(w, r, httpx.Invalid("dryRun must be true or false"))
		return
	}
	err := requireJSON(r)
	var in tracker.TeamAccessInput
	if err == nil {
		err = httpx.DecodeJSON(w, r, &in)
	}
	var res tracker.TeamAccessResult
	if err == nil {
		res, err = s.svc.SetTeamAccess(r.Context(), o, p, chi.URLParam(r, "user"), in, dryRun)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if res.Changed && !res.DryRun {
		s.log.InfoContext(r.Context(), "audit: team access changed", "org", o.Slug, "actor", p.Username, "via", p.TokenKind,
			"user_id", res.UserID, "team_access", res.TeamAccess, "teams", len(res.TeamIDs),
			"added", len(res.AddedTeamIDs), "lost", len(res.LostTeamIDs), "unassigned", res.Unassigned)
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	ts, err := s.svc.ListTokens(r.Context(), o)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page[tracker.Token]{Items: ts})
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.TokenInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	// Only a web session is rate limited; a bearer token is not (T11 #6).
	if auth.IsLoginKind(p.TokenKind) {
		if err := s.checkSessionMint(w, p.UserID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	t, err := s.svc.CreateToken(r.Context(), o, p, in)
	if err != nil {
		if auth.IsLoginKind(p.TokenKind) {
			s.mintLimit.refund(p.UserID)
		}
		s.fail(w, r, err)
		return
	}
	// The audit line (decisions-T11 #7): who, what, never the secret.
	s.log.InfoContext(r.Context(), "audit: token created", "org", o.Slug, "actor", p.Username, "via", p.TokenKind,
		"token_id", t.Token.ID, "owner", t.Token.User.Username, "name", t.Token.Name, "scopes", t.Token.Scopes, "expires_at", t.Token.ExpiresAt, "teams", t.Token.Teams)
	httpx.WriteJSON(w, http.StatusCreated, t)
}

// createAgent: POST /orgs/{org}/agents (admin scope). 201 with the new
// member; 409 conflict when the username is taken.
func (s *Server) createAgent(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	err := requireJSON(r)
	var in tracker.AgentInput
	if err == nil {
		err = httpx.DecodeJSON(w, r, &in)
	}
	var m tracker.Member
	if err == nil {
		m, err = s.svc.CreateAgentAudited(r.Context(), o, in, &audit.Entry{ActorID: &p.UserID, Via: viaOf(p)})
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, m)
}

// deleteAgent: DELETE /orgs/{org}/agents/{user} (admin scope, decisions-T47).
// 204; 404 for a human, an unknown user or another org's user. A repeat is a
// 404 (no Idempotency-Key).
func (s *Server) deleteAgent(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	d, err := s.svc.DeleteAgent(r.Context(), o, p.UserID, viaOf(p), chi.URLParam(r, "user"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.log.InfoContext(r.Context(), "audit: agent deleted", "org", o.Slug, "actor", p.Username, "via", p.TokenKind,
		"user_id", d.ID, "username", d.Username)
	w.WriteHeader(http.StatusNoContent)
}

// patchAgent: PATCH /orgs/{org}/agents/{user} (admin scope, decisions-T47 #11).
// 200 with the Member; 404 for a human, an unknown user or another org's user.
func (s *Server) patchAgent(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	err := requireJSON(r)
	var in tracker.AgentPatch
	if err == nil {
		err = httpx.DecodeJSON(w, r, &in)
	}
	var m tracker.Member
	var changed bool
	if err == nil {
		m, changed, err = s.svc.UpdateAgent(r.Context(), o, p.UserID, viaOf(p), chi.URLParam(r, "user"), in)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if changed {
		s.log.InfoContext(r.Context(), "audit: agent updated", "org", o.Slug, "actor", p.Username, "via", p.TokenKind,
			"user_id", m.ID, "username", m.Username, "deactivated", m.DeactivatedAt != nil)
	}
	httpx.WriteJSON(w, http.StatusOK, m)
}

// removeMember: DELETE /orgs/{org}/users/{user} (admin scope, decisions-T54).
// 204; 404 for an agent, an unknown user or another org's user; 409 for the
// caller, a platform admin or the last admin. A repeat is a 404.
func (s *Server) removeMember(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	d, err := s.svc.RemoveMember(r.Context(), o, p.UserID, audit.ViaFromKind(p.TokenKind), chi.URLParam(r, "user"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.log.InfoContext(r.Context(), "audit: member removed", "org", o.Slug, "actor", p.Username, "via", p.TokenKind,
		"user_id", d.ID, "username", d.Username, "account_deleted", d.AccountGone)
	w.WriteHeader(http.StatusNoContent)
}

// setMemberRole: PUT /orgs/{org}/users/{user}/role (admin scope,
// decisions-T54 #12). 200 with the member id, username, role and whether it
// changed; 404 for an agent, an unknown user and another org's user; 409 for
// a platform admin and the org's last admin; 400 for an unknown role.
func (s *Server) setMemberRole(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	err := requireJSON(r)
	var in tracker.MemberRoleInput
	if err == nil {
		err = httpx.DecodeJSON(w, r, &in)
	}
	var res tracker.MemberRoleResult
	if err == nil {
		res, err = s.svc.SetMemberRole(r.Context(), o, p.UserID, audit.ViaFromKind(p.TokenKind), chi.URLParam(r, "user"), in)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if res.Changed {
		s.log.InfoContext(r.Context(), "audit: member role changed", "org", o.Slug, "actor", p.Username, "via", p.TokenKind,
			"user_id", res.UserID, "role", res.Role)
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (s *Server) revokeToken(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "token")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rt, err := s.svc.RevokeToken(r.Context(), o, p, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Only the call that revoked it is logged, not a repeat.
	if rt.Newly {
		s.log.InfoContext(r.Context(), "audit: token revoked", "org", o.Slug, "actor", p.Username, "via", p.TokenKind,
			"token_id", rt.ID, "owner", rt.Owner, "name", rt.Name, "scopes", rt.Scopes, "expires_at", rt.ExpiresAt)
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- workflow state admin (LAUN-408, decisions-T134) -----------------------

func (s *Server) createState(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.WorkflowStateInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	st, err := s.svc.CreateWorkflowState(r.Context(), o, p, chi.URLParam(r, "team"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, st)
}

func (s *Server) updateState(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "state")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.UpdateWorkflowStateInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	st, err := s.svc.UpdateWorkflowState(r.Context(), o, p, chi.URLParam(r, "team"), id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (s *Server) deleteState(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "state")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteWorkflowState(r.Context(), o, p, chi.URLParam(r, "team"), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) reorderStates(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.ReorderWorkflowStatesInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	items, err := s.svc.ReorderWorkflowStates(r.Context(), o, p, chi.URLParam(r, "team"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page[tracker.WorkflowState]{Items: items})
}
