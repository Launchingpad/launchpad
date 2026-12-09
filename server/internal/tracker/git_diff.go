package tracker

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/httpx"
	"devops/internal/scm"
)

// The diff of a linked change request (LAUN-333, decisions-T55). It is read
// from the git host on demand with the connection's own token, never the
// viewer's, through the guarded client. The text is source code: it is held in
// memory for diffTTL and never stored, logged or put in an event.
const (
	diffTTL         = 60 * time.Second
	diffCacheLimit  = 8        // entries; the oldest goes first
	diffCacheBudget = 16 << 20 // bytes of path and patch text held in all
)

// ChangeRequestDiff is the answer of the diff route.
type ChangeRequestDiff struct {
	// URL is the page of the request on the git host (the link of the Changes
	// block); the web offers it when a file has no patch.
	URL       string         `json:"url"`
	HeadSHA   string         `json:"headSha"`
	Files     []scm.DiffFile `json:"files"`
	Truncated bool           `json:"truncated"`
}

type diffKey struct {
	org, link uuid.UUID
	sha       string
}

type diffEntry struct {
	at   time.Time
	size int
	diff scm.Diff
}

// diffCall is a host read in flight: parallel misses of one key wait for it
// instead of each asking the host.
type diffCall struct {
	done chan struct{}
	diff scm.Diff
	err  error
}

type diffCache struct {
	mu     sync.Mutex
	m      map[diffKey]diffEntry
	flight map[diffKey]*diffCall
	bytes  int
}

func diffSize(d scm.Diff) int {
	n := 0
	for _, f := range d.Files {
		n += len(f.Path) + 64
		if f.Patch != nil {
			n += len(*f.Patch)
		}
	}
	return n
}

// get returns a live entry. The caller holds c.mu.
func (c *diffCache) get(k diffKey, now time.Time) (scm.Diff, bool) {
	e, ok := c.m[k]
	if !ok {
		return scm.Diff{}, false
	}
	if now.Sub(e.at) >= diffTTL {
		c.drop(k)
		return scm.Diff{}, false
	}
	return e.diff, true
}

func (c *diffCache) drop(k diffKey) {
	if e, ok := c.m[k]; ok {
		c.bytes -= e.size
		delete(c.m, k)
	}
}

// put stores a result, first dropping the expired and then the oldest until
// the entry count and the byte budget hold. A result larger than the budget is
// not kept. The caller holds c.mu.
func (c *diffCache) put(k diffKey, d scm.Diff, now time.Time) {
	size := diffSize(d)
	if size > diffCacheBudget {
		return
	}
	if c.m == nil {
		c.m = map[diffKey]diffEntry{}
	}
	c.drop(k)
	for kk, e := range c.m {
		if now.Sub(e.at) >= diffTTL {
			c.drop(kk)
		}
	}
	for len(c.m) >= diffCacheLimit || c.bytes+size > diffCacheBudget {
		var oldest diffKey
		var at time.Time
		first := true
		for kk, e := range c.m {
			if first || e.at.Before(at) {
				oldest, at, first = kk, e.at, false
			}
		}
		if first {
			break
		}
		c.drop(oldest)
	}
	c.m[k] = diffEntry{at: now, size: size, diff: d}
	c.bytes += size
}

// do returns the cached diff of k, or runs fetch once for all callers that
// miss it at the same time and caches a success. A failure is not cached.
//
// A waiter stops waiting when its own ctx ends. The fetch runs under the
// leader's context, so when the leader fails only because ITS context ended
// (a closed browser tab) and a waiter's context is still live, the waiter
// reads again instead of taking the leader's cancellation as its own answer.
func (c *diffCache) do(ctx context.Context, k diffKey, now func() time.Time, fetch func() (scm.Diff, error)) (scm.Diff, error) {
	for {
		d, err, retry := c.doOnce(ctx, k, now, fetch)
		if !retry {
			return d, err
		}
	}
}

func (c *diffCache) doOnce(ctx context.Context, k diffKey, now func() time.Time, fetch func() (scm.Diff, error)) (d scm.Diff, err error, retry bool) {
	c.mu.Lock()
	if d, ok := c.get(k, now()); ok {
		c.mu.Unlock()
		return d, nil, false
	}
	if call, ok := c.flight[k]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
		case <-ctx.Done():
			return scm.Diff{}, ctx.Err(), false
		}
		if call.err != nil && ctx.Err() == nil &&
			(errors.Is(call.err, context.Canceled) || errors.Is(call.err, context.DeadlineExceeded)) {
			return scm.Diff{}, nil, true
		}
		return call.diff, call.err, false
	}
	call := &diffCall{done: make(chan struct{})}
	if c.flight == nil {
		c.flight = map[diffKey]*diffCall{}
	}
	c.flight[k] = call
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.flight, k)
		if call.err == nil && call.diff.Files != nil {
			c.put(k, call.diff, now())
		}
		c.mu.Unlock()
		close(call.done)
	}()
	call.err = errors.New("diff read did not finish") // kept if fetch panics
	call.diff, call.err = fetch()
	return call.diff, call.err, false
}

// GetChangeRequestDiff reads the diff of one change request of an issue. The
// issue is resolved under the caller's team access first (a hidden issue and a
// link of another issue are both 404, T20); only then is the host asked.
func (s *Service) GetChangeRequestDiff(ctx context.Context, org *auth.Org, issueRef string, linkID uuid.UUID) (ChangeRequestDiff, error) {
	issueID, err := resolveIssueID(ctx, s.q, org, issueRef)
	if err != nil {
		return ChangeRequestDiff{}, err
	}
	l, err := s.q.GetIssueMRLink(ctx, dbq.GetIssueMRLinkParams{OrgID: org.ID, IssueID: issueID, ID: linkID})
	if err != nil {
		return ChangeRequestDiff{}, notFound(err, "change request")
	}
	out := ChangeRequestDiff{URL: l.Url, HeadSHA: l.HeadSha}
	fetch := func() (scm.Diff, error) {
		client, _, err := s.openGitClient(ctx, org.ID, l.IntegrationID)
		if err != nil {
			return scm.Diff{}, err
		}
		dr, ok := client.(scm.DiffReader)
		if !ok {
			return scm.Diff{}, httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "this git host client cannot read a diff")
		}
		d, err := dr.ReadDiff(ctx, gitRepoRef(l.Provider, l.RepoKey, l.RepoPath), l.Number)
		if err != nil {
			return scm.Diff{}, hostCallError(err)
		}
		return d, nil
	}
	// A link with no head sha (a webhook that did not carry one) is not cached:
	// its key could not tell two heads apart. The cache sits after the
	// visibility check above, so a hit never shows a hidden issue.
	var d scm.Diff
	if l.HeadSha == "" {
		d, err = fetch()
	} else {
		d, err = s.diffs.do(ctx, diffKey{org: org.ID, link: l.ID, sha: l.HeadSha}, s.now, fetch)
	}
	if err != nil {
		return ChangeRequestDiff{}, err
	}
	out.Files, out.Truncated = d.Files, d.Truncated
	return out, nil
}
