package api

import (
	"net/http"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// Project templates (LAUN-278, decisions-T98-project-templates.md). Members
// read (a template that names a hidden team is 404); writes are admin scope
// (the router). A template is data, never a permission. Creating a project from
// one is POST /projects with templateId.

func (s *Server) listProjectTemplates(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	items, err := s.svc.ListProjectTemplates(r.Context(), o, r.URL.Query().Get("team"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createProjectTemplate(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.ProjectTemplateInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	t, err := s.svc.CreateProjectTemplate(r.Context(), o, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, t)
}

func (s *Server) getProjectTemplate(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "template")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	t, err := s.svc.GetProjectTemplate(r.Context(), o, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, t)
}

func (s *Server) updateProjectTemplate(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "template")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.UpdateProjectTemplateInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	t, err := s.svc.UpdateProjectTemplate(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, t)
}

func (s *Server) deleteProjectTemplate(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "template")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteProjectTemplate(r.Context(), o, p, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// saveProjectAsTemplate copies a project the caller sees into a new template
// (LAUN-380, decisions-T142). Admin scope, like the create route.
func (s *Server) saveProjectAsTemplate(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "project")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.SaveProjectAsTemplateInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	t, err := s.svc.SaveProjectAsTemplate(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, t)
}
