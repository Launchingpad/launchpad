package tracker

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/httpx"
	"devops/internal/scm"
)

// The Reviews page (LAUN-309, decisions-T57): the change requests that wait for
// the caller. "Mine" is the caller's git handle (T34), a claim, so the page only
// FILTERS rows the caller already sees by team access (T20); it grants nothing.

// The two roles of the Reviews page.
const (
	ReviewRoleReviewer = "reviewer" // my handle is a requested reviewer
	ReviewRoleAuthor   = "author"   // my handle wrote the change request
)

// maxReviews is the most rows one answer holds; one more is read to set Truncated.
const maxReviews = 200

// ReviewFilter is the parsed query of GET /me/reviews.
type ReviewFilter struct {
	Role  string
	State string // opened, merged or closed
	Team  string // a team key or id; "" is every visible team
}

// ParseReviewFilter reads role (required), state (default opened) and team.
func ParseReviewFilter(v url.Values) (ReviewFilter, error) {
	f := ReviewFilter{Role: strings.TrimSpace(v.Get("role")), State: strings.TrimSpace(v.Get("state")), Team: strings.TrimSpace(v.Get("team"))}
	switch f.Role {
	case ReviewRoleReviewer, ReviewRoleAuthor:
	default:
		return f, httpx.Invalid("role must be reviewer or author")
	}
	switch f.State {
	case "":
		f.State = "opened"
	case "opened", "merged", "closed":
	default:
		return f, httpx.Invalid("state must be opened, merged or closed")
	}
	return f, nil
}

// ReviewItem is one change request on the Reviews page. It names the issue it
// is linked to; it carries no patch text and no reviewer handle.
type ReviewItem struct {
	ID              uuid.UUID `json:"id"`
	IssueID         uuid.UUID `json:"issueId"`
	IssueIdentifier string    `json:"issueIdentifier"`
	IssueTitle      string    `json:"issueTitle"`
	TeamID          uuid.UUID `json:"teamId"`
	TeamKey         string    `json:"teamKey"`
	Provider        string    `json:"provider"`
	RepoPath        string    `json:"repoPath"`
	Number          int64     `json:"number"`
	URL             string    `json:"url"`
	Title           string    `json:"title"`
	Author          string    `json:"author"`
	// State is draft | open | approved | merged | closed (as the Changes block).
	State            string    `json:"state"`
	ChangesRequested bool      `json:"changesRequested"`
	Checks           *string   `json:"checks"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// Reviews is the answer of the Reviews page.
type Reviews struct {
	Items []ReviewItem `json:"items"`
	// Truncated: more than 200 rows matched; the newest 200 are shown.
	Truncated bool `json:"truncated"`
	// HasLinkedAccount is false when the caller linked no git handle: the page
	// is then empty and the web shows a hint to link one (Connected accounts).
	HasLinkedAccount bool `json:"hasLinkedAccount"`
}

// ListMyReviews lists the caller's change requests for one role. A team filter
// the caller cannot see is 404 (T20); rows of hidden teams never appear.
func (s *Service) ListMyReviews(ctx context.Context, org *auth.Org, userID uuid.UUID, f ReviewFilter) (Reviews, error) {
	all, ids := org.Access.Args()
	var teamID *uuid.UUID
	if f.Team != "" {
		t, err := resolveTeam(ctx, s.q, org, f.Team)
		if err != nil {
			return Reviews{}, notFound(err, "team")
		}
		teamID = &t.ID
	}
	handles, err := s.q.ListMyGitHandleKeys(ctx, dbq.ListMyGitHandleKeysParams{OrgID: org.ID, UserID: userID})
	if err != nil {
		return Reviews{}, fmt.Errorf("list git handles: %w", err)
	}
	out := Reviews{Items: []ReviewItem{}, HasLinkedAccount: len(handles) > 0}
	if len(handles) == 0 {
		return out, nil
	}
	states := []string{f.State}
	var items []ReviewItem
	conv := func(id, issueID, teamID uuid.UUID, provider, repoPath string, number int64, url, title, state string, draft bool,
		review, checks, author string, updated time.Time, issueNumber int32, issueTitle, teamKey string) {
		st := changeRequestState(state, draft, review)
		it := ReviewItem{
			ID: id, IssueID: issueID, IssueIdentifier: Identifier(teamKey, issueNumber), IssueTitle: issueTitle,
			TeamID: teamID, TeamKey: teamKey, Provider: provider, RepoPath: repoPath, Number: number, URL: url, Title: title,
			Author: author, State: st, UpdatedAt: updated,
			ChangesRequested: (st == CRopen || st == CRDraft) && review == string(scm.ReviewChangesRequested),
		}
		if checks != "none" {
			c := checks
			it.Checks = &c
		}
		items = append(items, it)
	}
	switch f.Role {
	case ReviewRoleReviewer:
		rows, err := s.q.ListReviewRequestedLinks(ctx, dbq.ListReviewRequestedLinksParams{
			OrgID: org.ID, States: states, Handles: handles, UserID: userID, AllTeams: all, TeamIds: ids, TeamID: teamID})
		if err != nil {
			return Reviews{}, fmt.Errorf("list review requests: %w", err)
		}
		for _, r := range rows {
			conv(r.ID, r.IssueID, r.TeamID, r.Provider, r.RepoPath, r.Number, r.Url, r.Title, r.State, r.Draft, r.Review, r.Checks,
				r.Author, r.UpdatedAt, r.IssueNumber, r.IssueTitle, r.TeamKey)
		}
	default:
		// The open list is the "needs action" list: changes requested or failing
		// checks. Merged and closed lists are history of my own requests.
		rows, err := s.q.ListAuthoredLinks(ctx, dbq.ListAuthoredLinksParams{
			OrgID: org.ID, States: states, UserID: userID, NeedsAction: f.State == "opened", AllTeams: all, TeamIds: ids, TeamID: teamID})
		if err != nil {
			return Reviews{}, fmt.Errorf("list authored changes: %w", err)
		}
		for _, r := range rows {
			conv(r.ID, r.IssueID, r.TeamID, r.Provider, r.RepoPath, r.Number, r.Url, r.Title, r.State, r.Draft, r.Review, r.Checks,
				r.Author, r.UpdatedAt, r.IssueNumber, r.IssueTitle, r.TeamKey)
		}
	}
	if len(items) > maxReviews {
		items, out.Truncated = items[:maxReviews], true
	}
	if items != nil {
		out.Items = items
	}
	return out, nil
}
