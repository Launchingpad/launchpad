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

// Document subscriptions in the consumer (LAUN-395, docs/internal/decisions-T134-document-subscriptions.md).
//
// A subscriber of a document gets one document_update notification when the
// document's title or content is edited (what "edited") or when a comment is
// added on it (what "comment"). The row is about the document, in the inbox
// only: no mail, no push, no chat post, no webhook. It holds ids and one fixed
// word, never a title, a quote or a comment body. The actor, an agent and an
// inactive member get nothing, and neither does a subscriber who can no longer
// see the document (T20: checked live, on the parent chain). This code never
// fails an event: what it cannot read it skips.

// Values of the "what" field of a document_update notification's data.
const (
	WhatDocumentEdited  = "edited"
	WhatDocumentComment = "comment"
)

// EventDocumentUpdate is the kind of the row. It is not a settings event: the
// bell is the person's own switch (decisions-T134 #4).
const EventDocumentUpdate = "document_update"

func (c *Consumer) processDocumentSubscriptions(ctx context.Context, q *dbq.Queries, org uuid.UUID, ev dbq.ListEventsAfterSystemRow) (int, error) {
	var docID uuid.UUID
	var what string
	data := map[string]any{}
	switch ev.Type {
	case events.DocumentUpdated:
		var pl struct {
			Changes []string `json:"changes"`
		}
		if json.Unmarshal(ev.Payload, &pl) != nil || !(slices.Contains(pl.Changes, "title") || slices.Contains(pl.Changes, "content")) {
			return 0, nil
		}
		docID, what = ev.EntityID, WhatDocumentEdited
	case events.CommentCreated:
		var pl struct {
			DocumentID *uuid.UUID `json:"documentId"`
		}
		if json.Unmarshal(ev.Payload, &pl) != nil || pl.DocumentID == nil {
			return 0, nil
		}
		docID, what = *pl.DocumentID, WhatDocumentComment
		data["commentId"] = ev.EntityID
	default:
		return 0, nil
	}
	data["what"] = what
	subs, err := q.ListDocumentSubscribers(ctx, dbq.ListDocumentSubscribersParams{OrgID: org, DocumentID: docID})
	if err != nil {
		return 0, err
	}
	var ids []uuid.UUID
	for _, u := range subs {
		if ev.ActorID == nil || u != *ev.ActorID {
			ids = append(ids, u)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	eligible, err := documentEligibleUsers(ctx, q, org, docID, ids)
	if err != nil {
		return 0, err
	}
	slices.SortFunc(eligible, compareUUID)
	raw, err := json.Marshal(data)
	if err != nil {
		return 0, fmt.Errorf("marshal notification data: %w", err)
	}
	seq := ev.Seq
	made := 0
	for _, u := range eligible {
		_, err := q.InsertDocumentNotification(ctx, dbq.InsertDocumentNotificationParams{
			OrgID: org, RecipientID: u, DocumentID: &docID, ActorID: ev.ActorID, Data: raw,
			DedupeKey: fmt.Sprintf("evt:%d:%s:%s", ev.Seq, EventDocumentUpdate, what), EventSeq: &seq,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			continue // replay: already made
		}
		if err != nil {
			return made, err
		}
		made++
	}
	return made, nil
}

// documentEligibleUsers keeps the active, human members among users who see
// the document: an org-level document is seen by every member, a project
// parent follows the project's teams, a team, issue or cycle parent is one
// team (decisions-T100 #5, read live).
func documentEligibleUsers(ctx context.Context, q *dbq.Queries, org, doc uuid.UUID, users []uuid.UUID) ([]uuid.UUID, error) {
	row, err := q.GetDocumentParentSystem(ctx, dbq.GetDocumentParentSystemParams{OrgID: org, ID: doc})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, t := range []*uuid.UUID{row.TeamID, row.IssueTeamID, row.CycleTeamID, row.InitiativeTeamID} {
		if t != nil {
			return q.ListNotifyEligibleUsers(ctx, dbq.ListNotifyEligibleUsersParams{OrgID: org, UserIds: users, TeamID: *t})
		}
	}
	if row.ProjectID != nil {
		return q.ListNotifyEligibleProjectUsers(ctx, dbq.ListNotifyEligibleProjectUsersParams{OrgID: org, UserIds: users, ProjectID: *row.ProjectID})
	}
	return q.ListActiveHumanMembers(ctx, dbq.ListActiveHumanMembersParams{OrgID: org, UserIds: users})
}
