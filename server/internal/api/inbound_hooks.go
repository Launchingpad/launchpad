package api

import (
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// The generic inbound webhook (LAUN-318, docs/internal/decisions-T109-inbound-hooks.md).
//
// receiveInboundHook is public: outside Authenticate, no rate limiter, no
// Idempotency-Key middleware. The order is the rule of the git webhooks: the
// secret header is checked (constant time, one 401 for every failure) BEFORE
// the body is read, then the body is bounded and mapped.
// refuseInboundHookAgents: agents get no inbound hook route (decisions-T109 #8).
var refuseInboundHookAgents = refuseAgentsWith("inbound hooks are not available to agent users")

func (s *Server) receiveInboundHook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a, err := s.svc.AuthenticateInboundHook(ctx, chi.URLParam(r, "hook"), r.Header.Get(tracker.InboundHookSecretHeader))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The body read has an absolute deadline, as the git webhooks have
	// (readBodyBefore): a slow sender cannot hold the connection.
	rc := http.NewResponseController(w)
	if err := rc.SetReadDeadline(time.Now().Add(s.gitReadDeadline)); err != nil {
		s.fail(w, r, httpx.Errorf(http.StatusServiceUnavailable, httpx.CodeInternal, "webhook cannot be received on this connection"))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, tracker.MaxInboundBodyBytes))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			s.fail(w, r, httpx.Errorf(http.StatusRequestEntityTooLarge, httpx.CodePayloadTooLarge,
				"hook body is larger than %d bytes", tracker.MaxInboundBodyBytes))
			return
		}
		w.Header().Set("Connection", "close")
		s.fail(w, r, httpx.Errorf(http.StatusBadRequest, httpx.CodeBadRequest, "could not read the hook body"))
		return
	}
	_ = rc.SetReadDeadline(time.Time{})
	res, err := s.svc.ReceiveInbound(ctx, a, body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	status := http.StatusCreated
	if res.Status == "ignored" {
		status = http.StatusOK
	}
	httpx.WriteJSON(w, status, res)
}

func (s *Server) listInboundHooks(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	out, err := s.svc.ListInboundHooks(r.Context(), o, chi.URLParam(r, "team"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) createInboundHook(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	if err := requireJSON(r); err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.InboundHookCreateInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.svc.CreateInboundHook(r.Context(), o, p, chi.URLParam(r, "team"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, out)
}

func (s *Server) patchInboundHook(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "hook")
	if err != nil {
		s.fail(w, r, httpx.NotFound("hook"))
		return
	}
	if err := requireJSON(r); err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.InboundHookPatchInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	hook, secret, rotated, err := s.svc.PatchInboundHook(r.Context(), o, p, chi.URLParam(r, "team"), id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if rotated {
		httpx.WriteJSON(w, http.StatusOK, secret)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, hook)
}

func (s *Server) deleteInboundHook(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "hook")
	if err != nil {
		s.fail(w, r, httpx.NotFound("hook"))
		return
	}
	if err := s.svc.DeleteInboundHook(r.Context(), o, p, chi.URLParam(r, "team"), id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
