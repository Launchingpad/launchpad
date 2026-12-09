package api

import (
	"net/http"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// Saved issue views (LAUN-253, decisions-T58-views.md). Agents are refused on
// every view route: a view is a bookmark of the web app.
var refuseAgentsSavedViews = refuseAgentsWith("saved views are not available to agent users")

func (s *Server) listSavedViews(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	v, err := s.svc.ListSavedViews(r.Context(), o, p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (s *Server) createSavedView(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.SavedViewInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := s.svc.CreateSavedView(r.Context(), o, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, v)
}

func (s *Server) getSavedView(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "view")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := s.svc.GetSavedView(r.Context(), o, p, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (s *Server) updateSavedView(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "view")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.SavedViewPatch
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := s.svc.UpdateSavedView(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (s *Server) deleteSavedView(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "view")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteSavedView(r.Context(), o, p, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
