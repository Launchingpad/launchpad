package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// LAUN-262 (decisions-T75-description-history.md): the description history of
// an issue. Reads need only read scope and sight of the issue; a restore is a
// normal issue update (write scope) and answers with the issue.

func (s *Server) listDescriptionVersions(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	items, err := s.svc.ListDescriptionVersions(r.Context(), o, chi.URLParam(r, "issue"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) getDescriptionVersion(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	vid, err := pathUUID(r, "version")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := s.svc.GetDescriptionVersion(r.Context(), o, chi.URLParam(r, "issue"), vid)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

func (s *Server) restoreDescriptionVersion(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	vid, err := pathUUID(r, "version")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	is, err := s.svc.RestoreDescriptionVersion(r.Context(), o, p, chi.URLParam(r, "issue"), vid)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, is)
}

// clearDescriptionVersions is the admin-scope "clear history": every version but the live one goes. 204;
// a repeat is a no-op, so no Idempotency-Key.
func (s *Server) clearDescriptionVersions(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	if err := s.svc.ClearDescriptionVersions(r.Context(), o, chi.URLParam(r, "issue")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// purgeDescriptionHistory: POST /description-history/purge (admin scope,
// LAUN-359, decisions-T111). ?dryRun=true counts and writes nothing; a real
// run needs the count in confirmVersions. One audit line: ids and counts, no
// text. A repeat deletes nothing more, so no Idempotency-Key.
func (s *Server) purgeDescriptionHistory(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var dryRun bool
	switch v := r.URL.Query().Get("dryRun"); v {
	case "", "false":
	case "true":
		dryRun = true
	default:
		s.fail(w, r, httpx.Invalid("dryRun must be true or false"))
		return
	}
	err := requireJSON(r)
	var in tracker.PurgeDescriptionHistoryInput
	if err == nil {
		err = httpx.DecodeJSON(w, r, &in)
	}
	var res tracker.PurgeDescriptionHistoryResult
	if err == nil {
		res, err = s.svc.PurgeDescriptionHistory(r.Context(), o, in, dryRun)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !res.DryRun {
		s.log.InfoContext(r.Context(), "audit: description history purged", "org", o.Slug, "actor", p.Username, "via", p.TokenKind,
			"versions", res.Versions, "issues", res.Issues)
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}
