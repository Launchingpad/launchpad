package api

import (
	"sync"

	"github.com/google/uuid"
)

// Insights concurrency limits (decisions-T101 #14): each read scans up to 100,000 issues, so a user may run 2
// at once and the server 8. The next one is 503 overloaded with Retry-After (the answer of the statement
// timeout). The zero value is ready.
const (
	insightsPerUser = 2
	insightsGlobal  = 8
)

type insightsLimiter struct {
	mu     sync.Mutex
	perMax int // 0: insightsPerUser
	max    int // 0: insightsGlobal
	users  map[uuid.UUID]int
	total  int
}

// acquire takes a slot for user. The release func frees it and is safe to call twice.
func (l *insightsLimiter) acquire(user uuid.UUID) (release func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	per, all := l.perMax, l.max
	if per == 0 {
		per = insightsPerUser
	}
	if all == 0 {
		all = insightsGlobal
	}
	if l.users[user] >= per || l.total >= all {
		return nil, false
	}
	if l.users == nil {
		l.users = map[uuid.UUID]int{}
	}
	l.users[user]++
	l.total++
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.users[user]--; l.users[user] <= 0 {
				delete(l.users, user)
			}
			l.total--
		})
	}, true
}
