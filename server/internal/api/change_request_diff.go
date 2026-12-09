package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"devops/internal/httpx"
)

// getChangeRequestDiff answers GET /issues/{issue}/change-requests/{link}/diff
// (LAUN-333, decisions-T55): the files and patches of a linked pull or merge
// request, read from the git host on demand. The body is source code, so it is
// never cached by the browser and never logged.
func (s *Server) getChangeRequestDiff(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	link, err := uuid.Parse(chi.URLParam(r, "link"))
	if err != nil {
		s.fail(w, r, httpx.NotFound("change request"))
		return
	}
	d, err := s.svc.GetChangeRequestDiff(r.Context(), o, chi.URLParam(r, "issue"), link)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	httpx.WriteJSON(w, http.StatusOK, d)
}
