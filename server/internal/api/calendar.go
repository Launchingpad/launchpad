package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"devops/internal/auth"
	"devops/internal/calfeed"
	"devops/internal/httpx"
)

// The cycle calendar feed (LAUN-269, docs/internal/decisions-T77-cycle-calendar-feed.md).
// GET /calendar/{token}.ics is public: a calendar app cannot send a login, so
// the token in the path is the credential. It is checked first; a token that
// is not live (unknown, revoked, rotated away, or its owner gone or an agent)
// answers the same 404. logPath hides the token from the logs.

const (
	calendarPrefix  = "/api/v1/calendar/"
	calendarMaxAge  = 900 // seconds a calendar app may reuse a copy
	calendarBusyFor = 30  // Retry-After of a busy answer
)

// requireLoginCredential refuses a token (a PAT, or any limited one): only a
// web session or a native login may make or revoke a feed (decisions-T77 #6).
func requireLoginCredential(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := auth.PrincipalFrom(r.Context()); !ok || !auth.IsLoginKind(p.TokenKind) {
			httpx.WriteError(w, http.StatusForbidden, httpx.CodeForbidden, "the calendar feed is made and revoked from a login, not a token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type calendarFeedBody struct {
	Enabled   bool       `json:"enabled"`
	CreatedAt *time.Time `json:"createdAt"`
	// URL is the secret feed URL. Only the PUT answer holds it, once.
	URL string `json:"url,omitempty"`
}

func (s *Server) feedURL(token string) string {
	return s.svc.PublicBaseURL() + calendarPrefix + token + ".ics"
}

func (s *Server) getCalendarFeed(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	st, err := s.cal.Get(r.Context(), o.ID, p.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := calendarFeedBody{Enabled: st.Enabled}
	if st.Enabled {
		out.CreatedAt = &st.CreatedAt
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) putCalendarFeed(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	token, st, err := s.cal.Make(r.Context(), o.ID, p.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, calendarFeedBody{Enabled: true, CreatedAt: &st.CreatedAt, URL: s.feedURL(token)})
}

func (s *Server) deleteCalendarFeed(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	if _, err := s.cal.Revoke(r.Context(), o.ID, p.UserID); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// downloadCycles: GET /cycles.ics, the one-off download of the caller's cycles.
func (s *Server) downloadCycles(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	body, err := s.cal.DownloadCycles(r.Context(), o, s.svc.PublicBaseURL())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/calendar; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="launchpad-cycles.ics"`)
	_, _ = w.Write(body)
}

// calendarFeed: GET /calendar/{token}.ics. Nothing runs before the token
// check: no limiter, no cookie, no body read.
func (s *Server) calendarFeed(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutSuffix(chi.URLParam(r, "file"), ".ics")
	if !ok {
		token = "" // not a feed path: the same 404 as an unknown token
	}
	body, err := s.cal.Feed(r.Context(), token, s.svc.PublicBaseURL())
	switch {
	case errors.Is(err, calfeed.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, httpx.CodeNotFound, "feed not found")
		return
	case errors.Is(err, calfeed.ErrBusy):
		w.Header().Set("Retry-After", strconv.Itoa(calendarBusyFor))
		httpx.WriteError(w, http.StatusServiceUnavailable, httpx.CodeOverloaded, "busy, try again")
		return
	case err != nil:
		s.fail(w, r, err) // never holds the token
		return
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "private, max-age="+strconv.Itoa(calendarMaxAge))
	h.Set("Content-Type", "text/calendar; charset=utf-8")
	h.Set("Content-Disposition", `inline; filename="launchpad-cycles.ics"`)
	h.Set("X-Robots-Tag", "noindex")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(body)
}
