package api

import (
	"net/http"
	"sync"

	"github.com/google/uuid"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// searchAll is GET /search (LAUN-291, decisions-T91): full-text search over
// issues, projects and documents the caller can see. The query text is never
// logged (the access log holds no query string).
func (s *Server) searchAll(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	f, err := tracker.ParseSearchFilter(r.URL.Query())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// LAUN-372 (T91 #21): a cap on searches running at once, for each person and
	// for the org (each search may use 5 s of database time). The slot is
	// released on every way out.
	release, ok := s.searches.acquire(o.ID, p.UserID)
	if !ok {
		w.Header().Set("Retry-After", "2")
		s.fail(w, r, httpx.Errorf(http.StatusTooManyRequests, httpx.CodeRateLimited, "too many searches are running; try again in a moment"))
		return
	}
	defer release()
	f.Caller = p.UserID
	page, err := s.svc.Search(r.Context(), o, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

// The caller's recent searches and recent issues (LAUN-371, decisions-T123):
// own rows, agents refused (refuseAgents at the route), no event. The text of a
// search is never logged.

func (s *Server) listSearchRecents(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	out, err := s.svc.ListRecents(r.Context(), o, p.UserID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) addSearchRecent(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	if err := requireJSON(r); err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.RecentInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.AddRecent(r.Context(), o, p.UserID, in); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) clearSearchRecents(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	if err := s.svc.ClearRecents(r.Context(), o, p.UserID); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Concurrent search caps (LAUN-372, decisions-T91 #21): a search may use 5 s of
// database time, so one person may run 3 at once and one org 40 (high on purpose: a few people with slow searches must not lock the org out). Over either is
// 429 rate_limited with Retry-After. The zero value is ready; the caps are
// fields so a test can lower them.
const (
	searchMaxPerUser = 3
	searchMaxPerOrg  = 40
)

type searchLimiter struct {
	mu              sync.Mutex
	maxUser, maxOrg int
	users, orgs     map[uuid.UUID]int
}

func (l *searchLimiter) acquire(org, user uuid.UUID) (release func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	mu, mo := l.maxUser, l.maxOrg
	if mu == 0 {
		mu = searchMaxPerUser
	}
	if mo == 0 {
		mo = searchMaxPerOrg
	}
	if l.users[user] >= mu || l.orgs[org] >= mo {
		return nil, false
	}
	if l.users == nil {
		l.users, l.orgs = map[uuid.UUID]int{}, map[uuid.UUID]int{}
	}
	l.users[user]++
	l.orgs[org]++
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			for m, k := range map[*map[uuid.UUID]int]uuid.UUID{&l.users: user, &l.orgs: org} {
				if (*m)[k]--; (*m)[k] <= 0 {
					delete(*m, k)
				}
			}
		})
	}, true
}

func (l *searchLimiter) inUse() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, c := range l.users {
		n += c
	}
	return n
}
