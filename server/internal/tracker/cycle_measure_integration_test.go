package tracker_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// LAUN-307, decisions-T83: the team's cycle measure.
func TestTeamCycleMeasure(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	set := func(v string) (tracker.Team, error) {
		return e.svc.UpdateTeam(ctx, e.org, e.chen, "ORB", tracker.UpdateTeamInput{CycleMeasure: optString(v)})
	}
	count := func() int {
		return e.count(`SELECT count(*) FROM events WHERE type = 'team.updated' AND payload->'changes' ? 'cycleMeasure'`)
	}
	// The payload names the field and never the value.
	payload := func() map[string]any {
		var raw []byte
		if err := e.pool.QueryRow(ctx, `SELECT payload FROM events WHERE type = 'team.updated' AND payload->'changes' ? 'cycleMeasure'`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	tm, err := e.svc.UpdateTeam(ctx, e.org, e.chen, "ORB", tracker.UpdateTeamInput{})
	if err != nil || tm.CycleMeasure != "issues" {
		t.Fatalf("default measure %q, err %v; want issues", tm.CycleMeasure, err)
	}
	tm, err = set("points")
	if err != nil || tm.CycleMeasure != "points" {
		t.Fatalf("set points: %q, %v", tm.CycleMeasure, err)
	}
	if n := count(); n != 1 {
		t.Fatalf("%d events after a change, want 1", n)
	}
	p := payload()
	if len(p) != 3 || p["key"] != "ORB" || p["id"] == nil {
		t.Fatalf("payload keys %v: want id, key, changes", p)
	}
	if ch, _ := p["changes"].([]any); len(ch) != 1 || ch[0] != "cycleMeasure" {
		t.Fatalf("changes %v: want [cycleMeasure] (the name, not the value)", p["changes"])
	}
	if _, err = set("points"); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 1 {
		t.Fatalf("%d events after a no-op, want 1", n)
	}
	if _, err = set("hours"); err == nil {
		t.Fatal("hours accepted")
	}
	wantInvalid(t, err)
	_, err = e.svc.UpdateTeam(ctx, e.org, e.chen, "ORB", tracker.UpdateTeamInput{CycleMeasure: httpx.Opt[string]{Set: true, Null: true}})
	wantInvalid(t, err)
}

func wantInvalid(t *testing.T, err error) {
	t.Helper()
	var he *httpx.Error
	if !errors.As(err, &he) || he.Status != http.StatusBadRequest {
		t.Fatalf("error %v, want 400", err)
	}
}
