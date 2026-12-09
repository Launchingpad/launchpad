package notify_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"devops/internal/notify"
	"devops/internal/tracker"
)

// LAUN-374 (decisions-T124): per-event-type choice, auto-disable and manual
// redelivery, with the real dispatcher and sender.

func TestWebhook_EventTypesNarrowDelivery(t *testing.T) {
	w := newWebhookWorld(t)
	ctx := context.Background()
	v, err := w.admin.Create(ctx, w.org.ID, w.user["chen"], notify.WebhookCreateInput{
		Name: "Narrow", TeamID: w.team, URL: whURL, EventTypes: []string{"issue.updated"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.admin.Create(ctx, w.org.ID, w.user["chen"], notify.WebhookCreateInput{
		Name: "All", TeamID: w.team, URL: whURL}); err != nil {
		t.Fatal(err)
	}
	is := w.createIssue("chen", tracker.CreateIssueInput{Title: "x"})
	w.updateIssue("chen", is.Identifier, tracker.UpdateIssueInput{State: str("In Progress")})
	w.comment("chen", is.Identifier, "hi")
	w.dispatch()
	per := map[string]string{}
	rs, err := w.pool.Query(ctx, `SELECT h.name, d.event_type FROM outbound_webhook_deliveries d JOIN outbound_webhooks h ON h.id = d.webhook_id ORDER BY d.event_seq`)
	if err != nil {
		t.Fatal(err)
	}
	for rs.Next() {
		var n, typ string
		if err := rs.Scan(&n, &typ); err != nil {
			t.Fatal(err)
		}
		per[n] += typ + " "
	}
	rs.Close()
	if per["Narrow"] != "issue.updated " || per["All"] != "issue.created issue.updated comment.created " {
		t.Fatalf("deliveries %v", per)
	}
	// Send time: a type removed from the list after the row was made is skipped.
	w.exec(`UPDATE outbound_webhooks SET event_types = ARRAY['issue.deleted'] WHERE id = $1`, v.ID)
	w.pass()
	var skipped int
	if err := w.pool.QueryRow(ctx, `SELECT count(*) FROM outbound_webhook_deliveries WHERE webhook_id = $1 AND skip_reason = 'not_selected'`, v.ID).Scan(&skipped); err != nil || skipped != 1 {
		t.Fatalf("not_selected rows = %d (%v)", skipped, err)
	}
}

func TestWebhook_AutoDisableAfterConsecutiveDead(t *testing.T) {
	w := newWebhookWorld(t)
	ctx := context.Background()
	v := w.hook("Flaky", w.team, []string{"issue"})
	other := w.hook("Other", w.team, []string{"comment"})
	w.recv.setStatus(410) // dead at once
	make1 := func(n int) {
		for i := 0; i < n; i++ {
			w.createIssue("chen", tracker.CreateIssueInput{Title: "x"})
		}
		w.dispatch()
	}
	dead := func() int {
		var n int
		if err := w.pool.QueryRow(ctx, `SELECT consecutive_dead FROM outbound_webhooks WHERE id = $1`, v.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	make1(notify.WebhookAutoDisableAfter - 1)
	if res := w.pass(); res.Dead != notify.WebhookAutoDisableAfter-1 || res.AutoDisabled != 0 {
		t.Fatalf("pass %+v", res)
	}
	if dead() != notify.WebhookAutoDisableAfter-1 {
		t.Fatalf("dead = %d", dead())
	}
	// A delivered one resets the count: nine more dead do not switch it off.
	w.recv.setStatus(200)
	make1(1)
	w.pass()
	if dead() != 0 {
		t.Fatalf("count after a sent = %d", dead())
	}
	w.recv.setStatus(410)
	make1(notify.WebhookAutoDisableAfter - 1)
	w.pass()
	var enabled bool
	_ = w.pool.QueryRow(ctx, `SELECT enabled FROM outbound_webhooks WHERE id = $1`, v.ID).Scan(&enabled)
	if !enabled {
		t.Fatal("switched off one dead delivery early")
	}
	// The tenth in a row switches it off, with one event, and only this webhook.
	events0 := w.countEvents("webhook.updated")
	make1(1)
	if res := w.pass(); res.AutoDisabled != 1 {
		t.Fatalf("pass %+v", res)
	}
	var at *time.Time
	_ = w.pool.QueryRow(ctx, `SELECT enabled, auto_disabled_at FROM outbound_webhooks WHERE id = $1`, v.ID).Scan(&enabled, &at)
	if enabled || at == nil {
		t.Fatalf("enabled %v at %v", enabled, at)
	}
	if got := w.countEvents("webhook.updated") - events0; got != 1 {
		t.Fatalf("%d events, want 1", got)
	}
	var payload string
	_ = w.pool.QueryRow(ctx, `SELECT payload::text FROM events WHERE type = 'webhook.updated' ORDER BY seq DESC LIMIT 1`).Scan(&payload)
	if !strings.Contains(payload, `"auto_disabled"`) || !strings.Contains(payload, v.ID.String()) || strings.Contains(payload, "example.com") {
		t.Fatalf("payload %s", payload)
	}
	var otherEnabled bool
	_ = w.pool.QueryRow(ctx, `SELECT enabled FROM outbound_webhooks WHERE id = $1`, other.ID).Scan(&otherEnabled)
	if !otherEnabled {
		t.Fatal("the other webhook was switched off")
	}
	// A rename of the auto-disabled webhook keeps its waiting deliveries (T124 #5).
	w.exec(`UPDATE outbound_webhook_deliveries SET state = 'pending' WHERE id = (SELECT id FROM outbound_webhook_deliveries WHERE webhook_id = $1 LIMIT 1)`, v.ID)
	openRows := func() int {
		var n int
		if err := w.pool.QueryRow(ctx, `SELECT count(*) FROM outbound_webhook_deliveries WHERE webhook_id = $1 AND state IN ('pending', 'sending')`, v.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if openRows() != 1 {
		t.Fatalf("setup: %d open rows", openRows())
	}
	renamed := "Flaky renamed"
	if _, err := w.admin.Patch(ctx, w.org.ID, v.ID, w.user["chen"], notify.WebhookPatchInput{Name: &renamed}); err != nil {
		t.Fatal(err)
	}
	if openRows() != 1 {
		t.Fatalf("a rename of an auto-disabled webhook deleted its waiting deliveries")
	}
	// Switching it on again clears the mark and the count.
	if _, err := w.admin.Patch(ctx, w.org.ID, v.ID, w.user["chen"], notify.WebhookPatchInput{Enabled: ptrBool(true)}); err != nil {
		t.Fatal(err)
	}
	if got, err := w.admin.Get(ctx, w.org.ID, v.ID); err != nil || got.AutoDisabledAt != nil || !got.Enabled || dead() != 0 {
		t.Fatalf("after enable: %+v %v dead %d", got, err, dead())
	}
}

func TestWebhook_RedeliverDeadAndSkipped(t *testing.T) {
	w := newWebhookWorld(t)
	ctx := context.Background()
	v := w.hook("Re", w.team, []string{"issue"})
	w.createIssue("chen", tracker.CreateIssueInput{Title: "x"})
	w.dispatch()
	w.recv.setStatus(410)
	w.pass()
	w.want("issue.created:dead")
	var id string
	_ = w.pool.QueryRow(ctx, `SELECT id::text FROM outbound_webhook_deliveries`).Scan(&id)
	first := w.recv.got()
	if len(first) != 1 {
		t.Fatalf("hits %d", len(first))
	}
	// A day passes (the 24 hour expiry of a pending row): the redelivered row
	// must not expire at once, it counts from the redelivery.
	w.clk.advance(48 * time.Hour)
	w.recv.setStatus(200)
	deliveries := func() []notify.WebhookDeliveryView {
		l, err := w.admin.Deliveries(ctx, w.org.ID, v.ID, notify.WebhookDeliveryQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return l.Items
	}
	dv := deliveries()[0]
	got, err := w.admin.Redeliver(ctx, w.org.ID, v.ID, dv.ID, w.user["chen"])
	if err != nil || got.State != "pending" || got.RedeliveredAt == nil || got.SkipReason != nil {
		t.Fatalf("redeliver: %+v %v", got, err)
	}
	if res := w.pass(); res.Sent != 1 || res.Expired != 0 {
		t.Fatalf("pass %+v", res)
	}
	hits := w.recv.got()
	if len(hits) != 2 || hits[1].Header.Get("Launchpad-Delivery") != hits[0].Header.Get("Launchpad-Delivery") ||
		hits[1].Header.Get("Launchpad-Delivery") != id {
		t.Fatalf("the redelivery changed the delivery id")
	}
	w.want("issue.created:sent")
	// A sent row cannot be sent again.
	if _, err := w.admin.Redeliver(ctx, w.org.ID, v.ID, dv.ID, w.user["chen"]); err == nil {
		t.Fatal("a sent delivery was redelivered")
	}
	// A skipped row (a team archived is skipped gone) can; the sender re-checks.
	w.exec(`UPDATE outbound_webhook_deliveries SET state = 'skipped', skip_reason = 'rate_cap', sent_at = NULL`)
	w.exec(`UPDATE outbound_webhooks SET resources = '{}'`)
	if _, err := w.admin.Redeliver(ctx, w.org.ID, v.ID, dv.ID, w.user["chen"]); err != nil {
		t.Fatal(err)
	}
	w.pass() // the resource is no longer ticked: skipped again, never posted
	w.want("issue.created:skipped:not_selected")
	if n := len(w.recv.got()); n != 2 {
		t.Fatalf("a re-check was bypassed: %d hits", n)
	}
}

func TestWebhook_DeliveryPagingAndFilter(t *testing.T) {
	w := newWebhookWorld(t)
	ctx := context.Background()
	v := w.hook("Pg", w.team, []string{"issue"})
	for i := 0; i < 5; i++ {
		state := "sent"
		if i%2 == 1 {
			state = "dead"
		}
		w.exec(`INSERT INTO outbound_webhook_deliveries (org_id, webhook_id, event_seq, event_type, state, created_at, next_attempt_at, sent_at)
			VALUES ($1, $2, $3, 'issue.updated', $4, now(), now(), CASE WHEN $4 = 'sent' THEN now() END)`, w.org.ID, v.ID, i+1, state)
	}
	// Same created_at on every row: the id breaks the tie, no row is lost or doubled.
	seen := map[string]bool{}
	cursor := ""
	for i := 0; i < 10; i++ {
		l, err := w.admin.Deliveries(ctx, w.org.ID, v.ID, notify.WebhookDeliveryQuery{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range l.Items {
			if seen[it.ID.String()] {
				t.Fatalf("row twice")
			}
			seen[it.ID.String()] = true
		}
		if l.NextCursor == nil {
			break
		}
		cursor = *l.NextCursor
	}
	if len(seen) != 5 {
		t.Fatalf("saw %d rows", len(seen))
	}
	l, err := w.admin.Deliveries(ctx, w.org.ID, v.ID, notify.WebhookDeliveryQuery{State: "dead"})
	if err != nil || len(l.Items) != 2 {
		t.Fatalf("dead: %+v %v", l, err)
	}
}

func (w *whworld) countEvents(typ string) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE type = $1`, typ).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// Several counts race to the tenth dead delivery: exactly one switches the
// webhook off, with exactly one event and one auto_disabled_at (T124 #5).
func TestWebhook_ConcurrentDeadCountsSwitchOffOnce(t *testing.T) {
	w := newWebhookWorld(t)
	ctx := context.Background()
	v := w.hook("Race", w.team, []string{"issue"})
	w.exec(`UPDATE outbound_webhooks SET consecutive_dead = $2 WHERE id = $1`, v.ID, notify.WebhookAutoDisableAfter-1)
	events0 := w.countEvents("webhook.updated")
	stamp := w.clk.now() // the SAME stamp for every caller: the worst case
	const n = 8
	var wg sync.WaitGroup
	offs := make(chan bool, n)
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			off, err := notify.CountWebhookDeadForTest(ctx, w.pool, w.org.ID, v.ID, stamp)
			offs <- off
			errs <- err
		}()
	}
	wg.Wait()
	close(offs)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var switched int
	for off := range offs {
		if off {
			switched++
		}
	}
	if switched != 1 {
		t.Fatalf("%d callers switched it off, want 1", switched)
	}
	if got := w.countEvents("webhook.updated") - events0; got != 1 {
		t.Fatalf("%d auto_disabled events, want 1", got)
	}
	var enabled bool
	var at *time.Time
	if err := w.pool.QueryRow(ctx, `SELECT enabled, auto_disabled_at FROM outbound_webhooks WHERE id = $1`, v.ID).Scan(&enabled, &at); err != nil || enabled || at == nil || !at.Equal(stamp.Truncate(time.Microsecond)) {
		t.Fatalf("enabled %v at %v (%v)", enabled, at, err)
	}
}
