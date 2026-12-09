package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// refuseRecurringAgents: agents get no recurring issue route (decisions-T103
// #4): a schedule runs with no one watching and its token would have to
// outlive the schedule.
var refuseRecurringAgents = refuseAgentsWith("recurring issues are not available to agent users")

// Recurring issues (LAUN-263, decisions-T103): a team's schedules. Members
// read and write; a hidden team is 404.
func (s *Server) listRecurringIssues(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	out, err := s.svc.ListRecurringIssues(r.Context(), o, chi.URLParam(r, "team"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) createRecurringIssue(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.CreateRecurringIssueInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.svc.CreateRecurringIssue(r.Context(), o, p, chi.URLParam(r, "team"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, out)
}

func (s *Server) updateRecurringIssue(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.UpdateRecurringIssueInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.svc.UpdateRecurringIssue(r.Context(), o, p, chi.URLParam(r, "team"), chi.URLParam(r, "recurring"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) deleteRecurringIssue(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	if err := s.svc.DeleteRecurringIssue(r.Context(), o, p, chi.URLParam(r, "team"), chi.URLParam(r, "recurring")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
