package tracker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/httpx"
)

// Issue description history (LAUN-262, decisions-T75-description-history.md).
// The text of a version is never put in an event, a log line or an activity
// row: those carry ids only.
const (
	// descriptionFoldWindow: an edit by the same author this soon after the
	// newest version's first edit replaces its text instead of adding a row
	// (Linear skips edits in the first 3 minutes).
	descriptionFoldWindow = 3 * time.Minute
	// maxDescriptionVersions and maxDescriptionVersionBytes bound one issue.
	// The newest row is never pruned.
	maxDescriptionVersions     = 50
	maxDescriptionVersionBytes = 2 << 20
)

// DescriptionVersion is one stored version. Description is set by the single
// read only. Author is null when the author is not known (the text that was
// already there when history began) or the user was deleted.
type DescriptionVersion struct {
	ID          uuid.UUID `json:"id"`
	Author      *UserRef  `json:"author"`
	CreatedAt   time.Time `json:"createdAt"`
	SizeBytes   int       `json:"sizeBytes"`
	Description *string   `json:"description,omitempty"`
}

// recordDescriptionVersion stores `text` as the newest version of the issue,
// in the caller's transaction, with the issue row already locked. prior is the
// text being replaced (priorAt: when it was last written); it is stored first
// when the issue has no version yet. fold false
// (a restore, a create) always adds a row.
func (s *Service) recordDescriptionVersion(ctx context.Context, q *dbq.Queries, orgID, issueID uuid.UUID, author *uuid.UUID, text string, fold bool, prior string, priorAt time.Time) error {
	now := s.now()
	latest, err := q.LatestDescriptionVersion(ctx, dbq.LatestDescriptionVersionParams{OrgID: orgID, IssueID: issueID})
	stale := false // the newest row is not the text being replaced: a direct writer changed the issue
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		stale = prior != ""
	case err != nil:
		return wrapVersion(err)
	default:
		stale = latest.Description != prior
	}
	// Rows are ordered by created_at: a new row is never older than the newest one
	// (a clock step back, or a stale row's priorAt that predates it).
	floor := time.Time{}
	if err == nil {
		floor = latest.CreatedAt
	}
	later := func(t time.Time) time.Time {
		if !t.After(floor) {
			t = floor.Add(time.Microsecond)
		}
		floor = t
		return t
	}
	if stale {
		// The issue has no history yet (imported), or something wrote
		// issues.description without a version (the importer's upsert): keep
		// the text being replaced first, author unknown.
		if err := q.InsertDescriptionVersion(ctx, dbq.InsertDescriptionVersionParams{
			OrgID: orgID, IssueID: issueID, Description: prior, CreatedAt: later(priorAt),
		}); err != nil {
			return wrapVersion(err)
		}
	}
	if !stale && err == nil && fold && latest.AuthorID != nil && author != nil && *latest.AuthorID == *author &&
		now.Sub(latest.CreatedAt) < descriptionFoldWindow {
		if err := q.FoldDescriptionVersion(ctx, dbq.FoldDescriptionVersionParams{OrgID: orgID, ID: latest.ID, Description: text}); err != nil {
			return wrapVersion(err)
		}
	} else if err := q.InsertDescriptionVersion(ctx, dbq.InsertDescriptionVersionParams{
		OrgID: orgID, IssueID: issueID, AuthorID: author, Description: text, CreatedAt: later(now),
	}); err != nil {
		return wrapVersion(err)
	}
	// A fold can swap a small row for a large one: prune after both.
	return wrapVersion(q.PruneDescriptionVersions(ctx, dbq.PruneDescriptionVersionsParams{
		OrgID: orgID, IssueID: issueID, MaxCount: maxDescriptionVersions, MaxBytes: maxDescriptionVersionBytes,
	}))
}

func wrapVersion(err error) error {
	if err != nil {
		return fmt.Errorf("description version: %w", err)
	}
	return nil
}

// ListDescriptionVersions returns the versions of an issue, newest first,
// without text. A hidden or other-org issue is 404.
func (s *Service) ListDescriptionVersions(ctx context.Context, org *auth.Org, issueRef string) ([]DescriptionVersion, error) {
	id, err := resolveIssueID(ctx, s.q, org, issueRef)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListDescriptionVersions(ctx, dbq.ListDescriptionVersionsParams{OrgID: org.ID, IssueID: id})
	if err != nil {
		return nil, fmt.Errorf("list description versions: %w", err)
	}
	out := make([]DescriptionVersion, 0, len(rows))
	for _, r := range rows {
		out = append(out, DescriptionVersion{
			ID: r.ID, Author: userRef(r.AuthorID, r.AuthorUsername, r.AuthorName),
			CreatedAt: r.CreatedAt, SizeBytes: int(r.SizeBytes),
		})
	}
	return out, nil
}

// GetDescriptionVersion returns one version with its text.
func (s *Service) GetDescriptionVersion(ctx context.Context, org *auth.Org, issueRef string, versionID uuid.UUID) (DescriptionVersion, error) {
	id, err := resolveIssueID(ctx, s.q, org, issueRef)
	if err != nil {
		return DescriptionVersion{}, err
	}
	r, err := s.q.GetDescriptionVersion(ctx, dbq.GetDescriptionVersionParams{OrgID: org.ID, IssueID: id, ID: versionID})
	if err != nil {
		return DescriptionVersion{}, notFound(err, "description version")
	}
	text := r.Description
	return DescriptionVersion{
		ID: r.ID, Author: userRef(r.AuthorID, r.AuthorUsername, r.AuthorName),
		CreatedAt: r.CreatedAt, SizeBytes: int(r.SizeBytes), Description: &text,
	}, nil
}

// RestoreDescriptionVersion sets the issue description to the text of an
// earlier version. It is a normal issue update (the same event, activity row
// and version bump) and it always adds a NEW version; nothing is rewritten.
func (s *Service) RestoreDescriptionVersion(ctx context.Context, org *auth.Org, p *auth.Principal, issueRef string, versionID uuid.UUID) (Issue, error) {
	v, err := s.GetDescriptionVersion(ctx, org, issueRef, versionID)
	if err != nil {
		return Issue{}, err
	}
	in := UpdateIssueInput{}
	in.Description.Set, in.Description.V = true, *v.Description
	in.noFoldDescription = true
	return s.UpdateIssue(ctx, org, p, issueRef, in)
}

// ClearDescriptionVersions deletes the history of an issue except its newest
// version, which is the live text (admin scope; decisions-T75 #14). No event:
// the history is derived data and the issue itself does not change. Nothing is
// logged but ids. A hidden or other-org issue is 404.
func (s *Service) ClearDescriptionVersions(ctx context.Context, org *auth.Org, ref string) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		id, err := resolveIssueID(ctx, q, org, ref)
		if err != nil {
			return err
		}
		cur, err := q.LockIssue(ctx, dbq.LockIssueParams{OrgID: org.ID, ID: id})
		if err != nil {
			return notFound(err, "issue")
		}
		latest, err := q.LatestDescriptionVersion(ctx, dbq.LatestDescriptionVersionParams{OrgID: org.ID, IssueID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // nothing stored
		}
		if err != nil {
			return wrapVersion(err)
		}
		if err := q.ClearDescriptionVersions(ctx, dbq.ClearDescriptionVersionsParams{OrgID: org.ID, IssueID: id, KeepID: latest.ID}); err != nil {
			return wrapVersion(err)
		}
		if latest.Description != cur.Description { // stale after a direct writer: the kept row is the live text
			return wrapVersion(q.FoldDescriptionVersion(ctx, dbq.FoldDescriptionVersionParams{OrgID: org.ID, ID: latest.ID, Description: cur.Description}))
		}
		return nil
	})
}

// PurgeDescriptionHistoryInput is the body of the org-wide purge (LAUN-359,
// decisions-T111). Before is required: every version older than it goes,
// except the newest of each issue (the live text). Team narrows it to one team
// (key or id). ConfirmVersions is required for a real run and must equal the
// count the dry run gave.
type PurgeDescriptionHistoryInput struct {
	Before          time.Time `json:"before"`
	Team            string    `json:"team,omitempty"`
	ConfirmVersions *int      `json:"confirmVersions,omitempty"`
}

// PurgeDescriptionHistoryResult holds counts only, never text.
type PurgeDescriptionHistoryResult struct {
	DryRun   bool `json:"dryRun"`
	Versions int  `json:"versions"`
	Issues   int  `json:"issues"`
}

// PurgeDescriptionHistory deletes old description versions org-wide (admin
// scope, org admins only: the caller sees every team). A dry run counts and
// writes nothing. A real run deletes in one transaction and rolls back with
// 409 when the count differs from ConfirmVersions. No event (derived data, as
// ClearDescriptionVersions); nothing is logged by the service.
func (s *Service) PurgeDescriptionHistory(ctx context.Context, org *auth.Org, in PurgeDescriptionHistoryInput, dryRun bool) (PurgeDescriptionHistoryResult, error) {
	if in.Before.IsZero() {
		return PurgeDescriptionHistoryResult{}, httpx.Invalid("before is required")
	}
	if in.Before.After(s.now()) {
		return PurgeDescriptionHistoryResult{}, httpx.Invalid("before must not be in the future")
	}
	if !dryRun && in.ConfirmVersions == nil {
		return PurgeDescriptionHistoryResult{}, httpx.Invalid("confirmVersions is required: run with dryRun=true first and send its count")
	}
	var team *uuid.UUID
	if in.Team != "" {
		t, err := resolveTeam(ctx, s.q, org, in.Team)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return PurgeDescriptionHistoryResult{}, httpx.Invalid("team not found")
			}
			return PurgeDescriptionHistoryResult{}, fmt.Errorf("purge description history: %w", err)
		}
		team = &t.ID
	}
	if dryRun {
		c, err := s.q.CountPurgeableDescriptionVersions(ctx, dbq.CountPurgeableDescriptionVersionsParams{OrgID: org.ID, Before: in.Before, TeamID: team})
		if err != nil {
			return PurgeDescriptionHistoryResult{}, wrapVersion(err)
		}
		return PurgeDescriptionHistoryResult{DryRun: true, Versions: int(c.Versions), Issues: int(c.Issues)}, nil
	}
	var res PurgeDescriptionHistoryResult
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// Lock the issues first (id order): a concurrent edit waits, so the refresh below
		// cannot leave a kept row older than the live text.
		if _, err := q.LockPurgeableDescriptionIssues(ctx, dbq.LockPurgeableDescriptionIssuesParams{OrgID: org.ID, Before: in.Before, TeamID: team}); err != nil {
			return wrapVersion(err)
		}
		ids, err := q.PurgeDescriptionVersions(ctx, dbq.PurgeDescriptionVersionsParams{OrgID: org.ID, Before: in.Before, TeamID: team})
		if err != nil {
			return wrapVersion(err)
		}
		if len(ids) != *in.ConfirmVersions {
			return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "the count changed: %d versions would be deleted, not %d; run dryRun=true again", len(ids), *in.ConfirmVersions)
		}
		if err := q.RefreshStaleNewestDescriptionVersions(ctx, dbq.RefreshStaleNewestDescriptionVersionsParams{OrgID: org.ID, Before: in.Before, TeamID: team}); err != nil {
			return wrapVersion(err)
		}
		seen := map[uuid.UUID]struct{}{}
		for _, id := range ids {
			seen[id] = struct{}{}
		}
		res = PurgeDescriptionHistoryResult{Versions: len(ids), Issues: len(seen)}
		return nil
	})
	return res, err
}
