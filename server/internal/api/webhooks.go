package api

import (
	"net/http"
	"strconv"

	"devops/internal/httpx"
	"devops/internal/notify"
)

// The org's outbound webhooks (LAUN-312, docs/internal/decisions-T90-outbound-webhooks.md).
// Every route is admin scope and refuses an agent token. The URL and the
// signing secret are secrets: the POST, the PATCH, the rotation and the test
// never go through the Idempotency-Key store (idempotency.Reject), and the
// answers that carry a secret are not cacheable.

var errWebhooksOff = httpx.NotFound("webhooks")

var errWebhookNotFoundAPI = httpx.NotFound("webhook")

func (s *Server) listWebhooks(w http.ResponseWriter, r *http.Request) {
	if s.Webhooks == nil {
		s.fail(w, r, errWebhooksOff)
		return
	}
	o, _ := ctxOrgPrincipal(r)
	out, err := s.Webhooks.List(r.Context(), o.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) getWebhook(w http.ResponseWriter, r *http.Request) {
	if s.Webhooks == nil {
		s.fail(w, r, errWebhooksOff)
		return
	}
	o, _ := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "webhook")
	if err != nil {
		s.fail(w, r, errWebhookNotFoundAPI)
		return
	}
	out, err := s.Webhooks.Get(r.Context(), o.ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) createWebhook(w http.ResponseWriter, r *http.Request) {
	if s.Webhooks == nil {
		s.fail(w, r, errWebhooksOff)
		return
	}
	o, p := ctxOrgPrincipal(r)
	if err := requireJSON(r); err != nil {
		s.fail(w, r, err)
		return
	}
	var in notify.WebhookCreateInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.Webhooks.Create(r.Context(), o.ID, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusCreated, out)
}

func (s *Server) patchWebhook(w http.ResponseWriter, r *http.Request) {
	if s.Webhooks == nil {
		s.fail(w, r, errWebhooksOff)
		return
	}
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "webhook")
	if err != nil {
		s.fail(w, r, errWebhookNotFoundAPI)
		return
	}
	if err := requireJSON(r); err != nil {
		s.fail(w, r, err)
		return
	}
	var in notify.WebhookPatchInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := s.Webhooks.Patch(r.Context(), o.ID, id, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) rotateWebhookSecret(w http.ResponseWriter, r *http.Request) {
	if s.Webhooks == nil {
		s.fail(w, r, errWebhooksOff)
		return
	}
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "webhook")
	if err != nil {
		s.fail(w, r, errWebhookNotFoundAPI)
		return
	}
	out, err := s.Webhooks.RotateSecret(r.Context(), o.ID, id, p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	if s.Webhooks == nil {
		s.fail(w, r, errWebhooksOff)
		return
	}
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "webhook")
	if err != nil {
		s.fail(w, r, errWebhookNotFoundAPI)
		return
	}
	if err := s.Webhooks.Delete(r.Context(), o.ID, id, p); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listWebhookDeliveries(w http.ResponseWriter, r *http.Request) {
	if s.Webhooks == nil {
		s.fail(w, r, errWebhooksOff)
		return
	}
	o, _ := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "webhook")
	if err != nil {
		s.fail(w, r, errWebhookNotFoundAPI)
		return
	}
	q := notify.WebhookDeliveryQuery{State: r.URL.Query().Get("state"), Cursor: r.URL.Query().Get("cursor")}
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > notify.WebhookDeliveryMaxLimit {
			s.fail(w, r, httpx.Invalid("limit must be from 1 to %d", notify.WebhookDeliveryMaxLimit))
			return
		}
		q.Limit = n
	}
	out, err := s.Webhooks.Deliveries(r.Context(), o.ID, id, q)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) testWebhook(w http.ResponseWriter, r *http.Request) {
	if s.Webhooks == nil {
		s.fail(w, r, errWebhooksOff)
		return
	}
	o, _ := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "webhook")
	if err != nil {
		s.fail(w, r, errWebhookNotFoundAPI)
		return
	}
	out, err := s.Webhooks.Test(r.Context(), o.ID, id)
	if err != nil {
		s.failLogin(w, r, err) // Retry-After on a 429
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) redeliverWebhookDelivery(w http.ResponseWriter, r *http.Request) {
	if s.Webhooks == nil {
		s.fail(w, r, errWebhooksOff)
		return
	}
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "webhook")
	if err != nil {
		s.fail(w, r, errWebhookNotFoundAPI)
		return
	}
	delivery, err := pathUUID(r, "delivery")
	if err != nil {
		s.fail(w, r, httpx.NotFound("delivery"))
		return
	}
	out, err := s.Webhooks.Redeliver(r.Context(), o.ID, id, delivery, p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
