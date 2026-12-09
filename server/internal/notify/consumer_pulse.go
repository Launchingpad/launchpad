package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/dbq"
	"devops/internal/events"
)

// The Pulse summary in the consumer (LAUN-296, docs/internal/decisions-T87-pulse.md).
//
// A pulse.due event (the job, org scope, times only) makes one pulse_summary
// notification per person whose effective cadence asks for it: "weekdays" on
// every event (the window runs from dailySince), "mondays" on the Monday event
// only (from weeklySince). The summary holds two counts and the window: the
// updates of projects the person leads or follows with the updates choice on,
// by other people, in projects the person sees. No update, no notification.
// The dedupe key holds the person and the due time: one summary per person per
// period, also on replay. An agent or a deactivated member gets nothing
// (ListPulseRecipients).

const (
	cadenceWeekdays = "weekdays"
	cadenceMondays  = "mondays"
)

func (c *Consumer) processPulse(ctx context.Context, q *dbq.Queries, org uuid.UUID, ev dbq.ListEventsAfterSystemRow) (notifs, emails, pushes int, err error) {
	if ev.Type != events.PulseDue {
		return 0, 0, 0, nil
	}
	var pl struct {
		DueAt       time.Time  `json:"dueAt"`
		DailySince  time.Time  `json:"dailySince"`
		WeeklySince *time.Time `json:"weeklySince"`
	}
	if err := json.Unmarshal(ev.Payload, &pl); err != nil || pl.DueAt.IsZero() || pl.DailySince.IsZero() {
		return 0, 0, 0, poison{"bad pulse payload"}
	}
	recipients, err := q.ListPulseRecipients(ctx, org)
	if err != nil {
		return 0, 0, 0, err
	}
	type pick struct {
		user         uuid.UUID
		since        time.Time
		weekly       bool
		updates, prj int64
	}
	var picks []pick
	var ids []uuid.UUID
	for _, r := range recipients {
		var since time.Time
		weekly := false
		switch r.Cadence {
		case cadenceWeekdays:
			since = pl.DailySince
		case cadenceMondays:
			if pl.WeeklySince == nil {
				continue
			}
			since, weekly = *pl.WeeklySince, true
		default:
			continue
		}
		sum, err := q.CountPulseSummary(ctx, dbq.CountPulseSummaryParams{OrgID: org, UserID: r.UserID, Since: since, Until: pl.DueAt})
		if err != nil {
			return 0, 0, 0, err
		}
		if sum.Updates == 0 {
			continue
		}
		picks = append(picks, pick{user: r.UserID, since: since, weekly: weekly, updates: sum.Updates, prj: sum.Projects})
		ids = append(ids, r.UserID)
	}
	if len(picks) == 0 {
		return 0, 0, 0, nil
	}
	rows, err := q.ListNotificationSettingsForUsers(ctx, dbq.ListNotificationSettingsForUsersParams{OrgID: org, UserIds: ids})
	if err != nil {
		return 0, 0, 0, err
	}
	prefRows, err := q.ListNotificationUserSettingsForUsers(ctx, dbq.ListNotificationUserSettingsForUsersParams{OrgID: org, UserIds: ids})
	if err != nil {
		return 0, 0, 0, err
	}
	devices, err := c.pushDevices(ctx, q, org, ids)
	if err != nil {
		return 0, 0, 0, err
	}
	rowsBy := map[uuid.UUID][]dbq.NotificationSetting{}
	for _, r := range rows {
		rowsBy[r.UserID] = append(rowsBy[r.UserID], r)
	}
	prefsBy := map[uuid.UUID]UserPrefs{}
	for _, r := range prefRows {
		prefsBy[r.UserID] = UserPrefs{EmailEnabled: r.EmailEnabled, IncludeExcerpt: r.IncludeExcerpt}
	}
	seq := ev.Seq
	for _, p := range picks {
		prefs, ok := prefsBy[p.user]
		if !ok {
			prefs = DefaultUserPrefs
		}
		r := Resolve(prefs, nil, EventPulseSummary, rowsBy[p.user])
		r.Push.On = r.Push.On && len(devices[p.user]) > 0
		if !r.Email.On && !r.Inbox.On && !r.Push.On {
			continue
		}
		raw, err := json.Marshal(map[string]any{
			"updates": p.updates, "projects": p.prj, "weekly": p.weekly,
			"since": p.since.UTC().Format(time.RFC3339), "until": pl.DueAt.UTC().Format(time.RFC3339),
		})
		if err != nil {
			return notifs, emails, pushes, fmt.Errorf("marshal notification data: %w", err)
		}
		n, err := q.InsertNotification(ctx, dbq.InsertNotificationParams{
			OrgID: org, RecipientID: p.user, Kind: string(EventPulseSummary), Data: raw,
			DedupeKey: fmt.Sprintf("pulse:%s:%d", p.user, pl.DueAt.Unix()), EventSeq: &seq, Inbox: r.Inbox.On,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			continue // replay: already made, with its outbox row
		}
		if err != nil {
			return notifs, emails, pushes, err
		}
		notifs++
		if r.Email.On {
			if _, err := q.InsertNotificationEmail(ctx, dbq.InsertNotificationEmailParams{OrgID: org, NotificationID: n.ID, RecipientID: p.user}); err != nil {
				return notifs, emails, pushes, err
			}
			emails++
		}
		if r.Push.On {
			np, err := c.enqueuePush(ctx, q, org, n.ID, devices[p.user])
			pushes += np
			if err != nil {
				return notifs, emails, pushes, err
			}
		}
	}
	return notifs, emails, pushes, nil
}
