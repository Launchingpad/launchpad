package api

import (
	"sync"
	"testing"

	"github.com/google/uuid"
)

// LAUN-372 (decisions-T91 #21): the concurrent search caps.
func TestSearchLimiter(t *testing.T) {
	l := searchLimiter{maxUser: 2, maxOrg: 3}
	org, u1, u2 := uuid.New(), uuid.New(), uuid.New()
	r1, ok := l.acquire(org, u1)
	if !ok {
		t.Fatal("first refused")
	}
	if _, ok := l.acquire(org, u1); !ok {
		t.Fatal("second refused")
	}
	if _, ok := l.acquire(org, u1); ok {
		t.Fatal("third of one user accepted")
	}
	if _, ok := l.acquire(org, u2); !ok {
		t.Fatal("other user refused")
	}
	if _, ok := l.acquire(org, uuid.New()); ok {
		t.Fatal("fourth of the org accepted")
	}
	// Another org is not affected.
	if _, ok := l.acquire(uuid.New(), uuid.New()); !ok {
		t.Fatal("other org refused")
	}
	r1()
	r1() // safe twice
	if _, ok := l.acquire(org, u1); !ok {
		t.Fatal("slot not freed")
	}
	if l.inUse() != 4 {
		t.Fatalf("inUse = %d", l.inUse())
	}
}

// Many goroutines take and free slots: the counts stay within the caps and end at zero (run with -race).
func TestSearchLimiterConcurrent(t *testing.T) {
	l := searchLimiter{maxUser: 3, maxOrg: 5}
	org := uuid.New()
	users := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	var wg sync.WaitGroup
	for g := 0; g < 40; g++ {
		wg.Add(1)
		go func(u uuid.UUID) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				rel, ok := l.acquire(org, u)
				if !ok {
					continue
				}
				l.mu.Lock()
				over := l.users[u] > 3 || l.orgs[org] > 5
				l.mu.Unlock()
				if over {
					t.Error("cap exceeded")
				}
				rel()
				rel()
			}
		}(users[g%3])
	}
	wg.Wait()
	if l.inUse() != 0 || len(l.orgs) != 0 {
		t.Fatalf("slots left: %d", l.inUse())
	}
}
