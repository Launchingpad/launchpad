package tracker

import (
	"context"
	"fmt"
	"strconv"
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

// A person's recent searches and recently opened issues for the Cmd+K palette
// (LAUN-371, docs/internal/decisions-T123-search-ui.md). Private rows: the
// caller's own, no event, agents refused at the route. The text of a search is
// never logged. A recent issue is shown only while the caller can still see its
// team (T20): the list passes the same scope as every issue read.

// MaxRecents is the number of rows kept per kind, person and org.
const MaxRecents = 10

// RecentQuery is one remembered search text.
type RecentQuery struct {
	Query  string `json:"query"`
	UsedAt string `json:"usedAt"`
}

// RecentIssue is one recently opened issue the caller can still see.
type RecentIssue struct {
	ID         uuid.UUID `json:"id"`
	Identifier string    `json:"identifier"`
	Title      string    `json:"title"`
	State      string    `json:"state"`
	StateType  string    `json:"stateType"`
	StateColor string    `json:"stateColor"`
	TeamKey    string    `json:"teamKey"`
	UsedAt     string    `json:"usedAt"`
}

// Recents is the answer of the list route; neither list is ever null.
type Recents struct {
	Queries []RecentQuery `json:"queries"`
	Issues  []RecentIssue `json:"issues"`
}

// RecentInput is the body of a POST: kind "query" with `query`, or kind "issue"
// with `issueId`.
type RecentInput struct {
	Kind    string     `json:"kind"`
	Query   string     `json:"query,omitempty"`
	IssueID *uuid.UUID `json:"issueId,omitempty"`
}

// ListRecents returns the caller's recent searches and the recent issues the
// caller can still see, newest first.
func (s *Service) ListRecents(ctx context.Context, org *auth.Org, userID uuid.UUID) (Recents, error) {
	out := Recents{Queries: []RecentQuery{}, Issues: []RecentIssue{}}
	qs, err := s.q.ListRecentQueries(ctx, dbq.ListRecentQueriesParams{OrgID: org.ID, UserID: userID, Limit: MaxRecents})
	if err != nil {
		return out, fmt.Errorf("list recent queries: %w", err)
	}
	for _, r := range qs {
		out.Queries = append(out.Queries, RecentQuery{Query: derefStr(r.Query), UsedAt: r.UsedAt.UTC().Format(time.RFC3339Nano)})
	}
	args := []any{org.ID, userID, MaxRecents}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	rows, err := s.pool.Query(ctx, `SELECT i.id, t.key || '-' || i.number, i.title, st.name, st.type, st.color, t.key, r.used_at
	FROM search_recents r
	JOIN issues i ON i.org_id = r.org_id AND i.id = r.issue_id
	JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
	JOIN workflow_states st ON st.org_id = i.org_id AND st.id = i.state_id
	WHERE r.org_id = $1 AND r.user_id = $2 AND r.kind = 'issue' AND /* scope: team */ `+teamScope(org, "i.team_id", arg)+`
	ORDER BY r.used_at DESC, r.id DESC LIMIT $3`, args...)
	if err != nil {
		return out, fmt.Errorf("list recent issues: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var it RecentIssue
		var used time.Time
		if err := rows.Scan(&it.ID, &it.Identifier, &it.Title, &it.State, &it.StateType, &it.StateColor, &it.TeamKey, &used); err != nil {
			return out, fmt.Errorf("scan recent issue: %w", err)
		}
		it.UsedAt = used.UTC().Format(time.RFC3339Nano)
		out.Issues = append(out.Issues, it)
	}
	return out, rows.Err()
}

// AddRecent remembers a search text or an issue (moving a repeat to the top)
// and keeps the newest MaxRecents of that kind. An issue the caller cannot see
// is answered like an unknown one: 400 validation_failed, the same text (T20
// #10); the row is not stored.
func (s *Service) AddRecent(ctx context.Context, org *auth.Org, userID uuid.UUID, in RecentInput) error {
	switch in.Kind {
	case "query":
		q := strings.TrimSpace(in.Query)
		if q == "" || !utf8.ValidString(q) || strings.ContainsRune(q, 0) || utf8.RuneCountInString(q) > searchMaxQuery {
			return httpx.Invalid("query must be 1 to %d characters of valid text", searchMaxQuery)
		}
		for _, r := range q {
			if unicode.IsControl(r) {
				return httpx.Invalid("query must not hold control characters")
			}
		}
		if in.IssueID != nil {
			return httpx.Invalid("issueId is not allowed with kind query")
		}
		return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
			if err := lockRecents(ctx, tx, org.ID, userID); err != nil {
				return err
			}
			qq := s.q.WithTx(tx)
			if err := qq.UpsertRecentQuery(ctx, dbq.UpsertRecentQueryParams{OrgID: org.ID, UserID: userID, Query: &q}); err != nil {
				return fmt.Errorf("upsert recent query: %w", err)
			}
			return qq.TrimRecents(ctx, dbq.TrimRecentsParams{OrgID: org.ID, UserID: userID, Kind: "query", Offset: MaxRecents})
		})
	case "issue":
		if in.IssueID == nil || in.Query != "" {
			return httpx.Invalid("kind issue takes issueId and no query")
		}
		return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
			if err := lockRecents(ctx, tx, org.ID, userID); err != nil {
				return err
			}
			args := []any{org.ID, *in.IssueID}
			arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
			var seen uuid.UUID
			err := tx.QueryRow(ctx, `SELECT i.id FROM issues i WHERE i.org_id = $1 AND i.id = $2 AND /* scope: team */ `+teamScope(org, "i.team_id", arg), args...).Scan(&seen)
			if err != nil {
				return invalidRef(err, "unknown issue")
			}
			qq := s.q.WithTx(tx)
			if err := qq.UpsertRecentIssue(ctx, dbq.UpsertRecentIssueParams{OrgID: org.ID, UserID: userID, IssueID: &seen}); err != nil {
				return fmt.Errorf("upsert recent issue: %w", err)
			}
			return qq.TrimRecents(ctx, dbq.TrimRecentsParams{OrgID: org.ID, UserID: userID, Kind: "issue", Offset: MaxRecents})
		})
	}
	return httpx.Invalid("kind must be query or issue")
}

// ClearRecents deletes every recent row of the caller in the org.
func (s *Service) ClearRecents(ctx context.Context, org *auth.Org, userID uuid.UUID) error {
	if err := s.q.ClearRecents(ctx, dbq.ClearRecentsParams{OrgID: org.ID, UserID: userID}); err != nil {
		return fmt.Errorf("clear recents: %w", err)
	}
	return nil
}

// lockRecents serialises the writers of one person and org, so the cap holds.
func lockRecents(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('search_recents:' || $1::text || ':' || $2::text, 0))`, orgID, userID); err != nil {
		return fmt.Errorf("lock recents: %w", err)
	}
	return nil
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
