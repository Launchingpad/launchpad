package api

import (
	"net/http"
	"time"

	"devops/internal/audit"
	"devops/internal/auth"
	"devops/internal/emailchange"
	"devops/internal/httpx"
)

// Change my login email and leave an org (LAUN-298,
// docs/internal/decisions-T88-profile-email-leave.md). The routes of the caller
// are human-only with a LOGIN credential (a session or a native token): an agent
// and a PAT are 403 forbidden (#2). The public old-address route has the
// /auth/otp shape: JSON only, never idempotent, a floor, limits, one answer for
// every failure, and it reads no cookie.

var errNoEmailChange = httpx.Errorf(http.StatusServiceUnavailable, httpx.CodeLoginUnavailable,
	"changing the login email is not available on this server")

// requireEmailLogin refuses a PAT and an agent token (decisions-T88 #2): a
// stolen PAT must not change the login email or end a membership. It sits after
// the scope check.
func requireEmailLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := auth.PrincipalFrom(r.Context())
		if ok && p.IsAgent {
			httpx.WriteError(w, http.StatusForbidden, httpx.CodeForbidden, "an agent has no login email and no membership of its own")
			return
		}
		if ok && !auth.IsLoginKind(p.TokenKind) {
			httpx.WriteError(w, http.StatusForbidden, httpx.CodeForbidden, "this needs a login session, not a personal access token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// getEmailChange: GET /me/email-change.
func (s *Server) getEmailChange(w http.ResponseWriter, r *http.Request) {
	if s.EmailChange == nil {
		s.fail(w, r, errNoEmailChange)
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	st, err := s.EmailChange.Status(r.Context(), p.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	httpx.WriteJSON(w, http.StatusOK, st)
}

// requestEmailChange: POST /me/email-change. 202 {} in every case.
func (s *Server) requestEmailChange(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	if s.EmailChange == nil {
		s.fail(w, r, errNoEmailChange)
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	var in emailchange.CreateRequest
	err := httpx.DecodeJSON(w, r, &in)
	if err == nil {
		err = s.EmailChange.Request(r.Context(), p, in.Email)
	}
	s.EmailChange.Pad(r.Context(), start)
	if err != nil {
		s.failLogin(w, r, err) // Retry-After on a 429
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, struct{}{})
}

// confirmEmailChange: POST /me/email-change/confirm.
func (s *Server) confirmEmailChange(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	if s.EmailChange == nil {
		s.fail(w, r, errNoEmailChange)
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	var in emailchange.ConfirmRequest
	err := httpx.DecodeJSON(w, r, &in)
	var out emailchange.ConfirmResponse
	if err == nil {
		out, err = s.EmailChange.Confirm(r.Context(), p, in.Code)
	}
	s.EmailChange.Pad(r.Context(), start)
	if err != nil {
		s.failLogin(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// resendEmailChange: POST /me/email-change/resend. 202 {} in every case.
func (s *Server) resendEmailChange(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	if s.EmailChange == nil {
		s.fail(w, r, errNoEmailChange)
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	err := s.EmailChange.Resend(r.Context(), p)
	s.EmailChange.Pad(r.Context(), start)
	if err != nil {
		s.failLogin(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, struct{}{})
}

// cancelEmailChange: DELETE /me/email-change. 204; a repeat is 204.
func (s *Server) cancelEmailChange(w http.ResponseWriter, r *http.Request) {
	if s.EmailChange == nil {
		s.fail(w, r, errNoEmailChange)
		return
	}
	p, _ := auth.PrincipalFrom(r.Context())
	if err := s.EmailChange.Cancel(r.Context(), p); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decideEmailChange: POST /email-change/old-address (public). The token from the
// mail to the old address, in the body (never a path or a query, so no log has it).
func (s *Server) decideEmailChange(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	if s.EmailChange == nil {
		s.fail(w, r, emailchange.ErrInvalidCode)
		return
	}
	err := requireJSON(r)
	var in emailchange.DecideRequest
	if err == nil {
		err = httpx.DecodeJSON(w, r, &in)
	}
	var out emailchange.DecideResponse
	if err == nil {
		out, err = s.EmailChange.Decide(r.Context(), s.clientKey(r), in)
	}
	s.EmailChange.Pad(r.Context(), start)
	if err != nil {
		s.failLogin(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, out)
}

// leaveOrg: POST /orgs/{org}/leave (decisions-T88 #15 to #20). 204.
func (s *Server) leaveOrg(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	d, err := s.svc.LeaveOrg(r.Context(), o, p.UserID, audit.ViaFromKind(p.TokenKind))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if s.EmailChange != nil && p.Email != nil {
		s.EmailChange.NoticeLeft(r.Context(), *p.Email, o.Slug)
	}
	s.log.InfoContext(r.Context(), "audit: org left", "org", o.Slug, "actor", p.Username, "via", p.TokenKind,
		"user_id", d.ID, "username", d.Username)
	w.WriteHeader(http.StatusNoContent)
}
