package notify

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
)

// WebhookDispatcher reads the change feed and makes the delivery rows of the
// org's outbound webhooks (LAUN-312, decisions-T90 #14). It has its OWN cursor
// (webhook_cursors), its own org lock and its own transaction, so a slow or
// broken webhook never holds back the notification consumer, and the other
// way round. No write path calls it: it only reads `events` and writes
// deliveries and its cursor.
type WebhookDispatcher struct {
	pool *pgxpool.Pool
	q    *dbq.Queries
	log  *slog.Logger
	now  func() time.Time
}

// NewWebhookDispatcher returns a dispatcher on pool.
func NewWebhookDispatcher(pool *pgxpool.Pool, log *slog.Logger) *WebhookDispatcher {
	return &WebhookDispatcher{pool: pool, q: dbq.New(pool), log: log, now: time.Now}
}

// SetClock sets the clock behind the stale-event rule (tests).
func (d *WebhookDispatcher) SetClock(now func() time.Time) { d.now = now }

// WebhookDispatchResult counts what one run did.
type WebhookDispatchResult struct {
	Orgs       int // orgs this run held the lock for
	Events     int // events read
	Stale      int // events too old to deliver
	Deliveries int // delivery rows made
}

func (r *WebhookDispatchResult) add(o WebhookDispatchResult) {
	r.Orgs += o.Orgs
	r.Events += o.Events
	r.Stale += o.Stale
	r.Deliveries += o.Deliveries
}

// Run dispatches at boot, then on every wake-up and every interval, until ctx
// ends. A panic is recovered per run and logged; the loop goes on.
func (d *WebhookDispatcher) Run(ctx context.Context, wake <-chan struct{}, interval time.Duration) {
	once := func() {
		defer func() {
			if r := recover(); r != nil {
				d.log.ErrorContext(ctx, "webhook dispatcher panicked", "panic", fmt.Sprint(r))
			}
		}()
		res, err := d.RunOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			d.log.ErrorContext(ctx, "webhook dispatcher failed; retrying on the next tick", "err", err)
		}
		if res.Deliveries+res.Stale > 0 {
			d.log.InfoContext(ctx, "webhook dispatcher", "events", res.Events, "deliveries", res.Deliveries, "stale", res.Stale)
		}
	}
	once()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
			once()
		case <-t.C:
			once()
		}
	}
}

// RunOnce dispatches every org until each has no more events. The errors of
// single orgs are joined by the caller's log; one broken org does not stop the others.
func (d *WebhookDispatcher) RunOnce(ctx context.Context) (WebhookDispatchResult, error) {
	orgs, err := d.q.ListOrgIDs(ctx)
	if err != nil {
		return WebhookDispatchResult{}, fmt.Errorf("list orgs: %w", err)
	}
	var total WebhookDispatchResult
	var first error
	for _, org := range orgs {
		for ctx.Err() == nil {
			res, more, err := d.DispatchOrg(ctx, org)
			total.add(res)
			if err != nil {
				if first == nil {
					first = fmt.Errorf("org %s: %w", org, err)
				}
				break
			}
			if !more {
				break
			}
		}
	}
	return total, first
}

// webhookWantsType is T90 #11 with T124 #3: the event's resource is ticked and,
// when the webhook is narrowed to event types, the type is one of them.
func webhookWantsType(resources, eventTypes []string, eventType string) bool {
	if !slices.Contains(resources, WebhookResourceOf(eventType)) {
		return false
	}
	return len(eventTypes) == 0 || slices.Contains(eventTypes, eventType)
}

// webhookMatchesScope is T90 #12: an event reaches a webhook of team when its
// stored scope names the team. Scope any: the team is in the list. Scope all:
// the list is exactly the team (a webhook sees one team, a relation between
// two teams needs a viewer of both). Scope org, admin and legacy: never.
func webhookMatchesScope(scope string, teams []uuid.UUID, team uuid.UUID) bool {
	switch scope {
	case events.ScopeKindAny:
		return slices.Contains(teams, team)
	case events.ScopeKindAll:
		return len(teams) == 1 && teams[0] == team
	}
	return false
}

// DispatchOrg is one transaction for one org: take the try lock, read up to
// BatchSize events after the cursor, make the delivery rows, advance the
// cursor, commit. more is true when the batch was full.
func (d *WebhookDispatcher) DispatchOrg(ctx context.Context, org uuid.UUID) (res WebhookDispatchResult, more bool, err error) {
	if err := d.q.InsertWebhookCursor(ctx, org); err != nil {
		return res, false, fmt.Errorf("cursor: %w", err)
	}
	err = database.InTx(ctx, d.pool, func(tx pgx.Tx) error {
		res = WebhookDispatchResult{} // a retried closure never double counts
		q := d.q.WithTx(tx)
		locked, err := q.TryLockWebhookDispatchOrg(ctx, org.String())
		if err != nil {
			return fmt.Errorf("lock: %w", err)
		}
		if !locked {
			return nil
		}
		res.Orgs = 1
		cur, err := q.LockWebhookCursor(ctx, org)
		if err != nil {
			return fmt.Errorf("read cursor: %w", err)
		}
		evs, err := q.ListEventsForWebhooksSystem(ctx, dbq.ListEventsForWebhooksSystemParams{OrgID: org, Seq: cur.LastSeq, Limit: BatchSize})
		if err != nil {
			return fmt.Errorf("read events: %w", err)
		}
		more = len(evs) == BatchSize
		if len(evs) == 0 {
			return nil
		}
		hooks, err := q.ListEnabledOutboundWebhooksForDispatch(ctx, org)
		if err != nil {
			return fmt.Errorf("read webhooks: %w", err)
		}
		cutoff := d.now().Add(-StaleAfter)
		for _, ev := range evs {
			res.Events++
			resource := WebhookResourceOf(ev.Type)
			if resource == "" || len(hooks) == 0 {
				continue
			}
			if ev.CreatedAt.Before(cutoff) {
				res.Stale++
				continue
			}
			for _, h := range hooks {
				if !webhookWantsType(h.Resources, h.EventTypes, ev.Type) || ev.CreatedAt.Before(h.CreatedAt) ||
					!webhookMatchesScope(ev.Scope, ev.TeamIds, h.TeamID) {
					continue
				}
				_, err := q.InsertOutboundDelivery(ctx, dbq.InsertOutboundDeliveryParams{OrgID: org, WebhookID: h.ID, EventSeq: ev.Seq, EventType: ev.Type})
				if err == pgx.ErrNoRows { // a replay: the row exists
					continue
				}
				if err != nil {
					return fmt.Errorf("event %d: %w", ev.Seq, err)
				}
				res.Deliveries++
			}
		}
		return q.AdvanceWebhookCursor(ctx, dbq.AdvanceWebhookCursorParams{OrgID: org, LastSeq: evs[len(evs)-1].Seq})
	})
	if err != nil {
		return WebhookDispatchResult{}, false, err
	}
	return res, more, nil
}
