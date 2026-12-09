package api

import (
	"net/http"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// Project resources (LAUN-276, decisions-T69): external links on a project.
// Read scope lists; write scope adds, edits, removes and reorders.

func (s *Server) listProjectResources(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	pid, err := pathUUID(r, "project")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items, err := s.svc.ListProjectResources(r.Context(), o, pid)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page[tracker.ProjectResource]{Items: items})
}

func (s *Server) createProjectResource(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	pid, err := pathUUID(r, "project")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.CreateProjectResourceInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.svc.CreateProjectResource(r.Context(), o, p, pid, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, res)
}

func (s *Server) updateProjectResource(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	pid, err := pathUUID(r, "project")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id, err := pathUUID(r, "resource")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.UpdateProjectResourceInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.svc.UpdateProjectResource(r.Context(), o, p, pid, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (s *Server) deleteProjectResource(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	pid, err := pathUUID(r, "project")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id, err := pathUUID(r, "resource")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteProjectResource(r.Context(), o, p, pid, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) reorderProjectResources(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	pid, err := pathUUID(r, "project")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.ReorderProjectResourcesInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	items, err := s.svc.ReorderProjectResources(r.Context(), o, p, pid, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page[tracker.ProjectResource]{Items: items})
}
