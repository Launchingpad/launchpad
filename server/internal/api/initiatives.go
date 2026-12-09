package api

import (
	"net/http"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// LAUN-271 (decisions-T99-initiatives.md): initiatives. Thin handlers: parse,
// call the service, write. Reads are read scope (the team rule is in the
// service); every write is admin scope (T99 #14).

func (s *Server) listInitiatives(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	f, err := tracker.ParseInitiativeFilter(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.svc.ListInitiatives(r.Context(), o, p, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

func (s *Server) createInitiative(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.CreateInitiativeInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.svc.CreateInitiative(r.Context(), o, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, out)
}

func (s *Server) getInitiative(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "initiative")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.svc.GetInitiative(r.Context(), o, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) updateInitiative(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "initiative")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.UpdateInitiativeInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.svc.UpdateInitiative(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) deleteInitiative(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "initiative")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteInitiative(r.Context(), o, p, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listInitiativeProjects(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "initiative")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := tracker.ParseProjectFilter(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.svc.ListInitiativeProjects(r.Context(), o, p, id, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

func (s *Server) listInitiativeResources(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "initiative")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.svc.ListInitiativeResources(r.Context(), o, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

func (s *Server) createInitiativeResource(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "initiative")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.CreateInitiativeResourceInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.svc.CreateInitiativeResource(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, out)
}

func (s *Server) updateInitiativeResource(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "initiative")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rid, err := pathUUID(r, "resource")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.UpdateInitiativeResourceInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.svc.UpdateInitiativeResource(r.Context(), o, p, id, rid, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) deleteInitiativeResource(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "initiative")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rid, err := pathUUID(r, "resource")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteInitiativeResource(r.Context(), o, p, id, rid); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Initiative updates (LAUN-272, decisions-T136-initiative-updates.md).

func (s *Server) listInitiativeUpdates(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "initiative")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := tracker.ParseInitiativeUpdateFilter(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.svc.ListInitiativeUpdates(r.Context(), o, id, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

func (s *Server) createInitiativeUpdate(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "initiative")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.CreateInitiativeUpdateInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	u, err := s.svc.CreateInitiativeUpdate(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, u)
}

func (s *Server) getInitiativeUpdate(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "initiative")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	uid, err := pathUUID(r, "update")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	u, err := s.svc.GetInitiativeUpdate(r.Context(), o, id, uid)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, u)
}

func (s *Server) editInitiativeUpdate(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "initiative")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	uid, err := pathUUID(r, "update")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.EditInitiativeUpdateInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	u, err := s.svc.EditInitiativeUpdate(r.Context(), o, p, id, uid, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, u)
}

func (s *Server) deleteInitiativeUpdate(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "initiative")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	uid, err := pathUUID(r, "update")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteInitiativeUpdate(r.Context(), o, p, id, uid); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
