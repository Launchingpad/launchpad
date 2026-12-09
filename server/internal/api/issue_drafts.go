package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// A person's saved new-issue drafts (LAUN-266, docs/internal/decisions-T62-issue-drafts.md).
// Every route acts on the caller's own rows and refuses an agent token. No event.
// The PUT is replay-safe by shape and its body is draft text, so it never goes
// through the Idempotency-Key store. Another person's or org's draft id is 404.

func (s *Server) listIssueDrafts(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	out, err := s.svc.ListIssueDrafts(r.Context(), o, p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) putIssueDraft(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := uuid.Parse(chi.URLParam(r, "draft"))
	if err != nil {
		s.fail(w, r, httpx.NotFound("draft"))
		return
	}
	if err := requireJSON(r); err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.IssueDraftInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.svc.PutIssueDraft(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) deleteIssueDraft(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := uuid.Parse(chi.URLParam(r, "draft"))
	if err != nil {
		s.fail(w, r, httpx.NotFound("draft"))
		return
	}
	if err := s.svc.DeleteIssueDraft(r.Context(), o, p, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
