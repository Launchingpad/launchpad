package api

import (
	"net/http"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// Dashboards (LAUN-305, decisions-T120-dashboards.md). Agents are refused on
// every route: a dashboard is a page of the web app.
var refuseAgentsDashboards = refuseAgentsWith("dashboards are not available to agent users")

func (s *Server) listDashboards(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	v, err := s.svc.ListDashboards(r.Context(), o, p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (s *Server) createDashboard(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.DashboardInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := s.svc.CreateDashboard(r.Context(), o, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, v)
}

func (s *Server) getDashboard(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "dashboard")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := s.svc.GetDashboard(r.Context(), o, p, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (s *Server) updateDashboard(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "dashboard")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.DashboardPatch
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := s.svc.UpdateDashboard(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (s *Server) deleteDashboard(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "dashboard")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteDashboard(r.Context(), o, p, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) addDashboardWidget(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "dashboard")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.WidgetInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := s.svc.AddDashboardWidget(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, v)
}

func (s *Server) updateDashboardWidget(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "dashboard")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	wid, err := pathUUID(r, "widget")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.WidgetPatch
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := s.svc.UpdateDashboardWidget(r.Context(), o, p, id, wid, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (s *Server) deleteDashboardWidget(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "dashboard")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	wid, err := pathUUID(r, "widget")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteDashboardWidget(r.Context(), o, p, id, wid); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
