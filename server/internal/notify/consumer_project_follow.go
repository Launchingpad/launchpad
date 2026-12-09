package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/dbq"
	"devops/internal/events"
)

// Project follows in the consumer (LAUN-277, docs/internal/decisions-T73-project-follow.md).
//
// Four things in a followed project make a project_follow notification, each
// behind its own choice of the follow: a new issue (created in the project, or
// moved into it), an issue completed or canceled, a new project update, a
// changed project description. The row is about the project; for an issue
// event it also names the issue, so the inbox and the mail check the issue's
// team as well as the project's teams. A follower who cannot see the project
// (or, for an issue, its team) gets nothing; so does the actor, an agent, a
// member who muted the issue, and a person this event already notified. The
// row holds ids and fixed words only. This code never fails an event: what it
// cannot read it skips, because processCore has made rows by now.

// Values of the "what" field of a project_follow notification's data.
const (
	WhatNewIssue    = "new_issue"
	WhatIssueClosed = "issue_closed"
	WhatUpdate      = "update"
	WhatDescription = "description"
)

type pfWhat struct {
	what string
	data map[string]any
	on   func(f dbq.ListProjectFollowersRow) bool
}

func (c *Consumer) processProjectFollows(ctx context.Context, q *dbq.Queries, org uuid.UUID, ev dbq.ListEventsAfterSystemRow) (notifs, emails, pushes int, err error) {
	var projectID uuid.UUID
	var issue *dbq.GetNotifyIssueRow
	var whats []pfWhat
	switch ev.Type {
	case events.IssueCreated, events.IssueUpdated:
		pl, perr := decodeIssuePayload(ev.Payload)
		if perr != nil {
			return 0, 0, 0, nil
		}
		is, err := q.GetNotifyIssue(ctx, dbq.GetNotifyIssueParams{OrgID: org, ID: ev.EntityID})
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, 0, 0, nil
		}
		if err != nil {
			return 0, 0, 0, err
		}
		if is.ProjectID == nil || is.IssueArchivedAt != nil || is.TeamArchivedAt != nil {
			return 0, 0, 0, nil
		}
		issue, projectID = &is, *is.ProjectID
		if ev.Type == events.IssueCreated || slices.Contains(pl.changes, "projectId") {
			whats = append(whats, pfWhat{what: WhatNewIssue, data: map[string]any{"what": WhatNewIssue},
				on: func(f dbq.ListProjectFollowersRow) bool { return f.NewIssues }})
		}
		if ev.Type == events.IssueUpdated && slices.Contains(pl.changes, "state") && pl.toState != nil {
			typ, err := q.GetNotifyStateType(ctx, dbq.GetNotifyStateTypeParams{OrgID: org, ID: *pl.toState})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return 0, 0, 0, err
			}
			if err == nil && (typ == "completed" || typ == "canceled") {
				whats = append(whats, pfWhat{what: WhatIssueClosed, data: map[string]any{"what": WhatIssueClosed, "stateType": typ},
					on: func(f dbq.ListProjectFollowersRow) bool { return f.ClosedIssues }})
			}
		}
	case events.ProjectUpdateCreated:
		var pl struct {
			ProjectID *uuid.UUID `json:"projectId"`
		}
		if json.Unmarshal(ev.Payload, &pl) != nil || pl.ProjectID == nil {
			return 0, 0, 0, nil
		}
		projectID = *pl.ProjectID
		whats = append(whats, pfWhat{what: WhatUpdate, data: map[string]any{"what": WhatUpdate, "updateId": ev.EntityID},
			on: func(f dbq.ListProjectFollowersRow) bool { return f.Updates }})
	case events.ProjectUpdated:
		var pl struct {
			Changes []string `json:"changes"`
		}
		if json.Unmarshal(ev.Payload, &pl) != nil || !slices.Contains(pl.Changes, "description") {
			return 0, 0, 0, nil
		}
		projectID = ev.EntityID
		whats = append(whats, pfWhat{what: WhatDescription, data: map[string]any{"what": WhatDescription},
			on: func(f dbq.ListProjectFollowersRow) bool { return f.DescriptionChanges }})
	default:
		return 0, 0, 0, nil
	}
	if len(whats) == 0 {
		return 0, 0, 0, nil
	}
	proj, err := q.GetNotifyProject(ctx, dbq.GetNotifyProjectParams{OrgID: org, ID: projectID})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && proj.ArchivedAt != nil) {
		return 0, 0, 0, nil
	}
	if err != nil {
		return 0, 0, 0, err
	}
	followers, err := q.ListProjectFollowers(ctx, dbq.ListProjectFollowersParams{OrgID: org, ProjectID: projectID})
	if err != nil {
		return 0, 0, 0, err
	}
	if len(followers) == 0 {
		return 0, 0, 0, nil
	}

	muted := map[uuid.UUID]bool{}
	if issue != nil {
		subs, err := q.ListIssueSubscriptions(ctx, dbq.ListIssueSubscriptionsParams{OrgID: org, IssueID: issue.ID})
		if err != nil {
			return 0, 0, 0, err
		}
		for _, sub := range subs {
			if sub.State == "muted" {
				muted[sub.UserID] = true
			}
		}
	}
	// One notification per person per event: whoever processCore notified is skipped.
	already, err := q.ListNotifiedUsersForEvent(ctx, dbq.ListNotifiedUsersForEventParams{OrgID: org, EventSeq: &ev.Seq})
	if err != nil {
		return 0, 0, 0, err
	}
	skip := map[uuid.UUID]bool{}
	for _, u := range already {
		skip[u] = true
	}

	pick := map[uuid.UUID][]pfWhat{}
	var ids []uuid.UUID
	for _, f := range followers {
		if skip[f.UserID] || muted[f.UserID] || (ev.ActorID != nil && f.UserID == *ev.ActorID) {
			continue
		}
		for _, w := range whats {
			if w.on(f) { // two facts (moved in and closed in one update) are two notifications
				if _, seen := pick[f.UserID]; !seen {
					ids = append(ids, f.UserID)
				}
				pick[f.UserID] = append(pick[f.UserID], w)
			}
		}
	}
	if len(ids) == 0 {
		return 0, 0, 0, nil
	}
	// The follower must see the project and, for an issue, the issue's team
	// (T20 #36, #61): a follow made before access was removed gives nothing.
	eligible, err := q.ListNotifyEligibleProjectUsers(ctx, dbq.ListNotifyEligibleProjectUsersParams{OrgID: org, UserIds: ids, ProjectID: projectID})
	if err != nil {
		return 0, 0, 0, err
	}
	if issue != nil && len(eligible) > 0 {
		eligible, err = q.ListNotifyEligibleUsers(ctx, dbq.ListNotifyEligibleUsersParams{OrgID: org, UserIds: eligible, TeamID: issue.TeamID})
		if err != nil {
			return 0, 0, 0, err
		}
	}
	if len(eligible) == 0 {
		return 0, 0, 0, nil
	}
	slices.SortFunc(eligible, compareUUID)
	rows, err := q.ListNotificationSettingsForUsers(ctx, dbq.ListNotificationSettingsForUsersParams{OrgID: org, UserIds: eligible})
	if err != nil {
		return 0, 0, 0, err
	}
	prefRows, err := q.ListNotificationUserSettingsForUsers(ctx, dbq.ListNotificationUserSettingsForUsersParams{OrgID: org, UserIds: eligible})
	if err != nil {
		return 0, 0, 0, err
	}
	devices, err := c.pushDevices(ctx, q, org, eligible)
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

	var issueID *uuid.UUID
	if issue != nil {
		id := issue.ID
		issueID = &id
	}
	seq := ev.Seq
	for _, u := range eligible {
		prefs, ok := prefsBy[u]
		if !ok {
			prefs = DefaultUserPrefs
		}
		r := Resolve(prefs, nil, EventProjectFollow, rowsBy[u])
		r.Push.On = r.Push.On && len(devices[u]) > 0
		if !r.Email.On && !r.Inbox.On && !r.Push.On {
			continue
		}
		for _, w := range pick[u] {
			raw, err := json.Marshal(w.data)
			if err != nil {
				return notifs, emails, pushes, fmt.Errorf("marshal notification data: %w", err)
			}
			pid := projectID
			n, err := q.InsertNotification(ctx, dbq.InsertNotificationParams{
				OrgID: org, RecipientID: u, Kind: string(EventProjectFollow), IssueID: issueID, ProjectID: &pid,
				ActorID: ev.ActorID, Data: raw, DedupeKey: fmt.Sprintf("evt:%d:%s:%s", ev.Seq, EventProjectFollow, w.what),
				EventSeq: &seq, Inbox: r.Inbox.On,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				continue // replay: already made, with its outbox row
			}
			if err != nil {
				return notifs, emails, pushes, err
			}
			notifs++
			if r.Email.On {
				if _, err := q.InsertNotificationEmail(ctx, dbq.InsertNotificationEmailParams{
					OrgID: org, NotificationID: n.ID, RecipientID: u, IssueID: issueID, ProjectID: &pid,
				}); err != nil {
					return notifs, emails, pushes, err
				}
				emails++
			}
			if r.Push.On {
				np, err := c.enqueuePush(ctx, q, org, n.ID, devices[u])
				pushes += np
				if err != nil {
					return notifs, emails, pushes, err
				}
			}
		}
	}
	return notifs, emails, pushes, nil
}
