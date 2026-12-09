package api

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// LAUN-308 (decisions-T119-releases.md): release pipelines and releases.
// Thin handlers: parse, call the service, write.

// refuseReleasePipelineAgents: an agent token reads the pipeline (CI needs the
// stage ids) but never writes it (decisions-T119 #14).
var refuseReleasePipelineAgents = refuseAgentsWith("the release pipeline is not available to agent users")

func (s *Server) getReleasePipeline(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	pl, err := s.svc.GetReleasePipeline(r.Context(), o, chi.URLParam(r, "team"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, pl)
}

func (s *Server) putReleasePipeline(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.ReleasePipelineInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	pl, err := s.svc.SetReleasePipeline(r.Context(), o, p, chi.URLParam(r, "team"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, pl)
}

// releaseID reads the {release} path parameter; a value that is not a uuid
// names no release (404, as for any missing row).
func releaseID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "release"))
	if err != nil {
		return uuid.Nil, httpx.NotFound("release")
	}
	return id, nil
}

func (s *Server) listReleases(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	var stage *uuid.UUID
	if v := r.URL.Query().Get("stageId"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			s.fail(w, r, httpx.Invalid("stageId must be a stage id"))
			return
		}
		stage = &id
	}
	limit := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			s.fail(w, r, httpx.Invalid("limit must be a number from 1 to 200"))
			return
		}
		limit = n
	}
	items, next, err := s.svc.ListReleases(r.Context(), o, chi.URLParam(r, "team"), stage, limit, r.URL.Query().Get("cursor"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page[tracker.Release]{Items: items, NextCursor: next})
}

func (s *Server) createRelease(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.CreateReleaseInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	rel, err := s.svc.CreateRelease(r.Context(), o, p, chi.URLParam(r, "team"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, rel)
}

func (s *Server) syncRelease(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.SyncReleaseInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	res, err := s.svc.SyncRelease(r.Context(), o, p, chi.URLParam(r, "team"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, res)
}

func (s *Server) getRelease(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	id, err := releaseID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.svc.GetRelease(r.Context(), o, chi.URLParam(r, "team"), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, d)
}

func (s *Server) updateRelease(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := releaseID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.UpdateReleaseInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.svc.UpdateRelease(r.Context(), o, p, chi.URLParam(r, "team"), id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, d)
}

func (s *Server) deleteRelease(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := releaseID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteRelease(r.Context(), o, p, chi.URLParam(r, "team"), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) linkReleaseIssues(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := releaseID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.ReleaseIssuesInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.svc.LinkReleaseIssues(r.Context(), o, p, chi.URLParam(r, "team"), id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, d)
}

func (s *Server) unlinkReleaseIssue(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := releaseID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.UnlinkReleaseIssue(r.Context(), o, p, chi.URLParam(r, "team"), id, chi.URLParam(r, "issue")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
