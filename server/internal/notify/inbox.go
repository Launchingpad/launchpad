package notify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/httpx"
)

// The inbox (LAUN-35, docs/internal/decisions-T13-notifications.md #27-#31).
// Every method works on the caller's own rows in one org and only on rows
// with inbox = true: an email-only row is never read, changed or counted.

// Inbox list limits (#27).
const (
	InboxDefaultLimit = 30
	InboxMaxLimit     = 100
)

// InboxActor is the person who caused a notification.
type InboxActor struct {
	ID       uuid.UUID `json:"id"`
	Username string    `json:"username"`
	Name     string    `json:"name"`
}

// InboxIssue is the issue a notification is about, as it is now.
type InboxIssue struct {
	ID         uuid.UUID `json:"id"`
	Identifier string    `json:"identifier"`
	Title      string    `json:"title"`
	TeamKey    string    `json:"teamKey"`
	StateName  string    `json:"stateName"`
	// Priority is 0 (none) to 4 (low), as on the issue; Assignee is null when nobody holds it (LAUN-362).
	Priority int         `json:"priority"`
	Assignee *InboxActor `json:"assignee"`
}

// InboxProject is the project a project_update_due notification is about.
type InboxProject struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// InboxDocument is the document a document reminder or a document_update
// notification (LAUN-395) is about, as it is now.
type InboxDocument struct {
	ID    uuid.UUID `json:"id"`
	Title string    `json:"title"`
}

// InboxData holds what the cause adds: the comment id of a comment or a
// mention, and the state names of a state change. No text of a comment or a
// description (#29).
type InboxData struct {
	CommentID     *uuid.UUID `json:"commentId,omitempty"`
	FromStateName *string    `json:"fromStateName,omitempty"`
	ToStateName   *string    `json:"toStateName,omitempty"`
	// Outcome is the fixed word of a change_request notification (LAUN-311).
	Outcome string `json:"outcome,omitempty"`
	// What and StateType are set for a project_follow notification (LAUN-277):
	// new_issue, issue_closed, update or description; completed or canceled.
	What      *string `json:"what,omitempty"`
	StateType *string `json:"stateType,omitempty"`
	// Updates, Projects and Weekly are set for a pulse_summary notification
	// (LAUN-296): the two counts and whether it is the weekly summary.
	Updates  *int  `json:"updates,omitempty"`
	Projects *int  `json:"projects,omitempty"`
	Weekly   *bool `json:"weekly,omitempty"`
}

// InboxItem is one inbox row.
type InboxItem struct {
	ID         uuid.UUID  `json:"id"`
	Kind       string     `json:"kind"`
	CreatedAt  time.Time  `json:"createdAt"`
	ReadAt     *time.Time `json:"readAt"`
	ArchivedAt *time.Time `json:"archivedAt"`
	// SnoozedUntil is set while the row is snoozed (LAUN-293, T86).
	SnoozedUntil *time.Time  `json:"snoozedUntil"`
	Actor        *InboxActor `json:"actor"`
	// Issue is null for a project notification, Project is null for an issue
	// one (LAUN-196); a reminder names exactly one of Issue, Project and
	// Document (LAUN-293). A project_follow notification has Project, and Issue
	// too for an issue event (LAUN-277).
	Issue    *InboxIssue    `json:"issue"`
	Project  *InboxProject  `json:"project"`
	Document *InboxDocument `json:"document"`
	Data     InboxData      `json:"data"`
}

// InboxPage is one page of the list.
type InboxPage = httpx.Page[InboxItem]

// UnreadCount is the body of the count route and the stream's count event.
type UnreadCount struct {
	Count int64 `json:"count"`
}

// InboxQuery is a list request: whether to show only unread rows, whether to
// show the archived rows instead of the live ones, the page size (0: the
// default) and the opaque cursor of the previous page.
type InboxQuery struct {
	UnreadOnly bool
	Archived   bool
	// Snoozed lists the snoozed rows instead of the live ones (not with Archived).
	Snoozed bool
	Limit   int
	Cursor  string
	// Kinds keeps only rows of these kinds (none: every kind); Search keeps only rows that hold every word (LAUN-362).
	Kinds  []string
	Search string
}

// Inbox search limits (LAUN-362).
const (
	maxSearchBytes = 200
	maxSearchWords = 8
)

// InboxKinds are the kinds a row can have (the CHECK of notifications.kind).
var InboxKinds = map[string]bool{
	"assigned": true, "state_change": true, "comment": true, "mention": true, "new_issue": true, "project_update_due": true,
	"change_request": true, "project_follow": true, "reminder": true, "pulse_summary": true,
	"document_update": true,
}

// searchWords splits a search into lower-case words with the LIKE wildcards escaped (the query says ESCAPE with a backslash).
func searchWords(q string) ([]string, error) {
	if len(q) > maxSearchBytes {
		return nil, httpx.Invalid("q must be at most %d bytes", maxSearchBytes)
	}
	if !utf8.ValidString(q) {
		return nil, httpx.Invalid("q must be valid text")
	}
	for _, r := range q {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return nil, httpx.Invalid("q must not hold control characters")
		}
	}
	words := strings.Fields(strings.ToLower(q))
	if len(words) > maxSearchWords {
		return nil, httpx.Invalid("q must have at most %d words", maxSearchWords)
	}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	for i, w := range words {
		words[i] = esc.Replace(w)
	}
	return words, nil
}

// OptionalTime is a JSON field that can be absent, null or a time.
type OptionalTime struct {
	Set   bool
	Value *time.Time
}

// UnmarshalJSON records that the field was present.
func (o *OptionalTime) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Value = nil
		return nil
	}
	var t time.Time
	if err := json.Unmarshal(b, &t); err != nil {
		return err
	}
	o.Value = &t
	return nil
}

// MarshalJSON writes the time or null.
func (o OptionalTime) MarshalJSON() ([]byte, error) { return json.Marshal(o.Value) }

// InboxPatch is a state change: a nil field is left as it is. SnoozedUntil is
// a time (snooze), null (wake the row now) or absent (left as it is).
type InboxPatch struct {
	Read         *bool        `json:"read"`
	Archived     *bool        `json:"archived"`
	SnoozedUntil OptionalTime `json:"snoozedUntil"`
}

// MaxSnooze is the furthest a row can be snoozed (T86 #2).
const MaxSnooze = 180 * 24 * time.Hour

// DeleteReadInput is the body of POST /notifications/delete-read.
type DeleteReadInput struct {
	Before *time.Time `json:"before"`
}

// DeleteReadResult says how many rows the call deleted.
type DeleteReadResult struct {
	Deleted int64 `json:"deleted"`
}

// ReadAllInput is the body of POST /notifications/read-all.
type ReadAllInput struct {
	Before *time.Time `json:"before"`
}

// ReadAllResult says how many rows the call marked.
type ReadAllResult struct {
	Marked int64 `json:"marked"`
}

// StreamRow is one new row of the live stream.
type StreamRow struct {
	ID       uuid.UUID `json:"id"`
	Kind     string    `json:"kind"`
	InboxSeq int64     `json:"inboxSeq"`
}

type inboxCursor struct {
	At time.Time `json:"t"`
	ID uuid.UUID `json:"id"`
}

func encodeInboxCursor(c inboxCursor) string {
	b, _ := json.Marshal(c) // plain fields cannot fail to marshal
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeInboxCursor(s string) (inboxCursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	var c inboxCursor
	if err != nil || json.Unmarshal(b, &c) != nil || c.ID == uuid.Nil || c.At.IsZero() {
		return inboxCursor{}, httpx.Invalid("malformed cursor")
	}
	return c, nil
}

// inboxRow is the shared shape of the list and get queries.
type inboxRow struct {
	ID               uuid.UUID
	Kind             string
	CreatedAt        time.Time
	ReadAt           *time.Time
	ArchivedAt       *time.Time
	SnoozedUntil     *time.Time
	Data             json.RawMessage
	IssueID          *uuid.UUID
	Identifier       string
	IssueTitle       *string
	TeamKey          *string
	StateName        *string
	ProjectID        *uuid.UUID
	ProjectName      *string
	DocumentID       *uuid.UUID
	DocumentTitle    *string
	ActorID          *uuid.UUID
	ActorUsername    *string
	ActorName        *string
	FromStateName    *string
	ToStateName      *string
	IssuePriority    *int16
	AssigneeID       *uuid.UUID
	AssigneeUsername *string
	AssigneeName     *string
}

func toInboxItem(r inboxRow) InboxItem {
	it := InboxItem{ID: r.ID, Kind: r.Kind, CreatedAt: r.CreatedAt, ReadAt: r.ReadAt, ArchivedAt: r.ArchivedAt, SnoozedUntil: r.SnoozedUntil,
		Data: InboxData{FromStateName: r.FromStateName, ToStateName: r.ToStateName}}
	if r.IssueID != nil && r.IssueTitle != nil && r.TeamKey != nil && r.StateName != nil {
		it.Issue = &InboxIssue{ID: *r.IssueID, Identifier: r.Identifier, Title: *r.IssueTitle, TeamKey: *r.TeamKey, StateName: *r.StateName}
		if r.IssuePriority != nil {
			it.Issue.Priority = int(*r.IssuePriority)
		}
		if r.AssigneeID != nil && r.AssigneeUsername != nil && r.AssigneeName != nil {
			it.Issue.Assignee = &InboxActor{ID: *r.AssigneeID, Username: *r.AssigneeUsername, Name: *r.AssigneeName}
		}
	}
	if r.ProjectID != nil && r.ProjectName != nil {
		it.Project = &InboxProject{ID: *r.ProjectID, Name: *r.ProjectName}
	}
	if r.DocumentID != nil && r.DocumentTitle != nil {
		it.Document = &InboxDocument{ID: *r.DocumentID, Title: *r.DocumentTitle}
	}
	if r.ActorID != nil && r.ActorUsername != nil && r.ActorName != nil {
		it.Actor = &InboxActor{ID: *r.ActorID, Username: *r.ActorUsername, Name: *r.ActorName}
	}
	var d struct {
		CommentID *uuid.UUID `json:"commentId"`
		Outcome   string     `json:"outcome"`
		What      *string    `json:"what"`
		StateType *string    `json:"stateType"`
		Updates   *int       `json:"updates"`
		Projects  *int       `json:"projects"`
		Weekly    *bool      `json:"weekly"`
	}
	if json.Unmarshal(r.Data, &d) == nil {
		it.Data.CommentID = d.CommentID
		it.Data.What, it.Data.StateType = d.What, d.StateType
		if r.Kind == string(EventPulseSummary) {
			it.Data.Updates, it.Data.Projects, it.Data.Weekly = d.Updates, d.Projects, d.Weekly
		}
		if ValidOutcome(d.Outcome) {
			it.Data.Outcome = d.Outcome
		}
	}
	return it
}

// ListInbox returns one page of the caller's inbox, newest first.
func (s *Service) ListInbox(ctx context.Context, org *auth.Org, user uuid.UUID, in InboxQuery) (InboxPage, error) {
	scopeAll, scopeIDs := org.Access.Args()
	if in.Snoozed && in.Archived {
		return InboxPage{}, httpx.Invalid("snoozed and archived cannot be listed together")
	}
	limit := in.Limit
	if limit == 0 {
		limit = InboxDefaultLimit
	}
	if limit < 1 || limit > InboxMaxLimit {
		return InboxPage{}, httpx.Invalid("limit must be 1-%d", InboxMaxLimit)
	}
	words, err := searchWords(in.Search)
	if err != nil {
		return InboxPage{}, err
	}
	kinds := make([]string, 0, len(in.Kinds))
	for _, k := range in.Kinds {
		if !InboxKinds[k] {
			return InboxPage{}, httpx.Invalid("kinds must be a list of: assigned, state_change, comment, mention, new_issue, project_update_due, change_request, project_follow, reminder, pulse_summary, document_update")
		}
		kinds = append(kinds, k)
	}
	p := dbq.ListInboxParams{Kinds: kinds, Words: words, OrgID: org.ID, UserID: user, AllTeams: scopeAll, TeamIds: scopeIDs, Archived: in.Archived, Snoozed: in.Snoozed, UnreadOnly: in.UnreadOnly, RowLimit: int32(limit) + 1}
	if in.Cursor != "" {
		c, err := decodeInboxCursor(in.Cursor)
		if err != nil {
			return InboxPage{}, err
		}
		p.CursorAt, p.CursorID = &c.At, &c.ID
	}
	rows, err := s.q.ListInbox(ctx, p)
	if err != nil {
		return InboxPage{}, fmt.Errorf("list inbox: %w", err)
	}
	page := InboxPage{Items: make([]InboxItem, 0, min(len(rows), limit))}
	for i, r := range rows {
		if i == limit {
			// One more row than the page: there is a next page.
			last := page.Items[limit-1]
			c := encodeInboxCursor(inboxCursor{At: last.CreatedAt, ID: last.ID})
			page.NextCursor = &c
			break
		}
		page.Items = append(page.Items, toInboxItem(inboxRow(r)))
	}
	return page, nil
}

// UnreadCount counts the caller's unread, unarchived inbox rows.
func (s *Service) UnreadCount(ctx context.Context, org *auth.Org, user uuid.UUID) (int64, error) {
	scopeAll, scopeIDs := org.Access.Args()
	n, err := s.q.CountUnreadInbox(ctx, dbq.CountUnreadInboxParams{OrgID: org.ID, RecipientID: user, AllTeams: scopeAll, TeamIds: scopeIDs})
	if err != nil {
		return 0, fmt.Errorf("count unread: %w", err)
	}
	return n, nil
}

// PatchInbox sets the read, archived and snoozed state of one row and returns
// it. The values work in both directions; a repeat of the same call changes
// nothing (a repeat of read:true keeps the first read_at). An empty patch is
// 400; a row of another user or org, or an email-only row, is 404.
// snoozedUntil (T86) is a time after now and at most MaxSnooze ahead, or null
// to wake the row; an archived row cannot be snoozed (400), and archiving a
// row clears its snooze.
func (s *Service) PatchInbox(ctx context.Context, org *auth.Org, user, id uuid.UUID, in InboxPatch) (InboxItem, error) {
	scopeAll, scopeIDs := org.Access.Args()
	if in.Read == nil && in.Archived == nil && !in.SnoozedUntil.Set {
		return InboxItem{}, httpx.Invalid("name read, archived or snoozedUntil")
	}
	snooze := in.SnoozedUntil.Value
	if snooze != nil {
		now := s.now()
		if !snooze.After(now) {
			return InboxItem{}, httpx.Invalid("snoozedUntil must be in the future")
		}
		if snooze.After(now.Add(MaxSnooze)) {
			return InboxItem{}, httpx.Invalid("snoozedUntil must be at most %d days ahead", int(MaxSnooze/(24*time.Hour)))
		}
		if in.Archived != nil && *in.Archived {
			return InboxItem{}, httpx.Invalid("an archived row cannot be snoozed")
		}
	}
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.GetInboxItem(ctx, dbq.GetInboxItemParams{OrgID: org.ID, RecipientID: user, ID: id, AllTeams: scopeAll, TeamIds: scopeIDs})
		if err != nil {
			return err
		}
		if snooze != nil && cur.ArchivedAt != nil && (in.Archived == nil || *in.Archived) {
			return httpx.Invalid("an archived row cannot be snoozed")
		}
		if in.Read != nil || in.Archived != nil {
			if _, err := q.SetInboxItemState(ctx, dbq.SetInboxItemStateParams{
				OrgID: org.ID, UserID: user, ID: id, AllTeams: scopeAll, TeamIds: scopeIDs,
				SetRead: in.Read != nil, Read: in.Read != nil && *in.Read,
				SetArchived: in.Archived != nil, Archived: in.Archived != nil && *in.Archived,
			}); err != nil {
				return err
			}
		}
		if in.SnoozedUntil.Set {
			if _, err := q.SnoozeInboxItem(ctx, dbq.SnoozeInboxItemParams{
				OrgID: org.ID, UserID: user, ID: id, AllTeams: scopeAll, TeamIds: scopeIDs, SnoozedUntil: snooze,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return InboxItem{}, httpx.NotFound("notification")
	}
	if err != nil {
		var he *httpx.Error
		if errors.As(err, &he) {
			return InboxItem{}, err
		}
		return InboxItem{}, fmt.Errorf("set inbox state: %w", err)
	}
	r, err := s.q.GetInboxItem(ctx, dbq.GetInboxItemParams{OrgID: org.ID, RecipientID: user, ID: id, AllTeams: scopeAll, TeamIds: scopeIDs})
	if errors.Is(err, pgx.ErrNoRows) {
		return InboxItem{}, httpx.NotFound("notification")
	}
	if err != nil {
		return InboxItem{}, fmt.Errorf("get inbox item: %w", err)
	}
	return toInboxItem(inboxRow(r)), nil
}

// DeleteRead hard-deletes the caller's read rows made at or before before
// (T86 #14). before is required, so a retry deletes the same rows. Snoozed
// rows and rows the caller cannot see stay.
func (s *Service) DeleteRead(ctx context.Context, org *auth.Org, user uuid.UUID, in DeleteReadInput) (DeleteReadResult, error) {
	scopeAll, scopeIDs := org.Access.Args()
	if in.Before == nil || in.Before.IsZero() {
		return DeleteReadResult{}, httpx.Invalid("before is required (the createdAt of the newest row you have)")
	}
	n, err := s.q.DeleteReadInbox(ctx, dbq.DeleteReadInboxParams{OrgID: org.ID, RecipientID: user, CreatedAt: *in.Before, AllTeams: scopeAll, TeamIds: scopeIDs})
	if err != nil {
		return DeleteReadResult{}, fmt.Errorf("delete read: %w", err)
	}
	return DeleteReadResult{Deleted: n}, nil
}

// ReadAll marks the caller's unread, unarchived rows made at or before
// before as read. before is required, so a retry marks the same rows and
// never one that arrived later.
func (s *Service) ReadAll(ctx context.Context, org *auth.Org, user uuid.UUID, in ReadAllInput) (ReadAllResult, error) {
	scopeAll, scopeIDs := org.Access.Args()
	if in.Before == nil || in.Before.IsZero() {
		return ReadAllResult{}, httpx.Invalid("before is required (the createdAt of the newest row you have)")
	}
	n, err := s.q.MarkInboxReadBefore(ctx, dbq.MarkInboxReadBeforeParams{OrgID: org.ID, RecipientID: user, CreatedAt: *in.Before, AllTeams: scopeAll, TeamIds: scopeIDs})
	if err != nil {
		return ReadAllResult{}, fmt.Errorf("read all: %w", err)
	}
	return ReadAllResult{Marked: n}, nil
}

// StreamRows returns the caller's new inbox rows after seq, oldest first.
func (s *Service) StreamRows(ctx context.Context, org *auth.Org, user uuid.UUID, after int64, limit int32) ([]StreamRow, error) {
	scopeAll, scopeIDs := org.Access.Args()
	rows, err := s.q.ListInboxStreamRows(ctx, dbq.ListInboxStreamRowsParams{OrgID: org.ID, RecipientID: user, AfterSeq: after, RowLimit: limit, AllTeams: scopeAll, TeamIds: scopeIDs})
	if err != nil {
		return nil, fmt.Errorf("stream rows: %w", err)
	}
	out := make([]StreamRow, len(rows))
	for i, r := range rows {
		out[i] = StreamRow{ID: r.ID, Kind: r.Kind, InboxSeq: r.InboxSeq}
	}
	return out, nil
}

// LatestInboxSeq is the highest inbox_seq of the caller's rows (0: none), the
// start of a stream that has no resume point.
func (s *Service) LatestInboxSeq(ctx context.Context, org *auth.Org, user uuid.UUID) (int64, error) {
	n, err := s.q.MaxInboxSeq(ctx, dbq.MaxInboxSeqParams{OrgID: org.ID, RecipientID: user})
	if err != nil {
		return 0, fmt.Errorf("max inbox seq: %w", err)
	}
	return n, nil
}
