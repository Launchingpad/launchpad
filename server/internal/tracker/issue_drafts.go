package tracker

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/httpx"
)

// Issue drafts (LAUN-266; docs/internal/decisions-T62-issue-drafts.md): a
// person's own unsent new issues, saved on the server so they follow the
// person to another device. Private rows of one member of one org: no event,
// agents refused at the route, never read by anyone else. The text is never
// logged.

const (
	// IssueDraftTTL is how long a draft lives after its last save: 6 months.
	IssueDraftTTL = 183 * 24 * time.Hour
	// MaxIssueDrafts is the cap per person and org.
	MaxIssueDrafts = 50
	// MaxDraftTitle and MaxDraftDescription mirror the table checks.
	MaxDraftTitle       = 500
	MaxDraftDescription = 65536
)

// IssueDraft is one saved draft. Team is the team key, empty for none.
type IssueDraft struct {
	ID          uuid.UUID `json:"id"`
	Team        *string   `json:"team"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Status      *string   `json:"status"`
	Priority    int       `json:"priority"`
	Assignee    *string   `json:"assignee"`
	Labels      []string  `json:"labels"`
	DueDate     *string   `json:"dueDate"`
	Estimate    *int      `json:"estimate"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// IssueDraftList is the GET /me/drafts body, newest save first.
type IssueDraftList struct {
	Items []IssueDraft `json:"items"`
}

// IssueDraftInput is the PUT body: the whole draft (a PUT replaces it).
type IssueDraftInput struct {
	Team        *string  `json:"team"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Status      *string  `json:"status"`
	Priority    int      `json:"priority"`
	Assignee    *string  `json:"assignee"`
	Labels      []string `json:"labels"`
	DueDate     *string  `json:"dueDate"`
	Estimate    *int     `json:"estimate"`
}

func draftOut(d dbq.IssueDraft, team *string) IssueDraft {
	out := IssueDraft{ID: d.ID, Team: team, Title: d.Title, Description: d.Description, Status: d.State,
		Priority: int(d.Priority), Assignee: d.Assignee, Labels: d.Labels, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt}
	if out.Labels == nil {
		out.Labels = []string{}
	}
	if d.DueDate != nil {
		s := d.DueDate.Format("2006-01-02")
		out.DueDate = &s
	}
	if d.Estimate != nil {
		e := int(*d.Estimate)
		out.Estimate = &e
	}
	return out
}

// ListIssueDrafts lists the caller's own drafts of this org. A draft older
// than the TTL is not read, and a draft whose team the caller cannot see any
// more is left out (T20): it comes back when the access does.
func (s *Service) ListIssueDrafts(ctx context.Context, org *auth.Org, p *auth.Principal) (IssueDraftList, error) {
	all, ids := org.Access.Args()
	rows, err := s.q.ListMyIssueDrafts(ctx, dbq.ListMyIssueDraftsParams{
		OrgID: org.ID, UserID: p.UserID, Cutoff: s.now().Add(-IssueDraftTTL), AllTeams: all, TeamIds: ids})
	if err != nil {
		return IssueDraftList{}, fmt.Errorf("list issue drafts: %w", err)
	}
	out := IssueDraftList{Items: make([]IssueDraft, 0, len(rows))}
	for _, r := range rows {
		d := draftOut(dbq.IssueDraft{ID: r.ID, OrgID: r.OrgID, UserID: r.UserID, TeamID: r.TeamID, Title: r.Title,
			Description: r.Description, State: r.State, Priority: r.Priority, Assignee: r.Assignee, Labels: r.Labels,
			DueDate: r.DueDate, Estimate: r.Estimate, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}, r.TeamKey)
		out.Items = append(out.Items, d)
	}
	return out, nil
}

func cleanDraftText(field, v string, max int, bytes bool) (string, error) {
	if strings.ContainsRune(v, 0) || !utf8.ValidString(v) {
		return "", httpx.Invalid("%s must be valid text without NUL characters", field)
	}
	n := utf8.RuneCountInString(v)
	if bytes {
		n = len(v)
	}
	if n > max {
		return "", httpx.Invalid("%s is too long", field)
	}
	return v, nil
}

func optShort(field string, v *string) (*string, error) {
	if v == nil {
		return nil, nil
	}
	t := strings.TrimSpace(*v)
	if t == "" {
		return nil, nil
	}
	if strings.ContainsRune(t, 0) || !utf8.ValidString(t) || utf8.RuneCountInString(t) > 100 {
		return nil, httpx.Invalid("%s must be 1 to 100 characters", field)
	}
	return &t, nil
}

// PutIssueDraft saves (creates or replaces) the draft with this id. The id is
// the client's; an id that belongs to another person or org is 404. A draft
// needs text: an empty one is refused (the client deletes it). A team the
// caller cannot see is a 400 like an unknown one (T20 #10). No event.
func (s *Service) PutIssueDraft(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID, in IssueDraftInput) (IssueDraft, error) {
	title, err := cleanDraftText("title", in.Title, MaxDraftTitle, false)
	if err != nil {
		return IssueDraft{}, err
	}
	desc, err := cleanDraftText("description", in.Description, MaxDraftDescription, true)
	if err != nil {
		return IssueDraft{}, err
	}
	if strings.TrimSpace(title) == "" && strings.TrimSpace(desc) == "" {
		return IssueDraft{}, httpx.Invalid("a draft needs a title or a description; to remove it use DELETE")
	}
	if in.Priority < 0 || in.Priority > 4 {
		return IssueDraft{}, httpx.Invalid("priority must be 0 to 4")
	}
	if in.Estimate != nil && (*in.Estimate < 0 || *in.Estimate > 1000) {
		return IssueDraft{}, httpx.Invalid("estimate must be a whole number from 0 to 1000")
	}
	status, err := optShort("status", in.Status)
	if err != nil {
		return IssueDraft{}, err
	}
	assignee, err := optShort("assignee", in.Assignee)
	if err != nil {
		return IssueDraft{}, err
	}
	if len(in.Labels) > 20 {
		return IssueDraft{}, httpx.Invalid("at most 20 labels")
	}
	labels := make([]string, 0, len(in.Labels))
	for _, l := range in.Labels {
		l = strings.TrimSpace(l)
		if l == "" || strings.ContainsRune(l, 0) || !utf8.ValidString(l) || utf8.RuneCountInString(l) > 100 {
			return IssueDraft{}, httpx.Invalid("a label name must be 1 to 100 characters")
		}
		labels = append(labels, l)
	}
	var due *time.Time
	if in.DueDate != nil && strings.TrimSpace(*in.DueDate) != "" {
		t, err := time.Parse("2006-01-02", strings.TrimSpace(*in.DueDate))
		if err != nil {
			return IssueDraft{}, httpx.Invalid("dueDate must be YYYY-MM-DD")
		}
		due = &t
	}
	var out IssueDraft
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// One writer per member at a time, so the cap holds.
		if _, err := q.LockMemberForIssueDraft(ctx, dbq.LockMemberForIssueDraftParams{OrgID: org.ID, UserID: p.UserID}); err != nil {
			return notFound(err, "draft")
		}
		var teamID *uuid.UUID
		var teamKey *string
		if in.Team != nil && strings.TrimSpace(*in.Team) != "" {
			t, err := resolveTeam(ctx, q, org, strings.TrimSpace(*in.Team))
			if err != nil {
				return invalidRef(err, "unknown team %q", *in.Team)
			}
			teamID, teamKey = &t.ID, &t.Key
		}
		cutoff := s.now().Add(-IssueDraftTTL)
		if _, err := q.DeleteMyExpiredIssueDrafts(ctx, dbq.DeleteMyExpiredIssueDraftsParams{OrgID: org.ID, UserID: p.UserID, UpdatedAt: cutoff}); err != nil {
			return fmt.Errorf("expire issue drafts: %w", err)
		}
		n, err := q.CountMyIssueDrafts(ctx, dbq.CountMyIssueDraftsParams{OrgID: org.ID, UserID: p.UserID, UpdatedAt: cutoff})
		if err != nil {
			return fmt.Errorf("count issue drafts: %w", err)
		}
		var est *int32
		if in.Estimate != nil {
			e := int32(*in.Estimate)
			est = &e
		}
		arg := dbq.UpsertMyIssueDraftParams{ID: id, OrgID: org.ID, UserID: p.UserID, TeamID: teamID, Title: title,
			Description: desc, State: status, Priority: int32(in.Priority), Assignee: assignee, Labels: labels,
			DueDate: due, Estimate: est}
		// At the cap only a replace of an own draft is allowed.
		if n >= MaxIssueDrafts {
			if _, err := q.GetMyIssueDraftID(ctx, dbq.GetMyIssueDraftIDParams{OrgID: org.ID, UserID: p.UserID, ID: id}); err != nil {
				if err == pgx.ErrNoRows {
					return httpx.Invalid("at most %d drafts; delete one first", MaxIssueDrafts)
				}
				return fmt.Errorf("issue draft lookup: %w", err)
			}
		}
		row, err := q.UpsertMyIssueDraft(ctx, arg)
		if err != nil {
			return notFound(err, "draft")
		}
		out = draftOut(row, teamKey)
		return nil
	})
	return out, err
}

// DeleteIssueDraft removes one of the caller's own drafts. Deleting one that
// is not there is 404 (also another person's or org's). No event.
func (s *Service) DeleteIssueDraft(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) error {
	n, err := s.q.DeleteMyIssueDraft(ctx, dbq.DeleteMyIssueDraftParams{OrgID: org.ID, UserID: p.UserID, ID: id})
	if err != nil {
		return fmt.Errorf("delete issue draft: %w", err)
	}
	if n == 0 {
		return httpx.NotFound("draft")
	}
	return nil
}
