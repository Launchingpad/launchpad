package notify_test

import (
	"context"
	"testing"

	"devops/internal/notify"
	"devops/internal/tracker"
)

// Quiet hours hold push and personal webhooks (LAUN-295, T97 #21): the row is
// deferred to the window end, no attempt counts, the inbox row stays, chat
// services are not held.

func TestQuiet_PushIsHeldUntilTheWindowEnds(t *testing.T) {
	w, _ := readyPushWorld(t)
	w.setSchedule("alice", "immediate", nil, "Europe/London", ip(22*60), ip(7*60))
	w.at("2026-03-10T23:00:00Z")
	w.createIssue("chen", tracker.CreateIssueInput{Assignee: "alice"})
	w.consume()
	res := w.pass()
	if res.Held != 1 || res.Sent != 0 || len(w.relay.got()) != 0 {
		t.Fatalf("pass %+v hits %d", res, len(w.relay.got()))
	}
	r := w.onlyRow()
	if r.State != "pending" || r.Attempts != 0 || !r.Next.Equal(mustTime(t, "2026-03-11T07:00:00Z")) {
		t.Fatalf("row %+v, want pending until 07:00Z with no attempt", r)
	}
	// The inbox row is there.
	if n := w.count(`SELECT count(*) FROM notifications WHERE inbox AND recipient_id = $1`, w.user["alice"].UserID); n != 1 {
		t.Fatalf("inbox rows %d", n)
	}
	w.at("2026-03-11T06:59:00Z")
	if res := w.pass(); res.Sent != 0 {
		t.Fatalf("sent inside the window: %+v", res)
	}
	w.at("2026-03-11T07:00:00Z")
	if res := w.pass(); res.Sent != 1 || len(w.relay.got()) != 1 {
		t.Fatalf("pass %+v", res)
	}
}

// A push held past 24 hours is dropped (its TTL is unchanged); a read one is skipped, not held.
func TestQuiet_HeldPushStillExpiresAndReadIsSkipped(t *testing.T) {
	w, _ := readyPushWorld(t)
	w.setSchedule("alice", "immediate", nil, "Europe/London", ip(22*60), ip(7*60))
	w.at("2026-03-10T23:00:00Z")
	w.createIssue("chen", tracker.CreateIssueInput{Assignee: "alice"})
	w.createIssue("chen", tracker.CreateIssueInput{Assignee: "alice"})
	w.consume()
	w.exec(`UPDATE notifications SET read_at = now() WHERE id = (SELECT notification_id FROM push_outbox ORDER BY created_at, id LIMIT 1)`)
	w.pass()
	if w.count(`SELECT count(*) FROM push_outbox WHERE state = 'skipped' AND skip_reason = 'read'`) != 1 {
		t.Fatalf("rows %+v", w.outRows())
	}
	w.at("2026-03-11T23:30:00Z") // more than 24 hours after the row
	w.pass()
	if w.count(`SELECT count(*) FROM push_outbox WHERE state = 'skipped' AND skip_reason = 'expired'`) != 1 {
		t.Fatalf("rows %+v", w.outRows())
	}
}

// Changing the quiet setting makes the deferred push due at once.
func TestQuiet_ChangingTheSettingReleasesAHeldPush(t *testing.T) {
	w, _ := readyPushWorld(t)
	w.setSchedule("alice", "immediate", nil, "Europe/London", ip(22*60), ip(7*60))
	w.at("2026-03-10T23:00:00Z")
	w.createIssue("chen", tracker.CreateIssueInput{Assignee: "alice"})
	w.consume()
	w.pass()
	svc := notify.New(w.pool)
	svc.SetClock(w.clk.now)
	in := notify.SettingsInput{}
	in.QuietHours.Set, in.QuietHours.Null = true, true
	if _, err := svc.UpdateGlobal(context.Background(), w.org, w.user["alice"].UserID, in); err != nil {
		t.Fatal(err)
	}
	if res := w.pass(); res.Sent != 1 {
		t.Fatalf("pass %+v", res)
	}
}

func TestQuiet_PersonalWebhookIsHeldAndChatServicesAreNot(t *testing.T) {
	w := newPersonalWorld(t)
	w.hook("alice", "Mine", nil)
	w.setSchedule("alice", "immediate", nil, "Europe/London", ip(22*60), ip(7*60))
	w.at("2026-03-10T23:00:00Z")
	w.createIssue("chen", tracker.CreateIssueInput{Assignee: "alice"})
	w.consume()
	res := w.pass()
	if res.Held != 1 || res.Sent != 0 || len(w.slack.got()) != 0 {
		t.Fatalf("pass %+v hits %d", res, len(w.slack.got()))
	}
	w.wantP("alice:assigned:pending")
	w.at("2026-03-11T07:00:00Z")
	if res := w.pass(); res.Sent != 1 {
		t.Fatalf("pass %+v", res)
	}
	w.wantP("alice:assigned:sent")
}

// A chat service is a shared team channel, not a person's attention: it posts in quiet hours.
func TestQuiet_ChatServicesAreNotHeld(t *testing.T) {
	w := newChatWorld(t)
	w.putChannel(w.org.ID, hookURL, "assigned")
	w.setSchedule("alice", "immediate", nil, "Europe/London", ip(22*60), ip(7*60))
	w.at("2026-03-10T23:00:00Z")
	w.createIssue("chen", tracker.CreateIssueInput{Assignee: "alice"})
	w.consume()
	if res := w.pass(); res.Sent != 1 {
		t.Fatalf("pass %+v", res)
	}
}

// With no stored zone the quiet window is read in the time zone preference
// (LAUN-402), for push and for personal webhooks.
func TestQuiet_PushUsesThePreferenceZone(t *testing.T) {
	w, _ := readyPushWorld(t)
	w.exec(`INSERT INTO user_preferences (user_id, time_zone) VALUES ($1, 'Europe/London') ON CONFLICT (user_id) DO UPDATE SET time_zone = 'Europe/London'`, w.user["alice"].UserID)
	w.setSchedule("alice", "immediate", nil, "", ip(22*60), ip(7*60))
	w.at("2026-03-10T23:00:00Z")
	w.createIssue("chen", tracker.CreateIssueInput{Assignee: "alice"})
	w.consume()
	if res := w.pass(); res.Held != 1 || res.Sent != 0 {
		t.Fatalf("pass %+v", res)
	}
	if r := w.onlyRow(); !r.Next.Equal(mustTime(t, "2026-03-11T07:00:00Z")) {
		t.Fatalf("row %+v, want held until 07:00Z", r)
	}
}

func TestQuiet_PersonalWebhookUsesThePreferenceZone(t *testing.T) {
	w := newPersonalWorld(t)
	w.hook("alice", "Mine", nil)
	w.exec(`INSERT INTO user_preferences (user_id, time_zone) VALUES ($1, 'Europe/London') ON CONFLICT (user_id) DO UPDATE SET time_zone = 'Europe/London'`, w.user["alice"].UserID)
	w.setSchedule("alice", "immediate", nil, "", ip(22*60), ip(7*60))
	w.at("2026-03-10T23:00:00Z")
	w.createIssue("chen", tracker.CreateIssueInput{Assignee: "alice"})
	w.consume()
	if res := w.pass(); res.Held != 1 || res.Sent != 0 {
		t.Fatalf("pass %+v", res)
	}
}
