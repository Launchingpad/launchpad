package notify_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"devops/internal/events"
	"devops/internal/httpx"
	"devops/internal/notify"
	"devops/internal/tracker"
)

// Pulse (LAUN-296, docs/internal/decisions-T87-pulse.md): the job, the consumer
// and the summary. Every time is injected; nothing reads the wall clock. The
// org zone is UTC, so the due time is 08:00 UTC on a weekday.

func (w *world) pulseJob(now time.Time) tracker.PulseRun {
	w.t.Helper()
	r, err := w.svc.RunPulse(context.Background(), now)
	if err != nil {
		w.t.Fatalf("RunPulse: %v", err)
	}
	return r
}

func (w *world) pulseEvents() int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE type = $1`, events.PulseDue).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func (w *world) setDefault(cadence string) {
	w.t.Helper()
	if _, err := w.svc.SetPulseDefault(context.Background(), w.org, w.user["chen"], tracker.PutPulseDefaultInput{Cadence: &cadence}); err != nil {
		w.t.Fatalf("SetPulseDefault: %v", err)
	}
}

func (w *world) setCadence(user, cadence string) {
	w.t.Helper()
	c := cadence
	in := tracker.PutPulseSettingsInput{}
	in.Cadence.Set, in.Cadence.V = true, c
	if _, err := w.svc.PutPulseSettings(context.Background(), w.org, w.user[user], in); err != nil {
		w.t.Fatalf("PutPulseSettings: %v", err)
	}
}

// summaries lists "user:updates/projects" of the pulse_summary rows.
func (w *world) summaries() []string {
	w.t.Helper()
	rs, err := w.pool.Query(context.Background(), `SELECT u.username, (n.data->>'updates')::int, (n.data->>'projects')::int, n.dedupe_key
		FROM notifications n JOIN users u ON u.id = n.recipient_id WHERE n.kind = 'pulse_summary' ORDER BY u.username, n.created_at`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rs.Close()
	var out []string
	for rs.Next() {
		var name, key string
		var u, p int
		if err := rs.Scan(&name, &u, &p, &key); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, name+":"+strconv.Itoa(u)+"/"+strconv.Itoa(p))
	}
	return out
}

func wantList(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

// One event per due time: the first run only stores the time; a repeat, a
// restart and a later hour of the same day emit nothing; the weekend still
// belongs to Friday; a Monday event carries the weekly window.
func TestPulseJob_OncePerDueTime_RestartSafe(t *testing.T) {
	w := newWorld(t)
	// Wed 2026-11-04.
	if r := w.pulseJob(utc(2026, 11, 4, 12, 0)); r.Emitted != 0 || w.pulseEvents() != 0 {
		t.Fatalf("first run: %+v", r)
	}
	if r := w.pulseJob(utc(2026, 11, 4, 20, 0)); r.Emitted != 0 {
		t.Fatalf("same due time: %+v", r)
	}
	if r := w.pulseJob(utc(2026, 11, 5, 7, 59)); r.Emitted != 0 {
		t.Fatalf("before the next due time: %+v", r)
	}
	if r := w.pulseJob(utc(2026, 11, 5, 8, 0)); r.Emitted != 1 {
		t.Fatalf("Thursday 08:00: %+v", r)
	}
	if r := w.pulseJob(utc(2026, 11, 5, 8, 0)); r.Emitted != 0 {
		t.Fatalf("repeat: %+v", r)
	}
	if got, err := tracker.New(w.pool).RunPulse(context.Background(), utc(2026, 11, 5, 15, 0)); err != nil || got.Emitted != 0 {
		t.Fatalf("restart: %+v %v", got, err)
	}
	// Friday emits; the weekend emits nothing (Friday's time was handled); Monday emits.
	if r := w.pulseJob(utc(2026, 11, 6, 9, 0)); r.Emitted != 1 {
		t.Fatalf("Friday: %+v", r)
	}
	if r := w.pulseJob(utc(2026, 11, 8, 12, 0)); r.Emitted != 0 {
		t.Fatalf("Sunday: %+v", r)
	}
	if r := w.pulseJob(utc(2026, 11, 9, 8, 30)); r.Emitted != 1 {
		t.Fatalf("Monday: %+v", r)
	}
	var friday, monday string
	rs, err := w.pool.Query(context.Background(), `SELECT payload::text FROM events WHERE type = $1 ORDER BY seq`, events.PulseDue)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for rs.Next() {
		var p string
		if err := rs.Scan(&p); err != nil {
			t.Fatal(err)
		}
		all = append(all, p)
	}
	rs.Close()
	friday, monday = all[1], all[2]
	if want := `{"dueAt": "2026-11-06T08:00:00Z", "dailySince": "2026-11-05T08:00:00Z"}`; friday != want {
		t.Fatalf("friday payload %s", friday)
	}
	if want := `{"dueAt": "2026-11-09T08:00:00Z", "dailySince": "2026-11-06T08:00:00Z", "weeklySince": "2026-11-02T08:00:00Z"}`; monday != want {
		t.Fatalf("monday payload %s", monday)
	}
}

// The org time zone decides the due hour: 08:00 in Europe/London is 08:00 UTC
// in winter and 07:00 UTC in summer.
func TestPulseJob_OrgZoneAndDST(t *testing.T) {
	w := newWorld(t)
	w.exec(`UPDATE orgs SET time_zone = 'Europe/London' WHERE id = $1`, w.org.ID)
	w.pulseJob(utc(2026, 7, 7, 12, 0)) // Tuesday, stores the due time
	if r := w.pulseJob(utc(2026, 7, 8, 6, 59)); r.Emitted != 0 {
		t.Fatalf("before 07:00 UTC in summer: %+v", r)
	}
	if r := w.pulseJob(utc(2026, 7, 8, 7, 0)); r.Emitted != 1 {
		t.Fatalf("07:00 UTC in summer: %+v", r)
	}
}

func (w *world) updateAt(p tracker.Project, by string, at time.Time) {
	w.t.Helper()
	u, err := w.svc.CreateProjectUpdate(context.Background(), w.org, w.user[by], p.ID, tracker.CreateProjectUpdateInput{Health: "on_track", Body: "x"})
	if err != nil {
		w.t.Fatal(err)
	}
	w.exec(`UPDATE project_updates SET created_at = $2 WHERE id = $1`, u.ID, at)
}

// The summary: one per person per period; counts of the projects the person
// follows or leads, by others, that the person sees; weekdays on every due
// time, mondays on the Monday one; nobody else and nothing when there is no update.
func TestPulseSummary_Consumer(t *testing.T) {
	w := newWorld(t)
	w.setDefault("weekdays")
	w.setCadence("carol", "mondays")
	w.setCadence("bob", "never")

	alpha := w.mkProject("Alpha")
	beta := w.mkProject("Beta")
	w.follow("alice", alpha, notify.ProjectFollowInput{})
	w.follow("carol", alpha, notify.ProjectFollowInput{})
	w.follow("bob", alpha, notify.ProjectFollowInput{})
	w.follow("alice", beta, notify.ProjectFollowInput{Updates: bp(false)}) // the updates choice is off
	if _, err := w.svc.UpdateProject(context.Background(), w.org, w.user["chen"], beta.ID, tracker.UpdateProjectInput{Lead: httpx.Opt[string]{Set: true, V: "alice"}}); err != nil {
		t.Fatal(err)
	}

	w.pulseJob(utc(2026, 11, 4, 12, 0))
	w.updateAt(alpha, "chen", utc(2026, 11, 5, 15, 0))
	w.updateAt(alpha, "alice", utc(2026, 11, 5, 16, 0)) // by alice: not in her own summary
	w.updateAt(beta, "chen", utc(2026, 11, 5, 17, 0))   // alice leads beta
	w.pulseJob(utc(2026, 11, 6, 8, 0))                  // Friday
	w.run()
	// alice: chen's alpha update and chen's beta update (she leads it); carol and bob: none (mondays, never).
	wantList(t, w.summaries(), "alice:2/2")

	// A second pass and a replayed event make nothing.
	w.run()
	w.exec(`UPDATE notification_cursors SET last_seq = 0`)
	w.run()
	wantList(t, w.summaries(), "alice:2/2")

	// Monday: the weekly window holds all of Thursday's updates; carol gets hers.
	// alice (weekdays) has none since Friday 08:00: no row.
	w.pulseJob(utc(2026, 11, 9, 8, 0))
	w.run()
	wantList(t, w.summaries(), "alice:2/2", "carol:2/1")
	if rs := w.rows(w.org.ID); len(rs) == 0 {
		t.Fatal("no rows")
	}
	// The default is inbox on, email off.
	var inbox, email int
	if err := w.pool.QueryRow(context.Background(), `SELECT count(*) FILTER (WHERE inbox), (SELECT count(*) FROM notification_emails) FROM notifications WHERE kind = 'pulse_summary'`).Scan(&inbox, &email); err != nil {
		t.Fatal(err)
	}
	if inbox != 2 || email != 0 {
		t.Fatalf("inbox %d email %d", inbox, email)
	}
	// The row holds counts and times only.
	var data string
	if err := w.pool.QueryRow(context.Background(), `SELECT data::text FROM notifications WHERE kind = 'pulse_summary' LIMIT 1`).Scan(&data); err != nil {
		t.Fatal(err)
	}
	if len(data) > 200 {
		t.Fatalf("data too long: %s", data)
	}
}

// With email on for the kind, the summary has an outbox row.
func TestPulseSummary_EmailWhenOn(t *testing.T) {
	w := newWorld(t)
	w.setDefault("weekdays")
	alpha := w.mkProject("Alpha")
	w.follow("alice", alpha, notify.ProjectFollowInput{})
	w.exec(`INSERT INTO notification_settings (org_id, user_id, event, email) VALUES ($1, $2, 'pulse_summary', 'on')`, w.org.ID, w.user["alice"].UserID)
	w.pulseJob(utc(2026, 11, 4, 12, 0))
	w.updateAt(alpha, "chen", utc(2026, 11, 5, 15, 0))
	w.pulseJob(utc(2026, 11, 6, 8, 0))
	w.run()
	var n int
	if err := w.pool.QueryRow(context.Background(), `SELECT count(*) FROM notification_emails e JOIN notifications n ON n.id = e.notification_id WHERE n.kind = 'pulse_summary'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("outbox rows %d", n)
	}
}

// A member who cannot see the project gets no count of it; an agent gets nothing.
func TestPulseSummary_TeamAccessAndAgents(t *testing.T) {
	w := newWorld(t)
	w.setDefault("weekdays")
	if _, err := w.svc.CreateTeam(context.Background(), w.org, w.user["chen"], tracker.TeamInput{Key: "HID", Name: "Hidden"}); err != nil {
		t.Fatal(err)
	}
	secret := w.mkProject("Secret", "HID")
	w.follow("alice", secret, notify.ProjectFollowInput{})
	w.follow("bob", secret, notify.ProjectFollowInput{})
	w.restrict("alice") // no team: cannot see Secret (the follow row stays)
	w.exec(`UPDATE org_members SET team_access = 'all' WHERE org_id = $1 AND user_id = $2`, w.org.ID, w.user["claude"].UserID)
	w.exec(`INSERT INTO project_follows (org_id, user_id, project_id) VALUES ($1, $2, $3)`, w.org.ID, w.user["claude"].UserID, secret.ID)
	w.pulseJob(utc(2026, 11, 4, 12, 0))
	w.updateAt(secret, "chen", utc(2026, 11, 5, 15, 0))
	w.pulseJob(utc(2026, 11, 6, 8, 0))
	w.run()
	wantList(t, w.summaries(), "bob:1/1")
}

// The summary reaches the inbox with its counts and goes out as one mail that
// names no project and holds no update text.
func TestPulseSummary_InboxItemAndMail(t *testing.T) {
	sw := newSWorld(t)
	sw.setDefault("weekdays")
	p := sw.mkProject("TOPSECRETPROJECT")
	sw.follow("alice", p, notify.ProjectFollowInput{})
	sw.exec(`INSERT INTO notification_settings (org_id, user_id, event, email) VALUES ($1, $2, 'pulse_summary', 'on')`, sw.org.ID, sw.user["alice"].UserID)
	sw.pulseJob(utc(2026, 11, 4, 12, 0))
	sw.updateAt(p, "chen", utc(2026, 11, 5, 15, 0))
	sw.pulseJob(utc(2026, 11, 6, 8, 0))
	sw.run()
	res := sw.send()
	if res.Mails != 1 {
		t.Fatalf("send %+v", res)
	}
	msgs := sw.m.sent()
	if len(msgs) != 1 || msgs[0].To != "alice@example.test" {
		t.Fatalf("mail %+v", msgs)
	}
	m := msgs[0]
	if m.Subject != "Pulse: your daily summary" || !strings.Contains(m.Text, "There was 1 project update since the last summary from 1 project you follow or lead.") ||
		!strings.Contains(m.Text, testBase+"/orbit/pulse") || strings.Contains(m.Text, "TOPSECRETPROJECT") || strings.Contains(m.HTML, "TOPSECRETPROJECT") ||
		!strings.Contains(m.Headers["List-Unsubscribe"], "/api/v1/notifications/unsubscribe/") {
		t.Fatalf("mail %+v", m)
	}
	page, err := notify.New(sw.pool).ListInbox(context.Background(), sw.org, sw.user["alice"].UserID, notify.InboxQuery{})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, it := range page.Items {
		if it.Kind == "pulse_summary" {
			found = true
			if it.Issue != nil || it.Project != nil || it.Data.Updates == nil || *it.Data.Updates != 1 || it.Data.Projects == nil || *it.Data.Projects != 1 || it.Data.Weekly == nil || *it.Data.Weekly {
				t.Fatalf("item %+v", it)
			}
		}
	}
	if !found {
		t.Fatalf("no pulse_summary in the inbox: %+v", page.Items)
	}
}

// Migration 0192 keeps the CHECKs of 0177 (reminder, project_follow,
// change_request, document_id) and adds pulse_summary:
// a notification row of EVERY kind and target shape must be accepted, and the
// shapes that are wrong must be refused. A later migration that rewrites the lists must keep this test green.
func TestNotifications_EveryKindIsAccepted(t *testing.T) {
	w := newWorld(t)
	is := w.createIssue("chen", tracker.CreateIssueInput{})
	p := w.mkProject("Kinds")
	doc, err := w.svc.CreateDocument(context.Background(), w.org, w.user["chen"], tracker.CreateDocumentInput{Title: "Doc"})
	if err != nil {
		t.Fatal(err)
	}
	ins := func(kind string, issue, project, document any) error {
		_, err := w.pool.Exec(context.Background(), `INSERT INTO notifications (org_id, recipient_id, kind, issue_id, project_id, document_id, dedupe_key, inbox)
			VALUES ($1, $2, $3, $4, $5, $6, gen_random_uuid()::text, true)`, w.org.ID, w.user["alice"].UserID, kind, issue, project, document)
		return err
	}
	for _, k := range []string{"assigned", "state_change", "comment", "mention", "new_issue", "change_request"} {
		if err := ins(k, is.ID, nil, nil); err != nil {
			t.Errorf("%s with an issue: %v", k, err)
		}
	}
	for name, args := range map[string][4]any{
		"project_update_due":        {"project_update_due", nil, p.ID, nil},
		"project_follow (project)":  {"project_follow", nil, p.ID, nil},
		"project_follow (+issue)":   {"project_follow", is.ID, p.ID, nil},
		"reminder (issue)":          {"reminder", is.ID, nil, nil},
		"reminder (project)":        {"reminder", nil, p.ID, nil},
		"reminder (document only)":  {"reminder", nil, nil, doc.ID},
		"pulse_summary (no target)": {"pulse_summary", nil, nil, nil},
	} {
		if err := ins(args[0].(string), args[1], args[2], args[3]); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, args := range map[string][4]any{
		"pulse_summary with an issue":   {"pulse_summary", is.ID, nil, nil},
		"pulse_summary with a document": {"pulse_summary", nil, nil, doc.ID},
		"reminder with no target":       {"reminder", nil, nil, nil},
		"assigned with a document":      {"assigned", nil, nil, doc.ID},
		"unknown kind":                  {"nope", is.ID, nil, nil},
	} {
		if err := ins(args[0].(string), args[1], args[2], args[3]); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// LAUN-367: the org's summary hour moves the due time (decisions-T140 #8).
func TestPulseJob_DueHour(t *testing.T) {
	w := newWorld(t)
	hour := 17
	if _, err := w.svc.SetPulseDefault(context.Background(), w.org, w.user["chen"], tracker.PutPulseDefaultInput{DueHour: &hour}); err != nil {
		t.Fatal(err)
	}
	// Wed 2026-11-04 12:00: the latest due time is Tuesday 17:00; stored, nothing emitted.
	if r := w.pulseJob(utc(2026, 11, 4, 12, 0)); r.Emitted != 0 {
		t.Fatalf("first run: %+v", r)
	}
	// 08:00 is no longer a due time.
	if r := w.pulseJob(utc(2026, 11, 4, 16, 59)); r.Emitted != 0 {
		t.Fatalf("before 17:00: %+v", r)
	}
	if r := w.pulseJob(utc(2026, 11, 4, 17, 0)); r.Emitted != 1 {
		t.Fatalf("17:00: %+v", r)
	}
	if r := w.pulseJob(utc(2026, 11, 4, 17, 0)); r.Emitted != 0 {
		t.Fatalf("repeat: %+v", r)
	}
	var payload string
	if err := w.pool.QueryRow(context.Background(), `SELECT payload::text FROM events WHERE type = $1`, events.PulseDue).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, "2026-11-04T17:00:00Z") || !strings.Contains(payload, "2026-11-03T17:00:00Z") {
		t.Fatalf("payload %s", payload)
	}
}
