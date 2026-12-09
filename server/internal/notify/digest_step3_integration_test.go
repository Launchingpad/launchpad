package notify_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"devops/internal/httpx"
	"devops/internal/notify"
	"devops/internal/tracker"
)

// LAUN-402 (decisions-T129-step-3.md): a digest skips snoozed rows, lists
// project_follow rows, and falls back to the person's own time zone preference.

func TestDigest_SnoozedRowsAreSkipped(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	sw.assign("snoozed thing", "alice")
	sw.assign("fresh thing", "alice")
	sw.run()
	sw.pass()
	sw.exec(`UPDATE notifications SET snoozed_until = '2026-03-12T00:00:00Z'
		WHERE issue_id = (SELECT id FROM issues WHERE title = 'snoozed thing')`)
	sw.at("2026-03-10T11:00:01Z")
	res := sw.pass()
	if res.Mails != 1 || res.Skipped != 1 {
		t.Fatalf("result %+v", res)
	}
	m := sw.m.sent()[0]
	if strings.Contains(m.Text, "snoozed thing") || !strings.Contains(m.Text, "fresh thing") {
		t.Fatalf("mail:\n%s", m.Text)
	}
	if sw.countOutbox("skipped", "snoozed") != 1 {
		t.Fatalf("outbox %+v", sw.outbox())
	}
}

func TestDigest_ProjectFollowRowsAreListedWithFixedSentences(t *testing.T) {
	sw := newSWorld(t)
	p := sw.mkProject("Launch <b>")
	sw.follow("alice", p, notify.ProjectFollowInput{})
	sw.exec(`INSERT INTO notification_settings (org_id, user_id, event, email) VALUES ($1, $2, 'project_follow', 'on')`, sw.org.ID, sw.user["alice"].UserID)
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	is := sw.createIssue("chen", tracker.CreateIssueInput{ProjectID: &p.ID, Title: "TOPSECRETTITLE"})
	is2 := sw.createIssue("chen", tracker.CreateIssueInput{ProjectID: &p.ID, Title: "ANOTHERSECRET"})
	sw.run()
	if res := sw.pass(); res.Held != 2 || res.Mails != 0 {
		t.Fatalf("hold %+v", res)
	}
	sw.at("2026-03-10T11:00:01Z")
	res := sw.pass()
	if res.Digests != 1 || res.Mails != 1 {
		t.Fatalf("result %+v", res)
	}
	m := sw.m.sent()[0]
	for _, want := range []string{"Launch <b> [" + is.Identifier + "]: A new issue was added to Launch <b>.", "Launch <b> [" + is2.Identifier + "]", testBase + "/orbit/issue/" + is.Identifier, "Updates\n"} {
		if !strings.Contains(m.Text, want) {
			t.Fatalf("missing %q in:\n%s", want, m.Text)
		}
	}
	if strings.Contains(m.Text, "SECRET") || strings.Contains(m.HTML, "SECRET") || strings.Contains(m.HTML, "<b>") {
		t.Fatalf("title or raw html leaked:\n%s\n%s", m.Text, m.HTML)
	}
}

func TestDigest_ProjectFollowHonorsAccessLossAndTheSwitch(t *testing.T) {
	sw := newSWorld(t)
	p := sw.mkProject("Launch")
	for _, u := range []string{"alice", "bob"} {
		sw.follow(u, p, notify.ProjectFollowInput{})
		sw.exec(`INSERT INTO notification_settings (org_id, user_id, event, email) VALUES ($1, $2, 'project_follow', 'on')`, sw.org.ID, sw.user[u].UserID)
		sw.setSchedule(u, "hourly", nil, "Europe/London", nil, nil)
	}
	sw.at("2026-03-10T10:20:00Z")
	sw.createIssue("chen", tracker.CreateIssueInput{ProjectID: &p.ID, Title: "x"})
	sw.run()
	sw.pass()
	sw.restrict("bob")
	sw.at("2026-03-10T11:00:01Z")
	res := sw.pass()
	if res.Mails != 1 || res.Skipped != 1 || len(sw.m.sent()) != 1 || sw.m.sent()[0].To != "alice@example.test" {
		t.Fatalf("result %+v", res)
	}
	if sw.countOutbox("skipped", notify.SkipAccessRemoved) != 1 {
		t.Fatalf("outbox %+v", sw.outbox())
	}
}

func TestDigest_ZoneFallsBackToThePersonalPreference(t *testing.T) {
	sw := newSWorld(t)
	svc := notify.New(sw.pool)
	ctx := context.Background()
	alice := sw.user["alice"].UserID
	setPref := func(z string) {
		sw.exec(`INSERT INTO user_preferences (user_id, time_zone) VALUES ($1, $2) ON CONFLICT (user_id) DO UPDATE SET time_zone = $2`, alice, z)
	}
	hourly := func(in *notify.SettingsInput) { in.Delivery.Set, in.Delivery.V = true, "hourly" }
	// "auto" gives the server no zone: the save is still refused.
	setPref("auto")
	_, err := svc.UpdateGlobal(ctx, sw.org, alice, notify.SettingsInput{Delivery: httpx.Opt[string]{Set: true, V: "hourly"}})
	var he *httpx.Error
	if err == nil || !errors.As(err, &he) || he.Code != httpx.CodeValidationFailed {
		t.Fatalf("auto: err = %v, want validation_failed", err)
	}
	// An IANA preference is the default: the save works, no zone is stored.
	setPref("Europe/London")
	in := notify.SettingsInput{}
	hourly(&in)
	v, err := svc.UpdateGlobal(ctx, sw.org, alice, in)
	if err != nil || v.Delivery != "hourly" || v.TimeZone != nil {
		t.Fatalf("%+v %v", v, err)
	}
	// The sender reads it: the hourly slot is the start of the next London hour.
	sw.at("2026-03-10T10:20:00Z")
	sw.assign("a thing", "alice")
	sw.run()
	if res := sw.pass(); res.Held != 1 || res.BadZone != 0 {
		t.Fatalf("result %+v", res)
	}
	sw.at("2026-03-10T11:00:01Z")
	if res := sw.pass(); res.Digests != 1 {
		t.Fatalf("result %+v", res)
	}
}

// A stored zone wins over the preference, seen in WHEN the digest goes out: at
// 10:31Z the Kolkata slot (10:30Z) has passed, the London slot (11:00Z) has not.
func TestDigest_StoredZoneBeatsThePreferenceInTheSlotTime(t *testing.T) {
	sw := newSWorld(t)
	alice := sw.user["alice"].UserID
	sw.exec(`INSERT INTO user_preferences (user_id, time_zone) VALUES ($1, 'Europe/London') ON CONFLICT (user_id) DO UPDATE SET time_zone = 'Europe/London'`, alice)
	sw.setSchedule("alice", "hourly", nil, "Asia/Kolkata", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	sw.assign("a thing", "alice")
	sw.run()
	sw.pass()
	sw.at("2026-03-10T10:31:00Z")
	if res := sw.pass(); res.Digests != 1 {
		t.Fatalf("stored zone Kolkata should have sent at 10:31Z: %+v", res)
	}
	// With no stored zone the same time holds for the London slot.
	sw.setSchedule("alice", "hourly", nil, "", nil, nil)
	sw.at("2026-03-10T11:20:00Z")
	sw.assign("b thing", "alice")
	sw.run()
	sw.pass()
	sw.at("2026-03-10T11:50:00Z")
	if res := sw.pass(); res.Digests != 0 || res.Mails != 0 || len(sw.m.sent()) != 1 {
		t.Fatalf("preference London: want held until 12:00Z: %+v", res)
	}
	sw.at("2026-03-10T12:00:01Z")
	if res := sw.pass(); res.Digests != 1 {
		t.Fatalf("%+v", res)
	}
}

// A snooze that ended is not a reason to skip.
func TestDigest_EndedSnoozeIsSent(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	sw.assign("was snoozed", "alice")
	sw.run()
	sw.pass()
	sw.exec(`UPDATE notifications SET snoozed_until = '2026-03-10T10:40:00Z'`)
	sw.at("2026-03-10T11:00:01Z")
	if res := sw.pass(); res.Mails != 1 || res.Skipped != 0 {
		t.Fatalf("result %+v", res)
	}
	if sw.countOutbox("skipped", "snoozed") != 0 {
		t.Fatalf("outbox %+v", sw.outbox())
	}
}

// mkFollowRow makes a project_follow row about a project only (an update), by hand.
func (sw *sworld) mkFollowRow(key string, project any) {
	sw.exec(`WITH n AS (INSERT INTO notifications (org_id, recipient_id, kind, dedupe_key, inbox, project_id, data) VALUES ($1, $2, 'project_follow', $3, true, $4, '{"what":"update"}') RETURNING id)
		INSERT INTO notification_emails (org_id, notification_id, recipient_id, project_id, state, created_at, next_attempt_at)
		SELECT $1, id, $2, $4, 'pending', $5, $5 FROM n`, sw.org.ID, sw.user["alice"].UserID, key, project, sw.clk.now())
}

func TestDigest_ProjectFollowHiddenProjectIsSkippedAndSameKindFolds(t *testing.T) {
	sw := newSWorld(t)
	vis := sw.mkProject("Open")
	hid := sw.mkProject("Hidden", "ORB")
	sw.exec(`INSERT INTO notification_settings (org_id, user_id, event, email) VALUES ($1, $2, 'project_follow', 'on')`, sw.org.ID, sw.user["alice"].UserID)
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	sw.mkFollowRow("pf:1", vis.ID)
	sw.mkFollowRow("pf:2", vis.ID)
	sw.mkFollowRow("pf:3", hid.ID)
	sw.pass()
	sw.restrict("alice") // no team: the ORB project is hidden, the team-less one is not
	sw.at("2026-03-10T11:00:01Z")
	res := sw.pass()
	if res.Digests != 1 || res.Skipped != 1 {
		t.Fatalf("result %+v", res)
	}
	m := sw.m.sent()[0]
	if !strings.Contains(m.Text, "Open: 2 updates") || strings.Contains(m.Text, "Hidden") {
		t.Fatalf("mail:\n%s", m.Text)
	}
	if sw.countOutbox("skipped", notify.SkipAccessRemoved) != 1 {
		t.Fatalf("outbox %+v", sw.outbox())
	}
}

// Turning the preference to auto is refused while a schedule relies on it.
func TestPreferences_AutoZoneRefusedWhileAScheduleRelaysOnIt(t *testing.T) {
	sw := newSWorld(t)
	svc := notify.New(sw.pool)
	ctx := context.Background()
	alice := sw.user["alice"].UserID
	zone := func(z string) error {
		_, err := svc.PutPreferences(ctx, alice, notify.PreferencesInput{TimeZone: &z})
		return err
	}
	if err := zone("Europe/London"); err != nil {
		t.Fatal(err)
	}
	sw.setSchedule("alice", "immediate", nil, "", ip(22*60), ip(7*60)) // quiet window, no stored zone
	var he *httpx.Error
	if err := zone("auto"); err == nil || !errors.As(err, &he) || he.Code != httpx.CodeValidationFailed {
		t.Fatalf("err = %v, want validation_failed", err)
	}
	if err := zone("Asia/Kolkata"); err != nil { // another named zone is fine
		t.Fatal(err)
	}
	sw.setSchedule("alice", "immediate", nil, "Europe/London", ip(22*60), ip(7*60)) // a stored zone: auto is fine
	if err := zone("auto"); err != nil {
		t.Fatal(err)
	}
}
