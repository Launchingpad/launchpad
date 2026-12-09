package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"devops/internal/httpx"
)

// LAUN-303 (decisions-T117-document-history.md): the history of a document and
// the resolve state of its comment threads. Reads need read scope and sight of
// the document; a restore is a normal document update (write scope).

func (s *Server) listDocumentVersions(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	items, err := s.svc.ListDocumentVersions(r.Context(), o, chi.URLParam(r, "document"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) getDocumentVersion(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	vid, err := pathUUID(r, "version")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := s.svc.GetDocumentVersion(r.Context(), o, chi.URLParam(r, "document"), vid)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (s *Server) restoreDocumentVersion(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	vid, err := pathUUID(r, "version")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.svc.RestoreDocumentVersion(r.Context(), o, p, chi.URLParam(r, "document"), vid)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, d)
}

// clearDocumentVersions is the admin-scope "clear history". 204; a repeat is a
// no-op, so no Idempotency-Key.
func (s *Server) clearDocumentVersions(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	if err := s.svc.ClearDocumentVersions(r.Context(), o, chi.URLParam(r, "document")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// resolveComment resolves (true) or reopens (false) a comment thread on a document or an issue.
func (s *Server) resolveComment(resolved bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		o, p := ctxOrgPrincipal(r)
		id, err := pathUUID(r, "comment")
		if err != nil {
			s.fail(w, r, err)
			return
		}
		c, err := s.svc.ResolveComment(r.Context(), o, p, id, resolved)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, c)
	}
}
