package api

import (
	"testing"

	"github.com/google/uuid"
)

func TestInsightsLimiter(t *testing.T) {
	var l insightsLimiter
	a, b := uuid.New(), uuid.New()
	r1, ok1 := l.acquire(a)
	r2, ok2 := l.acquire(a)
	if !ok1 || !ok2 {
		t.Fatal("a user may run two at once")
	}
	if _, ok := l.acquire(a); ok {
		t.Error("a third read of one user must be refused")
	}
	if _, ok := l.acquire(b); !ok {
		t.Error("another user is not held back by the first")
	}
	r1()
	r1() // twice is safe
	if _, ok := l.acquire(a); !ok {
		t.Error("a freed slot is usable")
	}
	r2()

	g := insightsLimiter{max: 3}
	var rel []func()
	for i := 0; i < 3; i++ {
		r, ok := g.acquire(uuid.New())
		if !ok {
			t.Fatalf("read %d refused under the global cap", i)
		}
		rel = append(rel, r)
	}
	if _, ok := g.acquire(uuid.New()); ok {
		t.Error("the global cap must refuse the next read")
	}
	rel[0]()
	if _, ok := g.acquire(uuid.New()); !ok {
		t.Error("a freed global slot is usable")
	}
}
