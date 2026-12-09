package api

import (
	"net/http"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// Document templates (LAUN-383, decisions-T144-document-templates.md). Members read;
// writes are admin scope (the router). A template is data, never a permission.

func (s *Server) listDocumentTemplates(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	items, err := s.svc.ListDocumentTemplates(r.Context(), o, r.URL.Query().Get("team"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createDocumentTemplate(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.DocumentTemplateInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	t, err := s.svc.CreateDocumentTemplate(r.Context(), o, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, t)
}

func (s *Server) getDocumentTemplate(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "template")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	t, err := s.svc.GetDocumentTemplate(r.Context(), o, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, t)
}

func (s *Server) updateDocumentTemplate(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "template")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.UpdateDocumentTemplateInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	t, err := s.svc.UpdateDocumentTemplate(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, t)
}

func (s *Server) deleteDocumentTemplate(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "template")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteDocumentTemplate(r.Context(), o, p, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
