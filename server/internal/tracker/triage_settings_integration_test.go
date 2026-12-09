package tracker_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/httpx"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// Triage settings (LAUN-283, decisions-T106). The rotation reads the service
// clock, which the tests set.

type triEnv struct {
	*cycEnv
	ana, ben uuid.UUID
}

// 2026-11-16 is a Monday.
var triMonday = time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)

func newTriEnv(t *testing.T) *triEnv {
	e := &triEnv{cycEnv: newCycEnv(t)}
	e.svc.SetClock(func() time.Time { return triMonday })
	e.ana = testdb.AddMember(t, e.pool, e.org.ID, "ana", "member")
	e.ben = testdb.AddMember(t, e.pool, e.org.ID, "ben", "member")
	return e
}

func (e *triEnv) set(in tracker.TriageSettingsInput) tracker.TriageSettings {
	e.t.Helper()
	s, err := e.svc.SetTriageSettings(context.Background(), e.org, e.chen, "ORB", in)
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *triEnv) invalid(in tracker.TriageSettingsInput) {
	e.t.Helper()
	_, err := e.svc.SetTriageSettings(context.Background(), e.org, e.chen, "ORB", in)
	he, ok := err.(*httpx.Error)
	if !ok || he.Code != httpx.CodeValidationFailed {
		e.t.Fatalf("error %v, want validation_failed", err)
	}
}

func (e *triEnv) mk(title, state string, pri *int) (tracker.Issue, error) {
	return e.svc.CreateIssue(context.Background(), e.org, e.chen, tracker.CreateIssueInput{Team: "ORB", Title: title, State: state, Priority: pri})
}

func (e *triEnv) lastPayload(typ string) map[string]any {
	e.t.Helper()
	var raw json.RawMessage
	if err := e.pool.QueryRow(context.Background(), `SELECT payload FROM events WHERE type = $1 ORDER BY seq DESC LIMIT 1`, typ).Scan(&raw); err != nil {
		e.t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		e.t.Fatal(err)
	}
	return m
}

func dutyIDs(s tracker.TriageSettings) []uuid.UUID {
	ids := []uuid.UUID{}
	for _, d := range s.Duty {
		ids = append(ids, d.UserID)
	}
	return ids
}

func TestTriageSettings_DefaultsAndSettingsValidation(t *testing.T) {
	e := newTriEnv(t)
	s, err := e.svc.GetTriageSettings(context.Background(), e.org, "ORB")
	if err != nil {
		t.Fatal(err)
	}
	if !s.Enabled || s.RequirePriority || s.Mode != "none" || s.Rotation != "none" || len(s.Duty) != 0 || s.Duty == nil || s.OnDuty == nil {
		t.Fatalf("defaults: %+v", s)
	}
	team, _ := e.svc.GetTeam(context.Background(), e.org, "ORB")
	if !team.TriageEnabled || team.TriageRequirePriority {
		t.Fatal("the team defaults are not Triage on, priority not required")
	}
	e.invalid(tracker.TriageSettingsInput{Mode: ptr("loud")})
	e.invalid(tracker.TriageSettingsInput{Rotation: ptr("hour")})
	e.invalid(tracker.TriageSettingsInput{Duty: &[]uuid.UUID{e.ana, e.ana}})
	e.invalid(tracker.TriageSettingsInput{Duty: &[]uuid.UUID{uuid.New()}}) // not a member

	// A user of ANOTHER org is a 400 body reference (AGENTS.md).
	o2, err := e.q.InsertOrg(context.Background(), dbq.InsertOrgParams{Slug: "other", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	stranger := testdb.AddMember(t, e.pool, o2.ID, "stranger", "member")
	e.invalid(tracker.TriageSettingsInput{Duty: &[]uuid.UUID{stranger}})
	// A deactivated user is refused.
	e.exec(`UPDATE users SET deactivated_at = now() WHERE id = $1`, e.ben)
	e.invalid(tracker.TriageSettingsInput{Duty: &[]uuid.UUID{e.ben}})
	e.exec(`UPDATE users SET deactivated_at = NULL WHERE id = $1`, e.ben)
	// A member who does not see the team is refused.
	hidden := testdb.AddMember(t, e.pool, e.org.ID, "hid", "member")
	e.exec(`UPDATE org_members SET team_access = 'selected' WHERE org_id = $1 AND user_id = $2`, e.org.ID, hidden)
	e.invalid(tracker.TriageSettingsInput{Duty: &[]uuid.UUID{hidden}})
	// An agent may be on duty.
	claude, err := e.q.GetUserByUsername(context.Background(), "claude")
	if err != nil {
		t.Fatal(err)
	}
	e.set(tracker.TriageSettingsInput{Duty: &[]uuid.UUID{claude.ID, e.ana}})

	// Cross-org team: a 404 for the other org's key.
	if _, err := e.svc.GetTriageSettings(context.Background(), e.org, "NOPE"); err == nil {
		t.Fatal("an unknown team must be 404")
	} else if he, ok := err.(*httpx.Error); !ok || he.Status != 404 {
		t.Fatalf("error %v, want 404", err)
	}
	other := &auth.Org{ID: o2.ID, Slug: o2.Slug, Role: "admin", Access: auth.TeamAccess{All: true}}
	if _, err := e.svc.GetTriageSettings(context.Background(), other, "ORB"); err == nil {
		t.Fatal("another org's team must be 404")
	}
	if _, err := e.svc.SetTriageSettings(context.Background(), other, e.chen, "ORB", tracker.TriageSettingsInput{Enabled: ptr(false)}); err == nil {
		t.Fatal("another org's team must be 404 on write")
	}
	// A restricted viewer who cannot see the team: 404, never 403 (T20 #14).
	blind := &auth.Org{ID: e.org.ID, Slug: e.org.Slug, Role: "member", Access: auth.TeamAccess{All: false}}
	if _, err := e.svc.GetTriageSettings(context.Background(), blind, "ORB"); err == nil {
		t.Fatal("a hidden team must be 404")
	} else if he, ok := err.(*httpx.Error); !ok || he.Status != 404 {
		t.Fatalf("hidden team error %v, want 404", err)
	}
}

func TestTriageSettings_EventOnChangeOnly(t *testing.T) {
	e := newTriEnv(t)
	e.exec(`DELETE FROM events`)
	e.set(tracker.TriageSettingsInput{Mode: ptr("notify"), Duty: &[]uuid.UUID{e.ana}})
	if n := e.count(`SELECT count(*) FROM events WHERE type = 'team.updated'`); n != 1 {
		t.Fatalf("a change wrote %d events, want 1", n)
	}
	p := e.lastPayload("team.updated")
	changes, _ := p["changes"].([]any)
	if len(changes) != 2 || changes[0] != "mode" || changes[1] != "duty" {
		t.Fatalf("payload %v", p)
	}
	if _, leaked := p["duty"]; leaked {
		t.Fatal("the payload names the duty list")
	}
	e.exec(`DELETE FROM events`)
	e.set(tracker.TriageSettingsInput{Mode: ptr("notify"), Duty: &[]uuid.UUID{e.ana}}) // the same: no event
	e.set(tracker.TriageSettingsInput{})                                               // empty body: no event
	if n := e.count(`SELECT count(*) FROM events`); n != 0 {
		t.Fatalf("a no-op PUT wrote %d events", n)
	}
	// Duty only (the on-call tool).
	e.set(tracker.TriageSettingsInput{Duty: &[]uuid.UUID{e.ben, e.ana}})
	s, _ := e.svc.GetTriageSettings(context.Background(), e.org, "ORB")
	if s.Mode != "notify" || !slices.Equal(dutyIDs(s), []uuid.UUID{e.ben, e.ana}) {
		t.Fatalf("a duty-only PUT changed the rest or lost the order: %+v", s)
	}
}

func TestTriageSettings_SwitchOff(t *testing.T) {
	e := newTriEnv(t)
	in, err := e.mk("in triage", "Triage", nil)
	if err != nil {
		t.Fatal(err)
	}
	bl, err := e.mk("backlog", "Backlog", nil)
	if err != nil {
		t.Fatal(err)
	}
	e.set(tracker.TriageSettingsInput{Enabled: ptr(false)})
	if _, err := e.mk("new", "Triage", nil); err == nil {
		t.Fatal("an issue was created in Triage while it is off")
	} else if he, ok := err.(*httpx.Error); !ok || he.Code != httpx.CodeValidationFailed {
		t.Fatalf("error %v, want validation_failed", err)
	}
	_, err = e.svc.UpdateIssue(context.Background(), e.org, e.chen, bl.ID.String(), tracker.UpdateIssueInput{State: httpx.Opt[string]{Set: true, V: "Triage"}})
	if he, ok := err.(*httpx.Error); !ok || he.Code != httpx.CodeValidationFailed {
		t.Fatalf("move into Triage while off: %v", err)
	}
	// An issue already in Triage stays and can leave.
	if _, err := e.svc.UpdateIssue(context.Background(), e.org, e.chen, in.ID.String(), tracker.UpdateIssueInput{State: httpx.Opt[string]{Set: true, V: "Todo"}}); err != nil {
		t.Fatal(err)
	}
	// On again: it works.
	e.set(tracker.TriageSettingsInput{Enabled: ptr(true)})
	if _, err := e.mk("again", "Triage", nil); err != nil {
		t.Fatal(err)
	}
}

func TestTriageSettings_CannotSwitchOffWithTriageDefault(t *testing.T) {
	e := newTriEnv(t)
	e.exec(`UPDATE teams SET default_state_id = (SELECT id FROM workflow_states WHERE team_id = teams.id AND type = 'triage' LIMIT 1) WHERE id = $1`, e.team.ID)
	e.invalid(tracker.TriageSettingsInput{Enabled: ptr(false)})
}

func TestTriageSettings_RequirePriority(t *testing.T) {
	e := newTriEnv(t)
	e.set(tracker.TriageSettingsInput{RequirePriority: ptr(true)})
	is, err := e.mk("needs a priority", "Triage", nil) // creating in Triage is allowed
	if err != nil {
		t.Fatal(err)
	}
	upd := func(in tracker.UpdateIssueInput) error {
		_, err := e.svc.UpdateIssue(context.Background(), e.org, e.chen, is.ID.String(), in)
		return err
	}
	to := func(st string) tracker.UpdateIssueInput {
		return tracker.UpdateIssueInput{State: httpx.Opt[string]{Set: true, V: st}}
	}
	err = upd(to("Todo"))
	if he, ok := err.(*httpx.Error); !ok || he.Code != httpx.CodeValidationFailed {
		t.Fatalf("accept without a priority: %v, want validation_failed", err)
	}
	// Priority 0 in the same request does not count.
	in := to("Todo")
	in.Priority = httpx.Opt[int]{Set: true, V: 0}
	if err := upd(in); err == nil {
		t.Fatal("priority 0 passed the gate")
	}
	// A priority in the same request does.
	in = to("Todo")
	in.Priority = httpx.Opt[int]{Set: true, V: 2}
	if err := upd(in); err != nil {
		t.Fatal(err)
	}
	// Moving within Triage-type states or out of a non-Triage state is never gated.
	is2, _ := e.mk("backlog", "Backlog", nil)
	if _, err := e.svc.UpdateIssue(context.Background(), e.org, e.chen, is2.ID.String(), to("Todo")); err != nil {
		t.Fatal(err)
	}
	// Decline, duplicate and cancel are never gated (decisions-T106 #3): a move to a
	// completed or canceled state needs no priority.
	for _, dest := range []string{"Canceled", "Done"} {
		x, _ := e.mk("to "+dest, "Triage", nil)
		if _, err := e.svc.UpdateIssue(context.Background(), e.org, e.chen, x.ID.String(), to(dest)); err != nil {
			t.Fatalf("move to %s was gated: %v", dest, err)
		}
	}
	// An issue that already has a priority leaves freely.
	p := 3
	is3, _ := e.mk("has priority", "Triage", &p)
	if _, err := e.svc.UpdateIssue(context.Background(), e.org, e.chen, is3.ID.String(), to("Backlog")); err != nil {
		t.Fatal(err)
	}
}

func TestTriageSettings_AssignModeWithRotation(t *testing.T) {
	e := newTriEnv(t)
	e.set(tracker.TriageSettingsInput{Mode: ptr("assign"), Rotation: ptr("week"), Duty: &[]uuid.UUID{e.ana, e.ben}})
	s, _ := e.svc.GetTriageSettings(context.Background(), e.org, "ORB")
	if len(s.OnDuty) != 1 {
		t.Fatalf("week rotation: %v on duty", s.OnDuty)
	}
	week1 := s.OnDuty[0]
	is, err := e.mk("t1", "Triage", nil)
	if err != nil {
		t.Fatal(err)
	}
	if is.Assignee == nil || is.Assignee.ID != week1 {
		t.Fatalf("assignee %+v, want the person on duty %s", is.Assignee, week1)
	}
	// An explicit assignee wins.
	exp, err := e.svc.CreateIssue(context.Background(), e.org, e.chen, tracker.CreateIssueInput{Team: "ORB", Title: "t2", State: "Triage", Assignee: "chen"})
	if err != nil || exp.Assignee == nil || exp.Assignee.Username != "chen" {
		t.Fatalf("explicit assignee lost: %+v %v", exp.Assignee, err)
	}
	// Backlog issues are not touched.
	bl, _ := e.mk("t3", "Backlog", nil)
	if bl.Assignee != nil {
		t.Fatal("a Backlog issue was auto-assigned")
	}
	// A week later (injected clock) the other person is on duty.
	e.svc.SetClock(func() time.Time { return triMonday.AddDate(0, 0, 7) })
	is2, _ := e.mk("t4", "Triage", nil)
	if is2.Assignee == nil || is2.Assignee.ID == week1 {
		t.Fatalf("the rotation did not move: %+v", is2.Assignee)
	}
	// A move into Triage assigns when nobody is assigned.
	mv, _ := e.mk("t5", "Backlog", nil)
	got, err := e.svc.UpdateIssue(context.Background(), e.org, e.chen, mv.ID.String(), tracker.UpdateIssueInput{State: httpx.Opt[string]{Set: true, V: "Triage"}})
	if err != nil || got.Assignee == nil || got.Assignee.ID != is2.Assignee.ID {
		t.Fatalf("move into Triage: %+v %v", got.Assignee, err)
	}
	// The assignment is in the event and the history.
	if p := e.lastPayload("issue.updated"); p["assigneeId"] != got.Assignee.ID.String() {
		t.Fatalf("event payload %v", p)
	}
	// A deactivated person on duty is skipped.
	e.exec(`UPDATE users SET deactivated_at = now() WHERE id = $1`, is2.Assignee.ID)
	is3, _ := e.mk("t6", "Triage", nil)
	if is3.Assignee == nil || is3.Assignee.ID == is2.Assignee.ID {
		t.Fatalf("a deactivated person was assigned: %+v", is3.Assignee)
	}
}

func TestTriageSettings_NotifyModePayload(t *testing.T) {
	e := newTriEnv(t)
	e.set(tracker.TriageSettingsInput{Mode: ptr("notify"), Duty: &[]uuid.UUID{e.ana, e.ben}}) // rotation none: both
	e.exec(`DELETE FROM events`)
	if _, err := e.mk("n1", "Triage", nil); err != nil {
		t.Fatal(err)
	}
	p := e.lastPayload("issue.created")
	ids, _ := p["triageOnDuty"].([]any)
	if len(ids) != 2 || ids[0] != e.ana.String() || ids[1] != e.ben.String() {
		t.Fatalf("payload %v", p)
	}
	if p["assigneeId"] != nil {
		t.Fatal("notify mode assigned the issue")
	}
	e.exec(`DELETE FROM events`)
	if _, err := e.mk("n2", "Backlog", nil); err != nil {
		t.Fatal(err)
	}
	if _, has := e.lastPayload("issue.created")["triageOnDuty"]; has {
		t.Fatal("a Backlog issue names people on duty")
	}
}

// F4: a person who is no longer eligible stays in the list, flagged, and does not
// make every later PUT fail. Only NEW ids are checked.
func TestTriageSettings_IneligibleStaysAndFlagged(t *testing.T) {
	e := newTriEnv(t)
	e.set(tracker.TriageSettingsInput{Mode: ptr("notify"), Duty: &[]uuid.UUID{e.ana, e.ben}})
	e.exec(`UPDATE users SET deactivated_at = now() WHERE id = $1`, e.ben)
	s, _ := e.svc.GetTriageSettings(context.Background(), e.org, "ORB")
	if len(s.Duty) != 2 || !s.Duty[0].Eligible || s.Duty[1].Eligible || len(s.OnDuty) != 1 || s.OnDuty[0] != e.ana {
		t.Fatalf("flags: %+v", s)
	}
	// Any later PUT that keeps ben works; a new bad id still fails.
	e.set(tracker.TriageSettingsInput{Rotation: ptr("day")})
	e.set(tracker.TriageSettingsInput{Duty: &[]uuid.UUID{e.ben, e.ana}})
	e.invalid(tracker.TriageSettingsInput{Duty: &[]uuid.UUID{e.ben, e.ana, uuid.New()}})
	// Removing the ineligible person works.
	s = e.set(tracker.TriageSettingsInput{Duty: &[]uuid.UUID{e.ana}})
	if len(s.Duty) != 1 {
		t.Fatalf("duty %+v", s.Duty)
	}
}

// F6: a Triage default state is refused while Triage is off.
func TestTriageSettings_DefaultStateRefusedWhileOff(t *testing.T) {
	e := newTriEnv(t)
	e.set(tracker.TriageSettingsInput{Enabled: ptr(false)})
	var triageID uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM workflow_states WHERE team_id = $1 AND type = 'triage' LIMIT 1`, e.team.ID).Scan(&triageID); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.UpdateTeam(context.Background(), e.org, e.chen, "ORB", tracker.UpdateTeamInput{DefaultStateID: httpx.Opt[uuid.UUID]{Set: true, V: triageID}})
	if he, ok := err.(*httpx.Error); !ok || he.Code != httpx.CodeValidationFailed {
		t.Fatalf("error %v, want validation_failed", err)
	}
	e.set(tracker.TriageSettingsInput{Enabled: ptr(true)})
	if _, err := e.svc.UpdateTeam(context.Background(), e.org, e.chen, "ORB", tracker.UpdateTeamInput{DefaultStateID: httpx.Opt[uuid.UUID]{Set: true, V: triageID}}); err != nil {
		t.Fatal(err)
	}
}

// F2: the duty fill is the system's change: no actor, source system. A caller's
// own assignee wins and gets the caller's row.
func TestTriageSettings_DutyFillIsSystemActivity(t *testing.T) {
	e := newTriEnv(t)
	e.set(tracker.TriageSettingsInput{Mode: ptr("assign"), Duty: &[]uuid.UUID{e.ana}})
	mv, _ := e.mk("m", "Backlog", nil)
	if _, err := e.svc.UpdateIssue(context.Background(), e.org, e.chen, mv.ID.String(), tracker.UpdateIssueInput{State: httpx.Opt[string]{Set: true, V: "Triage"}}); err != nil {
		t.Fatal(err)
	}
	var src string
	var actor *uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT source, actor_id FROM issue_activity WHERE issue_id = $1 AND kind = 'assignee'`, mv.ID).Scan(&src, &actor); err != nil {
		t.Fatal(err)
	}
	if src != "system" || actor != nil {
		t.Fatalf("duty fill activity source=%s actor=%v", src, actor)
	}
}
