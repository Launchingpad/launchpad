package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// Triage suggestions (LAUN-314, decisions-T118-triage-suggestions.md): rule
// based hints for one issue. GET lists them; POST accept applies one through
// the normal write path; POST dismiss hides one for the caller. All three
// answer with the open hints.

func (s *Server) listSuggestions(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	sug, err := s.svc.ListSuggestions(r.Context(), o, p, chi.URLParam(r, "issue"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sug)
}

func (s *Server) decideSuggestion(accept bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in tracker.SuggestionDecisionInput
		if err := httpx.DecodeJSON(w, r, &in); err != nil {
			s.fail(w, r, err)
			return
		}
		o, p := ctxOrgPrincipal(r)
		sug, err := s.svc.DecideSuggestion(r.Context(), o, p, chi.URLParam(r, "issue"), accept, in)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, sug)
	}
}
