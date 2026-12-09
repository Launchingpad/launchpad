package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/platform"
)

// WebhookSender sends the outbound_webhook_deliveries rows the dispatcher made
// (LAUN-312, decisions-T90 #15 to #19). It has the policy of the chat sender
// (the same constants and the same guarded client) on its own table and lock.
// No write path calls it.
type WebhookSender struct {
	pool   *pgxpool.Pool
	q      *dbq.Queries
	log    *slog.Logger
	keys   *platform.WebhookKeyring
	poster *WebhookPoster
	now    func() time.Time
	budget time.Duration
}

// NewWebhookSender returns a sender. keys may be nil (rows are then skipped as
// unreadable).
func NewWebhookSender(pool *pgxpool.Pool, log *slog.Logger, keys *platform.WebhookKeyring, poster *WebhookPoster) *WebhookSender {
	return &WebhookSender{pool: pool, q: dbq.New(pool), log: log, keys: keys, poster: poster, now: time.Now, budget: ChatPassBudget}
}

// SetClock sets the clock (tests).
func (s *WebhookSender) SetClock(now func() time.Time) { s.now = now }

// SetBudget sets the wall-clock budget of one pass (tests).
func (s *WebhookSender) SetBudget(d time.Duration) { s.budget = d }

// Run sends at boot and every interval until ctx ends. It logs counts only.
func (s *WebhookSender) Run(ctx context.Context, interval time.Duration) {
	once := func() {
		defer func() {
			if r := recover(); r != nil {
				s.log.ErrorContext(ctx, "webhook sender panicked", "panic", fmt.Sprint(r))
			}
		}()
		res, err := s.RunOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.log.ErrorContext(ctx, "webhook sender failed; retrying on the next tick", "err", err)
		}
		attrs := []any{"sent", res.Sent, "skipped", res.Skipped, "retry", res.Retried, "dead", res.Dead,
			"expired", res.Expired, "recovered", res.Recovered, "auto_disabled", res.AutoDisabled}
		switch {
		case res.Retried+res.Dead+res.AutoDisabled > 0:
			s.log.WarnContext(ctx, "webhook sender: some deliveries failed", attrs...)
		case res.Sent+res.Skipped+res.Expired+res.Recovered > 0:
			s.log.InfoContext(ctx, "webhook sender", attrs...)
		}
	}
	once()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			once()
		}
	}
}

// RunOnce is one pass: lock, recover, expire, prune, claim, deliver.
func (s *WebhookSender) RunOnce(ctx context.Context) (ChatResult, error) {
	var res ChatResult
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return res, fmt.Errorf("acquire: %w", err)
	}
	defer conn.Release()
	lockq := dbq.New(conn)
	locked, err := lockq.TryLockWebhookSender(ctx)
	if err != nil {
		return res, fmt.Errorf("lock: %w", err)
	}
	if !locked {
		return res, nil
	}
	res.Locked = true
	defer func() {
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if ok, err := lockq.UnlockWebhookSender(uctx); err != nil || !ok {
			_ = conn.Hijack().Close(uctx)
		}
	}()

	now := s.now()
	n, err := s.q.RecoverStuckOutboundDeliveries(ctx, now.Add(-StuckAfter))
	if err != nil {
		return res, fmt.Errorf("recover: %w", err)
	}
	res.Recovered = int(n)
	if n, err = s.q.ExpireOutboundDeliveries(ctx, dbq.ExpireOutboundDeliveriesParams{Now: now, Cutoff: now.Add(-ChatRowTTL)}); err != nil {
		return res, fmt.Errorf("expire: %w", err)
	}
	res.Expired = int(n)
	if n, err = s.q.PruneOutboundDeliveries(ctx, dbq.PruneOutboundDeliveriesParams{Cutoff: now.Add(-ChatRetention), BatchSize: chatPruneBatch}); err != nil {
		return res, fmt.Errorf("prune: %w", err)
	}
	res.Pruned = int(n)
	// A retired previous secret leaves the database once its window is over.
	if _, err = s.q.ClearExpiredOutboundWebhookPrevSecrets(ctx, &now); err != nil {
		return res, fmt.Errorf("clear previous secrets: %w", err)
	}

	rows, err := s.claim(ctx, now)
	if err != nil {
		return res, fmt.Errorf("claim: %w", err)
	}
	var errs []error
	deadline := time.Now().Add(s.budget)
	down := map[uuid.UUID]bool{} // webhooks that were unreachable in this pass
	for _, r := range rows {
		if ctx.Err() != nil {
			break
		}
		if down[r.WebhookID] || !time.Now().Before(deadline) {
			rctx, cancel := recordCtx(ctx)
			n, err := s.q.ReleaseOutboundDelivery(rctx, dbq.ReleaseOutboundDeliveryParams{OrgID: r.OrgID, ID: r.ID})
			cancel()
			res.Released += int(n)
			if err != nil {
				errs = append(errs, err)
			}
			continue
		}
		if err := s.sendRow(ctx, r, &res, down); err != nil {
			errs = append(errs, err)
		}
	}
	return res, errors.Join(errs...)
}

func (s *WebhookSender) claim(ctx context.Context, now time.Time) ([]dbq.ListDueOutboundDeliveriesRow, error) {
	var out []dbq.ListDueOutboundDeliveriesRow
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		out = nil
		q := s.q.WithTx(tx)
		rows, err := q.ListDueOutboundDeliveries(ctx, dbq.ListDueOutboundDeliveriesParams{Now: now, PerOrg: ChatPerOrgPerPass, MaxRows: ChatDueLimit})
		if err != nil {
			return err
		}
		perOrg := map[uuid.UUID]int{}
		for _, r := range rows {
			if perOrg[r.OrgID] >= ChatPerOrgPerPass {
				continue
			}
			n, err := q.ClaimOutboundDelivery(ctx, dbq.ClaimOutboundDeliveryParams{OrgID: r.OrgID, ID: r.ID, Now: now})
			if err != nil {
				return err
			}
			if n == 0 {
				continue
			}
			perOrg[r.OrgID]++
			out = append(out, r)
		}
		return nil
	})
	return out, err
}

// countDeadDelivery counts one dead delivery on the webhook inside the caller's
// transaction. The webhook row is locked first, so concurrent callers run one
// after the other and exactly the one that sees it enabled and switches it off
// emits the event (T124 #5). It reports whether this call switched it off.
func countDeadDelivery(ctx context.Context, q *dbq.Queries, org, id uuid.UUID, stamp time.Time) (bool, error) {
	cur, err := q.GetOutboundWebhookForUpdate(ctx, dbq.GetOutboundWebhookForUpdateParams{OrgID: org, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // the webhook was removed meanwhile
	}
	if err != nil {
		return false, fmt.Errorf("webhook: %w", err)
	}
	row, err := q.CountDeadOutboundDelivery(ctx, dbq.CountDeadOutboundDeliveryParams{OrgID: org, ID: id, Limit: WebhookAutoDisableAfter, Now: stamp})
	if err != nil {
		return false, fmt.Errorf("count dead: %w", err)
	}
	if cur.Enabled && !row.Enabled {
		return true, emitWebhook(ctx, q, org, nil, "auto_disabled", row)
	}
	return false, nil
}

// webhookBody builds the body of a delivery from the stored event (T90 #10,
// #13): the envelope with the allowlisted data. teamID is the webhook's team.
func webhookBody(deliveryID, org, team uuid.UUID, ev dbq.GetEventForWebhookSystemRow) ([]byte, error) {
	env := WebhookEnvelope{ID: deliveryID, Type: ev.Type, CreatedAt: ev.CreatedAt.UTC(), OrgID: org, TeamID: team, Seq: ev.Seq,
		Entity: WebhookEntity{Type: ev.EntityType, ID: ev.EntityID}, ActorID: ev.ActorID, Data: webhookData(ev.Payload)}
	b, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	if len(b) > WebhookMaxBody {
		return nil, errors.New("body too large")
	}
	return b, nil
}

// sendRow re-checks, builds and posts one row (decisions-T90 #17), then
// records the result. A database error leaves the row in sending.
func (s *WebhookSender) sendRow(ctx context.Context, r dbq.ListDueOutboundDeliveriesRow, res *ChatResult, down map[uuid.UUID]bool) error {
	rctx, cancel := recordCtx(ctx)
	defer cancel()
	now := s.now()
	skip := func(reason string) error {
		n, err := s.q.SkipOutboundDelivery(rctx, dbq.SkipOutboundDeliveryParams{OrgID: r.OrgID, ID: r.ID, Reason: &reason, Now: now})
		res.Skipped += int(n)
		return err
	}

	hook, err := s.q.GetOutboundWebhookForSend(ctx, dbq.GetOutboundWebhookForSendParams{OrgID: r.OrgID, ID: r.WebhookID})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !hook.Enabled) {
		return skip("disabled")
	}
	if err != nil {
		return fmt.Errorf("webhook: %w", err)
	}
	team, err := s.q.GetTeamByIDSystem(ctx, dbq.GetTeamByIDSystemParams{OrgID: r.OrgID, ID: hook.TeamID})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && team.ArchivedAt != nil) {
		return skip("gone")
	}
	if err != nil {
		return fmt.Errorf("team: %w", err)
	}
	if !webhookWantsType(hook.Resources, hook.EventTypes, r.EventType) {
		return skip("not_selected")
	}
	rawURL, err := openWebhookURL(s.keys, hook)
	var secrets []string
	if err == nil {
		secrets, err = openWebhookSecrets(s.keys, hook, now)
	}
	if err != nil {
		if rerr := recordWebhookResult(rctx, s.q, r.OrgID, r.WebhookID, now, nil, ChatUnreadable); rerr != nil {
			return fmt.Errorf("record result: %w", rerr)
		}
		return skip("unreadable")
	}
	ev, err := s.q.GetEventForWebhookSystem(ctx, dbq.GetEventForWebhookSystemParams{OrgID: r.OrgID, Seq: r.EventSeq})
	if errors.Is(err, pgx.ErrNoRows) {
		return skip("gone")
	}
	if err != nil {
		return fmt.Errorf("event: %w", err)
	}
	since := now.Add(-ChatRateWindow)
	sent, err := s.q.CountRecentOutboundDeliveries(ctx, dbq.CountRecentOutboundDeliveriesParams{OrgID: r.OrgID, WebhookID: r.WebhookID, Since: &since})
	if err != nil {
		return fmt.Errorf("rate count: %w", err)
	}
	if sent >= WebhookRateCap {
		return skip("rate_cap")
	}
	body, err := webhookBody(r.ID, r.OrgID, hook.TeamID, ev)
	if err != nil {
		return skip("gone") // cannot happen for an allowlisted payload; never loops
	}

	status, perr := s.poster.Post(ctx, rawURL, secrets, r.EventType, r.ID, body, now)
	var st *int32
	if status > 0 {
		v := int32(status)
		st = &v
	}
	if perr == nil {
		at := s.now()
		n, err := s.q.MarkOutboundDeliverySent(rctx, dbq.MarkOutboundDeliverySentParams{OrgID: r.OrgID, ID: r.ID, Now: &at, LastStatus: st})
		if err != nil {
			return fmt.Errorf("record sent: %w", err)
		}
		if n > 0 {
			res.Sent++
		}
		if err := recordWebhookResult(rctx, s.q, r.OrgID, r.WebhookID, at, &status, ""); err != nil {
			return fmt.Errorf("record result: %w", err)
		}
		return nil
	}
	se := &ChatError{Word: ChatUnreachable}
	errors.As(perr, &se)
	if se.Word == ChatUnreachable || se.Word == ChatRateLimited || se.RetryAfter > 0 {
		down[r.WebhookID] = true
	}
	attempts := r.Attempts + 1
	state, next := "pending", now.Add(RetryDelays[min(int(attempts), len(RetryDelays))-1])
	if se.RetryAfter > 0 {
		next = now.Add(max(se.RetryAfter, next.Sub(now)))
	}
	if int(attempts) >= MaxAttempts || se.permanent() {
		state, next = "dead", now
		res.Dead++
	} else {
		res.Retried++
	}
	// One transaction: the delivery's failure, the webhook's last result and,
	// when the delivery died, the dead count with the auto-disable (T124 #5),
	// whose event is the last statement.
	var autoOff bool
	stamp := now.Truncate(time.Microsecond) // Postgres keeps microseconds
	err = database.InTx(rctx, s.pool, func(tx pgx.Tx) error {
		autoOff = false
		q := s.q.WithTx(tx)
		n, err := q.FailOutboundDelivery(rctx, dbq.FailOutboundDeliveryParams{
			OrgID: r.OrgID, ID: r.ID, Attempts: attempts, State: state, NextAttemptAt: next, LastError: &se.Word, LastStatus: st,
		})
		if err != nil {
			return fmt.Errorf("record failure: %w", err)
		}
		if err := recordWebhookResult(rctx, q, r.OrgID, r.WebhookID, now, &status, se.Word); err != nil {
			return fmt.Errorf("record result: %w", err)
		}
		if state != "dead" || n == 0 {
			return nil
		}
		autoOff, err = countDeadDelivery(rctx, q, r.OrgID, r.WebhookID, stamp)
		return err
	})
	if err != nil {
		return err
	}
	if autoOff {
		res.AutoDisabled++
		s.log.WarnContext(ctx, "webhook switched off after dead deliveries", "org_id", r.OrgID, "webhook_id", r.WebhookID)
	}
	return nil
}
