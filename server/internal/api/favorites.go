package api

import (
	"net/http"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// A member's own favourites (LAUN-252, docs/internal/decisions-T53-favorites.md).
// Every route acts on the caller's own rows and refuses an agent token. No
// route emits an event or takes an Idempotency-Key (a repeat POST is a no-op by
// shape).

func (s *Server) listFavorites(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	out, err := s.svc.ListFavorites(r.Context(), o, p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) addFavorite(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	if err := requireJSON(r); err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.FavoriteInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	out, created, err := s.svc.AddFavorite(r.Context(), o, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, out)
}

func (s *Server) deleteFavorite(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "favorite")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteFavorite(r.Context(), o, p, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) orderFavorites(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	if err := requireJSON(r); err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.FavoriteOrderInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.svc.OrderFavorites(r.Context(), o, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
