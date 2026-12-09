package tracker

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/scm"
)

func diffOf(path string, patchBytes int) scm.Diff {
	p := strings.Repeat("x", patchBytes)
	return scm.Diff{Files: []scm.DiffFile{{Path: path, Patch: &p}}}
}

func key(n int) diffKey { return diffKey{org: uuid.Nil, link: uuid.UUID{15: byte(n)}, sha: "s"} }

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestDiffCacheTTL(t *testing.T) {
	c, cl := &diffCache{}, &clock{t: time.Unix(1000, 0)}
	calls := 0
	fetch := func() (scm.Diff, error) { calls++; return diffOf("a", 10), nil }
	for i := 0; i < 3; i++ {
		if _, err := c.do(context.Background(), key(1), cl.now, fetch); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	cl.t = cl.t.Add(diffTTL - time.Second)
	_, _ = c.do(context.Background(), key(1), cl.now, fetch)
	if calls != 1 {
		t.Fatal("expired too soon")
	}
	cl.t = cl.t.Add(2 * time.Second)
	_, _ = c.do(context.Background(), key(1), cl.now, fetch)
	if calls != 2 {
		t.Fatalf("calls = %d after the TTL, want 2", calls)
	}
}

func TestDiffCacheEvictsOldestAndHonoursBudget(t *testing.T) {
	c, cl := &diffCache{}, &clock{t: time.Unix(1000, 0)}
	for i := 1; i <= diffCacheLimit+3; i++ {
		cl.t = cl.t.Add(time.Millisecond)
		i := i
		_, _ = c.do(context.Background(), key(i), cl.now, func() (scm.Diff, error) { return diffOf("f", 10), nil })
	}
	if len(c.m) != diffCacheLimit {
		t.Fatalf("entries = %d, want %d", len(c.m), diffCacheLimit)
	}
	if _, ok := c.m[key(1)]; ok {
		t.Fatal("the oldest entry stayed")
	}
	if _, ok := c.m[key(diffCacheLimit+3)]; !ok {
		t.Fatal("the newest entry is gone")
	}
	// The byte budget: 6 MiB entries, three would be 18 MiB, so two stay; one over the budget is not kept.
	c, cl = &diffCache{}, &clock{t: time.Unix(1000, 0)}
	for i := 1; i <= 3; i++ {
		cl.t = cl.t.Add(time.Millisecond)
		_, _ = c.do(context.Background(), key(i), cl.now, func() (scm.Diff, error) { return diffOf("f", 6<<20), nil })
	}
	if len(c.m) != 2 || c.bytes > diffCacheBudget {
		t.Fatalf("entries %d bytes %d", len(c.m), c.bytes)
	}
	if _, ok := c.m[key(1)]; ok {
		t.Fatal("the oldest big entry stayed")
	}
	_, _ = c.do(context.Background(), key(9), cl.now, func() (scm.Diff, error) { return diffOf("f", diffCacheBudget+1), nil })
	if _, ok := c.m[key(9)]; ok {
		t.Fatal("a result over the budget was kept")
	}
}

func TestDiffCacheDoesNotKeepFailures(t *testing.T) {
	c, cl := &diffCache{}, &clock{t: time.Unix(1000, 0)}
	calls := 0
	_, err := c.do(context.Background(), key(1), cl.now, func() (scm.Diff, error) { calls++; return scm.Diff{}, errors.New("host down") })
	if err == nil {
		t.Fatal("no error")
	}
	if _, err := c.do(context.Background(), key(1), cl.now, func() (scm.Diff, error) { calls++; return diffOf("a", 1), nil }); err != nil || calls != 2 {
		t.Fatalf("calls %d err %v", calls, err)
	}
}

// Parallel misses of one key make one host call (run with -race).
func TestDiffCacheOneHostCallForParallelMisses(t *testing.T) {
	c, cl := &diffCache{}, &clock{t: time.Unix(1000, 0)}
	var calls atomic.Int32
	gate := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := c.do(context.Background(), key(1), cl.now, func() (scm.Diff, error) {
				calls.Add(1)
				<-gate
				return diffOf("a", 10), nil
			})
			if err != nil || len(d.Files) != 1 {
				t.Errorf("err %v files %d", err, len(d.Files))
			}
		}()
	}
	// Let the goroutines pile up behind the one in flight, then release it.
	for i := 0; i < 200 && calls.Load() == 0; i++ {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	close(gate)
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("host calls = %d, want 1", n)
	}
	// Different keys at once do not block each other.
	var wg2 sync.WaitGroup
	for i := 1; i <= 6; i++ {
		wg2.Add(1)
		go func(i int) {
			defer wg2.Done()
			_, _ = c.do(context.Background(), key(100+i), cl.now, func() (scm.Diff, error) { return diffOf("a", 1), nil })
		}(i)
	}
	wg2.Wait()
}

// A leader whose own context ends does not hand its cancellation to a waiter
// whose context is live: the waiter reads again. A waiter whose own context
// ends stops waiting at once.
func TestDiffCacheWaiterSurvivesLeaderCancel(t *testing.T) {
	c, cl := &diffCache{}, &clock{t: time.Unix(1000, 0)}
	gate, started := make(chan struct{}), make(chan struct{})
	leaderDone := make(chan error, 1)
	go func() {
		_, err := c.do(context.Background(), key(1), cl.now, func() (scm.Diff, error) {
			close(started)
			<-gate
			return scm.Diff{}, context.Canceled
		})
		leaderDone <- err
	}()
	<-started

	// A waiter with its own cancelled context returns at once.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.do(cctx, key(1), cl.now, func() (scm.Diff, error) { return diffOf("a", 1), nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter err = %v", err)
	}

	// A live waiter retries after the leader fails with a context error.
	res := make(chan error, 1)
	go func() {
		d, err := c.do(context.Background(), key(1), cl.now, func() (scm.Diff, error) { return diffOf("a", 1), nil })
		if err == nil && len(d.Files) != 1 {
			err = errors.New("no files")
		}
		res <- err
	}()
	time.Sleep(20 * time.Millisecond)
	close(gate)
	if err := <-res; err != nil {
		t.Fatalf("live waiter err = %v", err)
	}
	if err := <-leaderDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("leader err = %v", err)
	}
}
