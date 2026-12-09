package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// The Triage inbox (LAUN-281, decisions-T94-triage-inbox.md). The decision
// route is for any caller with write scope; the snooze routes are a member's
// private rows (agents refused, no event).
var refuseAgentsTriageSnooze = refuseAgentsWith("triage snoozes are not available to agent users")

// triageIssue is POST /issues/{issue}/triage.
func (s *Server) triageIssue(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.TriageInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	is, err := s.svc.TriageIssue(r.Context(), o, p, chi.URLParam(r, "issue"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, is)
}

// putTriageSnooze is PUT /issues/{issue}/triage/snooze.
func (s *Server) putTriageSnooze(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.TriageSnoozeInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	sn, err := s.svc.SnoozeTriageIssue(r.Context(), o, p, chi.URLParam(r, "issue"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sn)
}

// deleteTriageSnooze is DELETE /issues/{issue}/triage/snooze.
func (s *Server) deleteTriageSnooze(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	if err := s.svc.UnsnoozeTriageIssue(r.Context(), o, p, chi.URLParam(r, "issue")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// triageCounts is GET /triage/counts.
func (s *Server) triageCounts(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	items, err := s.svc.TriageCounts(r.Context(), o, p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}
