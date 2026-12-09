package notify_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/dbq"
	"devops/internal/httpx"
	"devops/internal/login"
	"devops/internal/notify"
	"devops/internal/tracker"
)

// The email digest and quiet hours in the sender (LAUN-295,
// decisions-T97-email-digest-quiet-hours.md), with the real database, the
// real consumer and a fake transport and clock.

// setSchedule stores a person's schedule in the world's org.
func (sw *sworld) setSchedule(who, delivery string, hour *int, zone string, qStart, qEnd *int) {
	sw.t.Helper()
	sw.setScheduleIn(sw.org.ID, who, delivery, hour, zone, qStart, qEnd)
}

func (sw *sworld) setScheduleIn(org uuid.UUID, who, delivery string, hour *int, zone string, qStart, qEnd *int) {
	sw.t.Helper()
	var z *string
	if zone != "" {
		z = &zone
	}
	sw.exec(`INSERT INTO notification_user_settings (org_id, user_id, delivery, digest_hour, time_zone, quiet_start, quiet_end)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (org_id, user_id) DO UPDATE SET delivery = $3, digest_hour = $4, time_zone = $5, quiet_start = $6, quiet_end = $7`,
		org, sw.user[who].UserID, delivery, hour, z, qStart, qEnd)
}

func ip(n int) *int { return &n }

func (sw *sworld) at(s string) {
	sw.t.Helper()
	tm, err := time.Parse(time.RFC3339, s)
	if err != nil {
		sw.t.Fatal(err)
	}
	sw.clk.mu.Lock()
	sw.clk.t = tm
	sw.clk.mu.Unlock()
}

func (sw *sworld) setNow(s string) { sw.at(s) }

func TestDigest_HourlyHoldsThenSendsOneMailNeverTwice(t *testing.T) {
	sw := newSWorld(t)
	sw.exec(`INSERT INTO notification_user_settings (org_id, user_id, include_excerpt) VALUES ($1, $2, true)`, sw.org.ID, sw.user["alice"].UserID)
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	one := sw.assign("first thing", "alice")
	sw.assign("second thing", "alice")
	sw.assign("third thing", "alice")
	sw.comment("chen", one.Identifier, "SECRETCOMMENTBODY")
	sw.run()
	// Inside the hour: held, not mailed, no attempt.
	sw.clk.advance(5 * time.Minute)
	res := sw.pass()
	if res.Held != 4 || res.Mails != 0 || len(sw.m.sent()) != 0 {
		t.Fatalf("result %+v, want 4 rows held and no mail", res)
	}
	for _, r := range sw.outbox() {
		if r.State != "pending" || r.Attempts != 0 || !r.Next.Equal(mustTime(t, "2026-03-10T11:00:00Z")) {
			t.Fatalf("row %+v, want pending until 11:00Z", r)
		}
	}
	// A second pass before the slot holds nothing more and sends nothing.
	sw.clk.advance(30 * time.Minute) // 10:55
	if res := sw.pass(); res.Mails != 0 || res.Held != 0 {
		t.Fatalf("result %+v", res)
	}
	// The slot: ONE mail for the four rows, one batch id.
	sw.at("2026-03-10T11:00:01Z")
	res = sw.pass()
	if res.Mails != 1 || res.Digests != 1 || res.Sent != 4 {
		t.Fatalf("result %+v, want one digest of 4 rows", res)
	}
	msgs := sw.m.sent()
	if len(msgs) != 1 || msgs[0].Subject != "Your Launchpad digest: 4 updates" {
		t.Fatalf("mails %+v", msgs)
	}
	m := msgs[0]
	if strings.Contains(m.Text, "SECRETCOMMENTBODY") || strings.Contains(m.HTML, "SECRETCOMMENTBODY") {
		t.Fatal("a digest holds a comment excerpt")
	}
	for _, want := range []string{"first thing", "second thing", "third thing", "Needs your attention", "Conversations", "/orbit/issue/" + one.Identifier} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("text lacks %q:\n%s", want, m.Text)
		}
	}
	if m.Headers["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" || m.Headers["Message-ID"] == "" {
		t.Fatalf("headers %v", m.Headers)
	}
	var batch *uuid.UUID
	for _, r := range sw.outbox() {
		if r.State != "sent" || r.Batch == nil || (batch != nil && *batch != *r.Batch) {
			t.Fatalf("row %+v", r)
		}
		batch = r.Batch
	}
	// Never twice: more passes, later passes, a replay of the feed.
	for range 3 {
		sw.clk.advance(time.Hour)
		if res := sw.pass(); res.Mails != 0 {
			t.Fatalf("a second digest: %+v", res)
		}
	}
	sw.exec(`UPDATE notification_cursors SET last_seq = 0`)
	sw.run()
	sw.clk.advance(time.Hour)
	if res := sw.pass(); res.Mails != 0 || len(sw.m.sent()) != 1 {
		t.Fatalf("a replay sent again: %+v", res)
	}
	// The inbox kept every row.
	var inbox int
	if err := sw.pool.QueryRow(context.Background(), `SELECT count(*) FROM notifications WHERE inbox AND recipient_id = $1`, sw.user["alice"].UserID).Scan(&inbox); err != nil || inbox != 4 {
		t.Fatalf("inbox rows %d (%v)", inbox, err)
	}
	// Logs: counts and fixed words only.
	if l := sw.slog.String(); strings.Contains(l, "alice@example.test") || strings.Contains(l, "first thing") || strings.Contains(l, "SECRETCOMMENTBODY") {
		t.Fatalf("logs: %s", l)
	}
}

func TestDigest_TwoSendersSendOnce(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	sw.assign("one", "alice")
	sw.assign("two", "alice")
	sw.run()
	sw.pass() // holds
	sw.at("2026-03-10T11:00:01Z")
	s2 := sw.newSender(testBase, sw.m)
	done := make(chan notify.SendResult, 2)
	for _, s := range []*notify.Sender{sw.s, s2} {
		go func() {
			r, err := s.RunOnce(context.Background())
			if err != nil {
				t.Error(err)
			}
			done <- r
		}()
	}
	a, b := <-done, <-done
	if a.Mails+b.Mails != 1 || len(sw.m.sent()) != 1 {
		t.Fatalf("results %+v %+v, mails %d", a, b, len(sw.m.sent()))
	}
}

func TestDigest_DailyAtTheHourInThePersonsZone(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "daily", ip(8), "America/New_York", nil, nil) // 08:00 EDT = 12:00Z on 2026-03-10
	sw.at("2026-03-10T11:00:00Z")
	sw.assign("morning issue", "alice")
	sw.run()
	if res := sw.pass(); res.Held != 1 || res.Mails != 0 {
		t.Fatalf("result %+v", res)
	}
	sw.at("2026-03-10T11:59:00Z")
	if res := sw.pass(); res.Mails != 0 {
		t.Fatalf("sent before the hour: %+v", res)
	}
	sw.at("2026-03-10T12:00:00Z")
	if res := sw.pass(); res.Digests != 1 {
		t.Fatalf("result %+v", res)
	}
	// A row made after the hour waits a whole day and does not expire on the way
	// (the 24 hour life counts from the hold end, T97 #11).
	sw.at("2026-03-10T12:10:00Z")
	sw.assign("afternoon issue", "alice")
	sw.run()
	sw.pass() // held until 2026-03-11T12:00Z
	sw.at("2026-03-11T11:59:00Z")
	if res := sw.pass(); res.Mails != 0 || res.Expired != 0 {
		t.Fatalf("result %+v", res)
	}
	sw.at("2026-03-11T12:00:00Z")
	if res := sw.pass(); res.Digests != 1 {
		t.Fatalf("result %+v", res)
	}
	if len(sw.m.sent()) != 2 || !strings.Contains(sw.m.sent()[1].Text, "afternoon issue") || strings.Contains(sw.m.sent()[1].Text, "morning issue") {
		t.Fatalf("mails %+v", sw.m.sent())
	}
}

func TestDigest_QuietHoursHoldImmediateMailAndSendOneDigestAfter(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "immediate", nil, "Europe/London", ip(22*60), ip(7*60))
	// Outside the window: ordinary immediate mail, unchanged.
	sw.at("2026-03-10T12:00:00Z")
	sw.assign("daytime", "alice")
	if res := sw.send(); res.Mails != 1 || res.Digests != 0 || !strings.Contains(sw.m.sent()[0].Subject, "Assigned to you") {
		t.Fatalf("result %+v", res)
	}
	// Inside the window, before and after midnight: held.
	sw.at("2026-03-10T23:30:00Z")
	sw.assign("night one", "alice")
	sw.assign("night two", "alice")
	sw.run()
	sw.clk.advance(notify.QuietWindow + time.Second)
	if res := sw.pass(); res.Held != 2 || res.Mails != 0 {
		t.Fatalf("result %+v", res)
	}
	sw.at("2026-03-11T03:00:00Z")
	if res := sw.pass(); res.Mails != 0 {
		t.Fatalf("sent inside the window after midnight: %+v", res)
	}
	// The window ends at 07:00: ONE digest for both, not two mails.
	sw.at("2026-03-11T07:00:00Z")
	res := sw.pass()
	if res.Mails != 1 || res.Digests != 1 || res.Sent != 2 {
		t.Fatalf("result %+v, want one digest of two rows", res)
	}
	if m := sw.m.sent()[1]; !strings.Contains(m.Text, "night one") || !strings.Contains(m.Text, "night two") {
		t.Fatalf("text:\n%s", m.Text)
	}
}

func TestDigest_ReadRowsAreSkippedAndAnEmptyDigestIsNeverSent(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	sw.assign("seen thing", "alice")
	sw.assign("fresh thing", "alice")
	sw.run()
	sw.pass()
	// Alice reads one in the inbox, before the slot.
	sw.exec(`UPDATE notifications SET read_at = now() WHERE issue_id = (SELECT id FROM issues WHERE title = 'seen thing')`)
	sw.at("2026-03-10T11:00:01Z")
	res := sw.pass()
	if res.Mails != 1 || res.Sent != 1 || res.Skipped != 1 {
		t.Fatalf("result %+v", res)
	}
	m := sw.m.sent()[0]
	if strings.Contains(m.Text, "seen thing") || !strings.Contains(m.Text, "fresh thing") || m.Subject != "Your Launchpad digest: 1 update" {
		t.Fatalf("mail %q:\n%s", m.Subject, m.Text)
	}
	if sw.countOutbox("skipped", "read") != 1 {
		t.Fatalf("outbox %+v", sw.outbox())
	}
	// Every row read (or archived): nothing is sent at all.
	sw.at("2026-03-10T11:20:00Z")
	sw.assign("a", "alice")
	sw.assign("b", "alice")
	sw.run()
	sw.pass()
	sw.exec(`UPDATE notifications SET read_at = now() WHERE issue_id IN (SELECT id FROM issues WHERE title IN ('a'))`)
	sw.exec(`UPDATE notifications SET archived_at = now() WHERE issue_id IN (SELECT id FROM issues WHERE title IN ('b'))`)
	sw.at("2026-03-10T12:00:01Z")
	res = sw.pass()
	if res.Mails != 0 || res.Skipped != 2 || len(sw.m.sent()) != 1 {
		t.Fatalf("result %+v, want no mail", res)
	}
	if sw.countOutbox("skipped", "read") != 3 {
		t.Fatalf("outbox %+v", sw.outbox())
	}
}

func TestDigest_ChecksAtSendTime(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	sw.assign("kept", "alice")
	sw.assign("archived later", "alice")
	c := sw.createIssue("chen", tracker.CreateIssueInput{Title: "comment turned off", Assignee: "alice"})
	sw.run()
	sw.pass()
	sw.exec(`UPDATE issues SET archived_at = now() WHERE title = 'archived later'`)
	// The person turns the assigned email off before the slot: the digest drops it.
	sw.exec(`INSERT INTO notification_settings (org_id, user_id, event, email) VALUES ($1, $2, 'assigned', 'off')`, sw.org.ID, sw.user["alice"].UserID)
	_ = c
	sw.at("2026-03-10T11:00:01Z")
	res := sw.pass()
	if res.Mails != 0 || res.Skipped != 3 {
		t.Fatalf("result %+v", res)
	}
	if sw.countOutbox("skipped", "disabled") != 3 {
		t.Fatalf("outbox %+v", sw.outbox())
	}
}

func TestDigest_CapsTheListAndCountsOneMailForTheRateCap(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	for i := range 55 {
		sw.assign(fmt.Sprintf("issue %02d", i), "alice")
	}
	sw.run()
	sw.pass()
	sw.at("2026-03-10T11:00:01Z")
	res := sw.pass()
	if res.Mails != 1 || res.Sent != 55 {
		t.Fatalf("result %+v", res)
	}
	m := sw.m.sent()[0]
	if m.Subject != "Your Launchpad digest: 55 updates" || strings.Count(m.Text, "\n- [") != 50 || !strings.Contains(m.Text, "And 5 more updates. See your inbox.") {
		t.Fatalf("subject %q, items %d:\n%s", m.Subject, strings.Count(m.Text, "\n- ["), m.Text)
	}
	var batches int
	if err := sw.pool.QueryRow(context.Background(), `SELECT count(DISTINCT batch_id) FROM notification_emails WHERE state = 'sent'`).Scan(&batches); err != nil || batches != 1 {
		t.Fatalf("batches %d (%v)", batches, err)
	}
}

func TestDigest_RateCapSkipsTheDigest(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	sw.assign("one", "alice")
	sw.run()
	sw.pass()
	// 30 mails already sent in the last hour (30 different batches).
	sw.at("2026-03-10T11:00:01Z")
	sw.exec(`INSERT INTO notifications (org_id, recipient_id, kind, issue_id, dedupe_key, inbox)
		SELECT n.org_id, n.recipient_id, 'comment', n.issue_id, 'cap:' || g, false
		FROM (SELECT * FROM notifications LIMIT 1) n, generate_series(1, 30) g`)
	sw.exec(`INSERT INTO notification_emails (org_id, notification_id, recipient_id, issue_id, state, sent_at, batch_id)
		SELECT org_id, id, recipient_id, issue_id, 'sent', $1, uuidv7() FROM notifications WHERE dedupe_key LIKE 'cap:%'`, sw.clk.now().Add(-time.Minute))
	res := sw.pass()
	if res.Mails != 0 || res.Skipped != 1 || sw.countOutbox("skipped", "rate_cap") != 1 {
		t.Fatalf("result %+v, outbox %+v", res, sw.outbox())
	}
}

func TestDigest_UnsubscribeTokenTurnsOffTheKindsOfTheDigest(t *testing.T) {
	sw := newSWorld(t)
	alice := sw.user["alice"].UserID
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	is := sw.assign("one", "alice")
	sw.comment("chen", is.Identifier, "hi")
	sw.run()
	sw.pass()
	sw.at("2026-03-10T11:00:01Z")
	if res := sw.pass(); res.Digests != 1 {
		t.Fatalf("result %+v", res)
	}
	m := sw.m.sent()[0]
	if !strings.Contains(m.Text, "/unsubscribe/") {
		t.Fatalf("text:\n%s", m.Text)
	}
	token := sw.lastToken()
	if !strings.Contains(m.Headers["List-Unsubscribe"], token) || !strings.Contains(m.Text, token) {
		t.Fatal("the token is not in the mail")
	}
	svc := notify.New(sw.pool)
	svc.SetClock(sw.clk.now)
	if err := svc.Unsubscribe(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range sw.settingsOf(sw.org.ID, alice) {
		got[r.Event] = sv(r.Email)
	}
	if len(got) != 2 || got["assigned"] != "off" || got["comment"] != "off" {
		t.Fatalf("settings %v, want assigned and comment off", got)
	}
	// The delivery mode is NOT changed by it.
	var mode string
	if err := sw.pool.QueryRow(context.Background(), `SELECT delivery FROM notification_user_settings WHERE user_id = $1`, alice).Scan(&mode); err != nil || mode != "hourly" {
		t.Fatalf("mode %q (%v)", mode, err)
	}
	// Only the hash of the token is stored; the token is in no log.
	if l := sw.slog.String(); strings.Contains(l, token) {
		t.Fatal("the token is in the logs")
	}
}

// Digest rows are per org: another org's schedule does not touch this one.
func TestDigest_ScheduleIsPerOrg(t *testing.T) {
	sw := newSWorld(t)
	ctx := context.Background()
	var org2 uuid.UUID
	if err := sw.pool.QueryRow(ctx, `INSERT INTO orgs (slug, name) VALUES ('other', 'Other') RETURNING id`).Scan(&org2); err != nil {
		t.Fatal(err)
	}
	sw.addMember(org2, "alice")
	// Alice has a daily digest in the OTHER org only.
	sw.setScheduleIn(org2, "alice", "daily", ip(8), "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	sw.assign("home issue", "alice")
	sw.run()
	sw.clk.advance(notify.QuietWindow + time.Second)
	if res := sw.pass(); res.Mails != 1 || res.Digests != 0 || res.Held != 0 {
		t.Fatalf("result %+v: the home org is immediate", res)
	}
}

// A change of setting releases held rows at once (T97 #6).
func TestDigest_ChangingTheSettingReleasesHeldRows(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "daily", ip(8), "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	sw.assign("held", "alice")
	sw.run()
	if res := sw.pass(); res.Held != 1 {
		t.Fatalf("result %+v", res)
	}
	svc := notify.New(sw.pool)
	svc.SetClock(sw.clk.now)
	sw.clk.advance(notify.QuietWindow + time.Second)
	in := notify.SettingsInput{}
	in.Delivery.Set, in.Delivery.V = true, "immediate"
	v, err := svc.UpdateGlobal(context.Background(), sw.org, sw.user["alice"].UserID, in)
	if err != nil || v.Delivery != "immediate" {
		t.Fatalf("%+v %v", v, err)
	}
	// The released row keeps its held mark: in immediate mode it goes out as a digest (T97 #10).
	if res := sw.pass(); res.Mails != 1 || res.Digests != 1 {
		t.Fatalf("result %+v", res)
	}
}

func TestDigest_SettingsValidation(t *testing.T) {
	sw := newSWorld(t)
	svc := notify.New(sw.pool)
	ctx := context.Background()
	alice := sw.user["alice"].UserID
	put := func(f func(*notify.SettingsInput)) (notify.View, error) {
		in := notify.SettingsInput{}
		f(&in)
		return svc.UpdateGlobal(ctx, sw.org, alice, in)
	}
	invalid := func(name string, f func(*notify.SettingsInput)) {
		t.Helper()
		_, err := put(f)
		var he *httpx.Error
		if err == nil || !errors.As(err, &he) || he.Code != httpx.CodeValidationFailed {
			t.Errorf("%s: err = %v, want validation_failed", name, err)
		}
	}
	invalid("hourly without a zone", func(in *notify.SettingsInput) { in.Delivery.Set, in.Delivery.V = true, "hourly" })
	invalid("daily without an hour", func(in *notify.SettingsInput) {
		in.Delivery.Set, in.Delivery.V = true, "daily"
		in.TimeZone.Set, in.TimeZone.V = true, "Europe/London"
	})
	invalid("bad zone", func(in *notify.SettingsInput) {
		in.Delivery.Set, in.Delivery.V = true, "hourly"
		in.TimeZone.Set, in.TimeZone.V = true, "Mars/Olympus"
	})
	invalid("bad mode", func(in *notify.SettingsInput) { in.Delivery.Set, in.Delivery.V = true, "weekly" })
	invalid("quiet without a zone", func(in *notify.SettingsInput) {
		in.QuietHours.Set, in.QuietHours.V = true, notify.QuietHours{Start: "22:00", End: "07:00", Days: []int{1}}
	})
	// Nothing was stored by the refusals.
	if v, err := svc.View(ctx, sw.org, alice); err != nil || v.Delivery != "immediate" || v.TimeZone != nil || v.QuietHours != nil {
		t.Fatalf("%+v %v", v, err)
	}
	v, err := put(func(in *notify.SettingsInput) {
		in.Delivery.Set, in.Delivery.V = true, "daily"
		in.DigestHour.Set, in.DigestHour.V = true, 7
		in.TimeZone.Set, in.TimeZone.V = true, "Europe/London"
		in.QuietHours.Set, in.QuietHours.V = true, notify.QuietHours{Start: "22:00", End: "07:30", Days: []int{5, 6}}
	})
	if err != nil || v.Delivery != "daily" || *v.DigestHour != 7 || *v.TimeZone != "Europe/London" ||
		v.QuietHours == nil || v.QuietHours.End != "07:30" || len(v.QuietHours.Days) != 2 {
		t.Fatalf("%+v %v", v, err)
	}
	// An absent field is left; null resets; the zone stays while it is needed.
	v, err = put(func(in *notify.SettingsInput) { in.QuietHours.Set, in.QuietHours.Null = true, true })
	if err != nil || v.QuietHours != nil || v.Delivery != "daily" {
		t.Fatalf("%+v %v", v, err)
	}
	invalid("zone cleared while daily", func(in *notify.SettingsInput) { in.TimeZone.Set, in.TimeZone.Null = true, true })
	v, err = put(func(in *notify.SettingsInput) {
		in.Delivery.Set, in.Delivery.Null = true, true
		in.TimeZone.Set, in.TimeZone.Null = true, true
	})
	if err != nil || v.Delivery != "immediate" || v.TimeZone != nil {
		t.Fatalf("%+v %v", v, err)
	}
}

// Changing to immediate while many rows are held: they go out as ONE digest, not one mail per issue (T97 #6, #10).
func TestDigest_ReleasedHeldRowsStayADigest(t *testing.T) {
	sw := newSWorld(t)
	alice := sw.user["alice"].UserID
	sw.setSchedule("alice", "daily", ip(8), "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	for i := range 35 { // more than the 30 mails an hour the cap allows
		sw.assign(fmt.Sprintf("held %02d", i), "alice")
	}
	sw.run()
	if res := sw.pass(); res.Held != 35 {
		t.Fatalf("result %+v", res)
	}
	svc := notify.New(sw.pool)
	svc.SetClock(sw.clk.now)
	in := notify.SettingsInput{}
	in.Delivery.Set, in.Delivery.Null = true, true
	if _, err := svc.UpdateGlobal(context.Background(), sw.org, alice, in); err != nil {
		t.Fatal(err)
	}
	res := sw.pass()
	if res.Mails != 1 || res.Digests != 1 || res.Sent != 35 || res.Skipped != 0 {
		t.Fatalf("result %+v, want one digest of 35 rows and nothing rate-capped", res)
	}
	if sw.countOutbox("skipped", "rate_cap") != 0 {
		t.Fatalf("outbox %+v", sw.outbox())
	}
}

// Ten changes of one kind on one issue are ONE line with a count (T97 #10).
func TestDigest_CollapsesOneKindOnOneIssue(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	busy := sw.assign("busy issue", "alice") // 1 assigned
	for i := range 10 {
		sw.comment("chen", busy.Identifier, fmt.Sprintf("c%d", i)) // 10 comments
	}
	other := sw.assign("quiet issue", "alice") // 1 assigned
	_ = other
	sw.run()
	sw.pass()
	sw.at("2026-03-10T11:00:01Z")
	res := sw.pass()
	if res.Digests != 1 || res.Sent != 12 {
		t.Fatalf("result %+v", res)
	}
	m := sw.m.sent()[0]
	// Hand count: 3 lines (assigned x2, one collapsed comment line), 12 updates.
	if m.Subject != "Your Launchpad digest: 12 updates" || strings.Count(m.Text, "\n- [") != 3 || !strings.Contains(m.Text, "10 new comments") {
		t.Fatalf("subject %q, lines %d:\n%s", m.Subject, strings.Count(m.Text, "\n- ["), m.Text)
	}
}

// A window that crosses midnight, a row made at 02:00 inside it, the whole sender path (T97 #8).
func TestDigest_RowMadeAfterMidnightInsideTheWindow(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "immediate", nil, "Europe/London", ip(22*60), ip(7*60))
	sw.at("2026-03-11T02:00:00Z")
	sw.assign("small hours", "alice")
	sw.run()
	sw.clk.advance(notify.QuietWindow + time.Second)
	if res := sw.pass(); res.Held != 1 || res.Mails != 0 {
		t.Fatalf("result %+v", res)
	}
	sw.at("2026-03-11T06:59:00Z")
	if res := sw.pass(); res.Mails != 0 {
		t.Fatalf("result %+v", res)
	}
	sw.at("2026-03-11T07:00:00Z")
	if res := sw.pass(); res.Digests != 1 || res.Sent != 1 {
		t.Fatalf("result %+v", res)
	}
}

// A kind the digest does not render (a later ticket's, no issue and no project) is held by quiet hours, never put in a digest,
// and never skipped as "disabled" by the digest path (T97 #26).
func TestDigest_UnknownKindTakesTheSingleMailPath(t *testing.T) {
	sw := newSWorld(t)
	alice := sw.user["alice"].UserID
	for _, c := range []string{"notifications_kind_check", "notifications_kind_target", "notifications_one_target"} {
		sw.exec(`ALTER TABLE notifications DROP CONSTRAINT ` + c)
	}
	sw.exec(`ALTER TABLE notification_emails DROP CONSTRAINT IF EXISTS notification_emails_one_target`) // 0192 (Pulse) already dropped it
	mk := func(key string) {
		sw.exec(`WITH n AS (INSERT INTO notifications (org_id, recipient_id, kind, dedupe_key, inbox) VALUES ($1, $2, 'future_kind', $3, true) RETURNING id)
			INSERT INTO notification_emails (org_id, notification_id, recipient_id, state, created_at, next_attempt_at)
			SELECT $1, id, $2, 'pending', $4, $4 FROM n`, sw.org.ID, alice, key, sw.clk.now())
	}
	// Hourly mode: not held for a slot, not digested.
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	mk("pulse:1")
	sw.clk.advance(notify.QuietWindow + time.Second)
	res := sw.pass()
	if res.Held != 0 || res.Digests != 0 {
		t.Fatalf("hourly mode held or digested an unknown kind: %+v", res)
	}
	if sw.countOutbox("skipped", "disabled") != 1 { // the single-mail path, which has no renderer for a kind it does not know
		t.Fatalf("outbox %+v", sw.outbox())
	}
	// Quiet hours: held until the window ends, with the mark; next to a normal row, which is held too.
	sw.setSchedule("alice", "hourly", nil, "Europe/London", ip(22*60), ip(7*60))
	sw.at("2026-03-10T23:00:00Z")
	mk("pulse:2")
	if res := sw.pass(); res.Held != 1 {
		t.Fatalf("result %+v", res)
	}
	var held int
	if err := sw.pool.QueryRow(context.Background(), `SELECT count(*) FROM notification_emails WHERE state = 'pending' AND hold_until = '2026-03-11T07:00:00Z'`).Scan(&held); err != nil || held != 1 {
		t.Fatalf("held %d (%v)", held, err)
	}
	// After the window it is NOT put in a digest (the held mark does not route an unknown kind there).
	sw.at("2026-03-11T07:00:00Z")
	if res := sw.pass(); res.Digests != 0 || res.Held != 0 {
		t.Fatalf("result %+v", res)
	}
}

// A hold is written only if the row's hold is still the one the sender read (T97 #6).
func TestDigest_HoldIsGuardedByTheHoldRead(t *testing.T) {
	sw := newSWorld(t)
	sw.assign("one", "alice")
	sw.run()
	var id uuid.UUID
	if err := sw.pool.QueryRow(context.Background(), `SELECT id FROM notification_emails`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	until := sw.clk.now().Add(time.Hour).UTC().Truncate(time.Microsecond)
	stale := sw.clk.now().Add(-time.Hour).UTC().Truncate(time.Microsecond)
	n, err := sw.q.HoldNotificationEmails(context.Background(), dbq.HoldNotificationEmailsParams{OrgID: sw.org.ID, Until: until, OldHold: &stale, Ids: []uuid.UUID{id}})
	if err != nil || n != 0 {
		t.Fatalf("a stale read wrote a hold: %d %v", n, err)
	}
	n, err = sw.q.HoldNotificationEmails(context.Background(), dbq.HoldNotificationEmailsParams{OrgID: sw.org.ID, Until: until, OldHold: nil, Ids: []uuid.UUID{id}})
	if err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	// Now the hold is `until`: a second writer that read "no hold" loses.
	n, _ = sw.q.HoldNotificationEmails(context.Background(), dbq.HoldNotificationEmailsParams{OrgID: sw.org.ID, Until: until.Add(time.Hour), OldHold: nil, Ids: []uuid.UUID{id}})
	if n != 0 {
		t.Fatalf("the second writer won: %d", n)
	}
}

// A zone that does not load decides as "send now" and is counted, not hidden (T97 #7).
func TestDigest_BadZoneSendsNowAndIsCounted(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "hourly", nil, "Not/AZone", nil, nil)
	sw.assign("one", "alice")
	sw.assign("two", "alice")
	sw.run()
	sw.clk.advance(notify.QuietWindow + time.Second)
	res := sw.pass()
	if res.BadZone != 1 || res.Mails != 2 || res.Held != 0 {
		t.Fatalf("result %+v, want 2 single mails and 1 bad zone", res)
	}
}

// A retry of a digest whose rows changed is a different mail: a new Message-ID (T97 #13).
func TestDigest_ChangedRowSetGetsANewMessageID(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	sw.assign("first", "alice")
	sw.run()
	sw.pass()
	sw.m.setErr(&login.MailError{Msg: "could not reach Postmark"})
	sw.at("2026-03-10T11:00:01Z")
	if res := sw.pass(); res.Retried != 1 {
		t.Fatalf("result %+v", res)
	}
	first := sw.m.sent()[0].Headers["Message-ID"]
	// A new row arrives (held to 12:00); the failed one retries then.
	sw.at("2026-03-10T11:00:30Z")
	sw.assign("second", "alice")
	sw.run()
	sw.pass()
	sw.m.setErr(nil)
	sw.at("2026-03-10T12:00:02Z")
	if res := sw.pass(); res.Digests != 1 || res.Sent != 2 {
		t.Fatalf("result %+v", res)
	}
	msgs := sw.m.sent()
	if got := msgs[len(msgs)-1].Headers["Message-ID"]; got == first {
		t.Fatalf("a changed digest reused Message-ID %s", got)
	}
}

// A pure retry of the same rows keeps the Message-ID.
func TestDigest_PureRetryKeepsTheMessageID(t *testing.T) {
	sw := newSWorld(t)
	sw.setSchedule("alice", "hourly", nil, "Europe/London", nil, nil)
	sw.at("2026-03-10T10:20:00Z")
	sw.assign("first", "alice")
	sw.run()
	sw.pass()
	sw.m.setErr(&login.MailError{Msg: "could not reach Postmark"})
	sw.at("2026-03-10T11:00:01Z")
	sw.pass()
	sw.m.setErr(nil)
	sw.at("2026-03-10T11:02:00Z")
	if res := sw.pass(); res.Digests != 1 {
		t.Fatalf("result %+v", res)
	}
	m := sw.m.sent()
	if len(m) != 2 || m[0].Headers["Message-ID"] != m[1].Headers["Message-ID"] {
		t.Fatalf("message ids %v", m)
	}
}
