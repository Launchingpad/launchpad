package api

import (
	"context"
	"sync"
	"testing"
	"time"

	"devops/internal/dbq"
	"devops/internal/events"
)

// LAUN-193: PATCH /orgs/{org} locked the org row FOR UPDATE and then emitted
// an event. events.Emit locks org_event_counters and then needs KEY SHARE on
// the org row, so any other event-emitting write in the org could deadlock
// with it. LockOrg now takes FOR NO KEY UPDATE. Mutant: FOR UPDATE in LockOrg
// makes this test fail with a 5xx or "collided".
func TestPatchOrg_RacesWithEventWriters(t *testing.T) {
	e := newEnv(t)
	iss := e.createIssue(e.chen, map[string]any{"title": "race"})
	patch := func(i int) func() (resp, error) {
		return func() (resp, error) {
			return e.request("PATCH", O, e.chen, map[string]any{"name": "Orbit " + string(rune('A'+i%20))})
		}
	}
	change := func(i int) func() (resp, error) {
		return func() (resp, error) {
			return e.request("PATCH", O+"/issues/"+iss.Identifier, e.chen,
				map[string]any{"state": []string{"Done", "Todo", "Backlog"}[i%3]})
		}
	}
	create := func(i int) func() (resp, error) {
		return func() (resp, error) {
			return e.request("POST", O+"/issues", e.chen, map[string]any{"title": "c"})
		}
	}
	// Many writers per round widen the window between the PATCH's org lock and
	// its own event: a writer must take the counter lock inside it.
	const writers = 8
	for i := 0; i < 40; i++ {
		other := change
		if i%2 == 1 {
			other = create
		}
		rs := make([]resp, writers+1)
		errs := make([]error, writers+1)
		var wg sync.WaitGroup
		for j := 0; j <= writers; j++ {
			wg.Add(1)
			go func(j int) {
				defer wg.Done()
				if j == 0 {
					rs[j], errs[j] = patch(i)()
					return
				}
				rs[j], errs[j] = other(i + j)()
			}(j)
		}
		wg.Wait()
		for j := range rs {
			if errs[j] != nil {
				t.Fatalf("transport: %v", errs[j])
			}
		}
		noCollision(t, "patch-org vs writers", rs...)
		if rs[0].status != 200 {
			t.Fatalf("round %d: PATCH /orgs got %d %s", i, rs[0].status, rs[0].body)
		}
	}
}

// TestLockOrg_DoesNotBlockEventInsert is the deterministic form of the race:
// A holds the org lock (as PATCH /orgs does) and then emits; B holds the event
// counter and inserts its event (the FK needs KEY SHARE on the org row). With
// FOR UPDATE this is a deadlock; with FOR NO KEY UPDATE both commit.
func TestLockOrg_DoesNotBlockEventInsert(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	txA, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer txA.Rollback(ctx)
	txB, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer txB.Rollback(ctx)
	qa, qb := dbq.New(txA), dbq.New(txB)

	if _, err := qa.LockOrg(ctx, e.orgID); err != nil {
		t.Fatal(err)
	}
	seq, err := qb.NextEventSeq(ctx, e.orgID) // B holds the counter row
	if err != nil {
		t.Fatal(err)
	}
	aDone := make(chan error, 1)
	go func() { // A now waits for the counter row
		_, err := events.Emit(ctx, qa, e.orgID, events.Event{Type: events.OrgUpdated, EntityType: "org", EntityID: e.orgID,
			Payload: map[string]any{"changes": []string{"name"}}}, events.ScopeOrg())
		aDone <- err
	}()
	time.Sleep(300 * time.Millisecond)
	bDone := make(chan error, 1)
	go func() { // B's FK check needs KEY SHARE on the org row
		_, err := txB.Exec(ctx, `INSERT INTO events (org_id, seq, type, entity_type, entity_id, payload, scope, team_ids)
			VALUES ($1, $2, $3, 'org', $1, '{}', 'org', '{}')`, e.orgID, seq, events.OrgUpdated)
		if err == nil {
			err = txB.Commit(ctx)
		}
		bDone <- err
	}()
	select {
	case err := <-bDone:
		if err != nil {
			t.Fatalf("B: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("B blocked on the org row")
	}
	if err := <-aDone; err != nil {
		t.Fatalf("A: %v", err)
	}
	if err := txA.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}
