package tracker

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"devops/internal/auth"
	"devops/internal/httpx"
)

// Full-text search (LAUN-291, docs/internal/decisions-T91-search.md).
//
// The four expressions below are the text of the GIN indexes of migration 0138
// (issues_search_idx and the others). A query can use an index only when its
// expression is the same text, so a test (TestSearchIndexesUsed) fails when
// the two drift. Every candidate row passes the team scope (T20) before any
// text is ranked or cut into a snippet, and the query text is never logged.
const (
	searchMaxQuery  = 200
	searchMaxWindow = 500
	searchDefLimit  = 25
	searchMaxLimit  = 100
	// searchHeadlineChars is how much of a text ts_headline reads for a snippet.
	searchHeadlineChars = 20000

	searchMarkOn, searchMarkOff = "", ""

	// The vector texts; "@" stands for the table alias (searchVec fills it).
	searchIssueVec = `(setweight(to_tsvector('english'::regconfig, left(@.title, 200000)), 'A') ||
		setweight(to_tsvector('english'::regconfig, left(coalesce(@.description, ''), 200000)), 'B'))`
	searchProjectVec = `(setweight(to_tsvector('english'::regconfig, left(@.name, 200000)), 'A') ||
		setweight(to_tsvector('english'::regconfig, left(coalesce(@.description, '') || ' ' || coalesce(@.content, ''), 200000)), 'B'))`
	searchDocumentVec = `(setweight(to_tsvector('english'::regconfig, left(@.title, 200000)), 'A') ||
		setweight(to_tsvector('english'::regconfig, left(coalesce(@.content, ''), 200000)), 'B'))`
	searchCommentVec = `to_tsvector('english'::regconfig, left(@.body, 200000))`
)

func searchVec(expr, alias string) string { return strings.ReplaceAll(expr, "@", alias) }

// SearchFilter is a parsed GET /search query.
type SearchFilter struct {
	Query  string
	Types  []string // issue, project, document; empty = all
	Team   string
	Sort   string // relevance, updated, created
	Limit  int
	Offset int
	// State (an issue state name or state type) and Assignee (a username, "me" or
	// "none") narrow the search to issues (LAUN-372, T91 #20). Caller is the
	// person asking, for "me"; the handler sets it.
	State    string
	Assignee string
	Caller   uuid.UUID
}

// SearchSegment is one run of a snippet; Match marks the words that matched.
// The client renders text, never markup.
type SearchSegment struct {
	Text  string `json:"text"`
	Match bool   `json:"match"`
}

// SearchHit is one object that matched.
type SearchHit struct {
	Type       string          `json:"type"` // issue, project, document
	ID         uuid.UUID       `json:"id"`
	Identifier *string         `json:"identifier"` // issues: ORB-12
	Slug       *string         `json:"slug"`       // documents
	Title      string          `json:"title"`
	State      *string         `json:"state"`     // issue state name, project state kind
	StateType  *string         `json:"stateType"` // issue state type
	TeamKey    *string         `json:"teamKey"`
	Archived   bool            `json:"archived"`
	MatchedIn  string          `json:"matchedIn"` // identifier, title, description, comment
	Snippet    []SearchSegment `json:"snippet"`
	CreatedAt  string          `json:"createdAt"`
	UpdatedAt  string          `json:"updatedAt"`
}

// SearchPage is the answer: no total (a count would leak nothing, but costs a
// second scan and the window is capped anyway).
type SearchPage struct {
	Items      []SearchHit `json:"items"`
	NextCursor *string     `json:"nextCursor"`
}

var searchRefNoDash = regexp.MustCompile(`^#?([A-Za-z][A-Za-z0-9]{0,9}?)([1-9][0-9]{0,9})$`)

// ParseSearchFilter validates the GET /search query string.
func ParseSearchFilter(v url.Values) (SearchFilter, error) {
	for k := range v {
		switch k {
		case "q", "type", "team", "sort", "limit", "cursor", "state", "assignee":
		default:
			return SearchFilter{}, httpx.Invalid("unknown query parameter %q", k)
		}
	}
	f := SearchFilter{Query: strings.TrimSpace(v.Get("q")), Team: strings.TrimSpace(v.Get("team")), Sort: "relevance", Limit: searchDefLimit}
	f.State, f.Assignee = strings.TrimSpace(v.Get("state")), strings.ToLower(strings.TrimSpace(v.Get("assignee")))
	for _, x := range []string{f.State, f.Assignee} {
		if len(x) > 64 || !utf8.ValidString(x) || strings.ContainsRune(x, 0) {
			return f, httpx.Invalid("state and assignee must be short text")
		}
	}
	if f.Query == "" {
		return f, httpx.Invalid("q is required")
	}
	if !utf8.ValidString(f.Query) || strings.ContainsRune(f.Query, 0) {
		return f, httpx.Invalid("q must be valid text")
	}
	if utf8.RuneCountInString(f.Query) > searchMaxQuery {
		return f, httpx.Invalid("q must be at most %d characters", searchMaxQuery)
	}
	for _, t := range splitList(v.Get("type")) {
		if t != "issue" && t != "project" && t != "document" {
			return f, httpx.Invalid("type must be issue, project or document")
		}
		f.Types = append(f.Types, t)
	}
	switch s := v.Get("sort"); s {
	case "":
	case "relevance", "updated", "created":
		f.Sort = s
	default:
		return f, httpx.Invalid("sort must be relevance, updated or created")
	}
	if l := v.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 || n > searchMaxLimit {
			return f, httpx.Invalid("limit must be 1-%d", searchMaxLimit)
		}
		f.Limit = n
	}
	if c := v.Get("cursor"); c != "" {
		n, err := strconv.Atoi(c)
		if err != nil || n < 0 || n >= searchMaxWindow {
			return f, httpx.Invalid("malformed cursor")
		}
		f.Offset = n
	}
	if f.Offset+f.Limit > searchMaxWindow {
		f.Limit = searchMaxWindow - f.Offset
	}
	return f, nil
}

func (f SearchFilter) has(t string) bool {
	if len(f.Types) == 0 {
		return true
	}
	for _, x := range f.Types {
		if x == t {
			return true
		}
	}
	return false
}

// searchRef reads the ticket shorthand: "LAUN-113", "#113", "113" and
// "laun113" (T91 #8).
func searchRef(q string) (key string, n int32, ok bool) {
	if key, n, ok = ParseTicketRef(q); ok {
		return key, n, true
	}
	if m := searchRefNoDash.FindStringSubmatch(strings.TrimSpace(q)); m != nil {
		if v, err := strconv.ParseInt(m[2], 10, 32); err == nil {
			return strings.ToUpper(m[1]), int32(v), true
		}
	}
	return "", 0, false
}

// Search finds issues, projects and documents (and, through their comments,
// the issues and documents the comments belong to) the caller can see.
func (s *Service) Search(ctx context.Context, org *auth.Org, f SearchFilter) (SearchPage, error) {
	args := []any{org.ID, f.Query}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}

	teamIssue, teamProject, teamDoc := "TRUE", "TRUE", "TRUE"
	if f.Team != "" {
		t, err := resolveTeam(ctx, s.q, org, f.Team)
		if err != nil {
			// A hidden team is as unknown as a missing one (T20 #10).
			return SearchPage{}, invalidRef(err, "unknown team %q", f.Team)
		}
		p := arg(t.ID)
		teamIssue = "i.team_id = " + p
		teamProject = "/* scope: project */ EXISTS (SELECT 1 FROM project_teams ft WHERE ft.org_id = p.org_id AND ft.project_id = p.id AND ft.team_id = " + p + ")"
		teamDoc = "/* scope: project */ EXISTS (SELECT 1 FROM project_teams ft WHERE ft.org_id = d.org_id AND ft.project_id = d.project_id AND ft.team_id = " + p + ")"
	}

	// state and assignee are issue fields: they narrow the search to issues.
	issuesOnly := f.State != "" || f.Assignee != ""
	if f.State != "" {
		p := arg(strings.ToLower(f.State))
		teamIssue += " AND (lower(st.name) = " + p + " OR st.type = " + p + ")"
	}
	switch f.Assignee {
	case "":
	case "me":
		teamIssue += " AND i.assignee_id = " + arg(f.Caller)
	case "none", "null":
		teamIssue += " AND i.assignee_id IS NULL"
	default:
		// An unknown username matches nothing and says nothing more.
		teamIssue += " AND i.assignee_id IN (SELECT u.id FROM users u WHERE u.username = " + arg(f.Assignee) + ")"
	}

	var parts []string
	if f.has("issue") {
		isRef, refUnion := "FALSE", ""
		if key, n, ok := searchRef(f.Query); ok {
			// The live identifier or an old one (an alias, T93 #26, #45). The
			// match runs on rows that already passed {SCOPE}; the union only
			// names candidates, the outer WHERE applies the team predicate.
			isRef = ticketMatchExpr(key, n, arg)
			pn := arg(n)
			refUnion = ` UNION /* scope: team */ SELECT i2.id FROM issues i2 JOIN teams t2 ON t2.org_id = i2.org_id AND t2.id = i2.team_id WHERE i2.org_id = $1 AND `
			if key != "" {
				pk := arg(key)
				refUnion += "t2.key = " + pk + " AND i2.number = " + pn +
					` UNION /* scope: team */ SELECT ia.issue_id FROM issue_aliases ia JOIN teams iat ON iat.org_id = ia.org_id AND iat.id = ia.team_id WHERE ia.org_id = $1 AND iat.key = ` + pk + " AND ia.number = " + pn
			} else {
				refUnion += "i2.number = " + pn +
					` UNION /* scope: team */ SELECT ia.issue_id FROM issue_aliases ia WHERE ia.org_id = $1 AND ia.number = ` + pn
			}
		}
		parts = append(parts, strings.NewReplacer("{IV}", searchVec(searchIssueVec, "i"), "{CV}", searchVec(searchCommentVec, "c"),
			"{REF}", isRef, "{REFUNION}", refUnion, "{TEAM}", teamIssue, "{SCOPE}", teamScope(org, "i.team_id", arg),
			"{IV2}", searchVec(searchIssueVec, "i2"), "{CV2}", searchVec(searchCommentVec, "c2")).Replace(`
	SELECT 'issue'::text AS kind, i.id, t.key || '-' || i.number AS identifier, NULL::text AS slug, i.title,
		st.name AS state, st.type AS state_type, t.key AS team_key, (i.archived_at IS NOT NULL) AS archived,
		CASE WHEN i.archived_at IS NOT NULL THEN 4 WHEN st.type IN ('started', 'unstarted', 'triage') THEN 0
			WHEN st.type = 'backlog' THEN 1 WHEN st.type = 'completed' THEN 2 ELSE 3 END AS grp,
		GREATEST(CASE WHEN {IV} @@ q.tq THEN ts_rank_cd({IV}, q.tq) ELSE 0 END, COALESCE(bc.cr * 0.5, 0))::float8 AS rank,
		{REF} AS is_ref,
		CASE WHEN {REF} THEN 'identifier'
			WHEN to_tsvector('english'::regconfig, left(coalesce(i.description, ''), 200000)) @@ q.tq THEN 'description'
			WHEN bc.body IS NOT NULL THEN 'comment' ELSE 'title' END AS matched,
		CASE WHEN to_tsvector('english'::regconfig, left(coalesce(i.description, ''), 200000)) @@ q.tq THEN i.description
			ELSE COALESCE(bc.body, '') END AS src,
		i.created_at, i.updated_at
	FROM issues i
	JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
	JOIN workflow_states st ON st.org_id = i.org_id AND st.id = i.state_id
	CROSS JOIN q
	LEFT JOIN LATERAL (SELECT c.body, ts_rank_cd({CV}, q.tq) AS cr FROM comments c
		WHERE c.org_id = i.org_id AND c.issue_id = i.id AND {CV} @@ q.tq ORDER BY cr DESC, c.id LIMIT 1) bc ON TRUE
	WHERE i.org_id = $1 AND /* scope: team */ {SCOPE} AND {TEAM} AND i.id IN (
		SELECT i2.id FROM issues i2 WHERE i2.org_id = $1 AND {IV2} @@ (SELECT tq FROM q)
		UNION SELECT c2.issue_id FROM comments c2 WHERE c2.org_id = $1 AND c2.issue_id IS NOT NULL AND {CV2} @@ (SELECT tq FROM q){REFUNION})`))
	}
	if f.has("project") && !issuesOnly {
		parts = append(parts, strings.NewReplacer("{PV}", searchVec(searchProjectVec, "p"), "{SCOPE}", projectScope(org, "p", arg), "{TEAM}", teamProject).Replace(`
	/* scope: project */ SELECT 'project'::text, p.id, NULL::text, NULL::text, p.name, p.state, NULL::text, NULL::text, (p.archived_at IS NOT NULL),
		CASE WHEN p.archived_at IS NOT NULL THEN 4 WHEN p.state IN ('started', 'planned', 'paused') THEN 0
			WHEN p.state = 'backlog' THEN 1 WHEN p.state = 'completed' THEN 2 ELSE 3 END,
		ts_rank_cd({PV}, q.tq)::float8, FALSE,
		CASE WHEN to_tsvector('english'::regconfig, left(coalesce(p.description, '') || ' ' || coalesce(p.content, ''), 200000)) @@ q.tq THEN 'description' ELSE 'title' END,
		CASE WHEN to_tsvector('english'::regconfig, left(coalesce(p.description, '') || ' ' || coalesce(p.content, ''), 200000)) @@ q.tq
			THEN left(coalesce(p.description, '') || ' ' || coalesce(p.content, ''), 200000) ELSE '' END,
		p.created_at, p.updated_at
	FROM projects p CROSS JOIN q
	WHERE p.org_id = $1 AND {PV} @@ q.tq AND {SCOPE} AND {TEAM}`))
	}
	if f.has("document") && !issuesOnly {
		parts = append(parts, strings.NewReplacer("{DV}", searchVec(searchDocumentVec, "d"), "{CV}", searchVec(searchCommentVec, "c"),
			"{DV2}", searchVec(searchDocumentVec, "d2"), "{CV2}", searchVec(searchCommentVec, "c2"),
			"{SCOPE}", documentScope(org, "d", arg), "{TEAM}", teamDoc).Replace(`
	/* scope: project */ SELECT 'document'::text, d.id, NULL::text, d.slug, d.title, NULL::text, NULL::text, NULL::text, (d.archived_at IS NOT NULL),
		CASE WHEN d.archived_at IS NOT NULL THEN 4 ELSE 0 END,
		GREATEST(CASE WHEN {DV} @@ q.tq THEN ts_rank_cd({DV}, q.tq) ELSE 0 END, COALESCE(bc.cr * 0.5, 0))::float8, FALSE,
		CASE WHEN to_tsvector('english'::regconfig, left(coalesce(d.content, ''), 200000)) @@ q.tq THEN 'description'
			WHEN bc.body IS NOT NULL THEN 'comment' ELSE 'title' END,
		CASE WHEN to_tsvector('english'::regconfig, left(coalesce(d.content, ''), 200000)) @@ q.tq THEN d.content
			ELSE COALESCE(bc.body, '') END,
		d.created_at, d.updated_at
	FROM documents d CROSS JOIN q
	LEFT JOIN LATERAL (SELECT c.body, ts_rank_cd({CV}, q.tq) AS cr FROM comments c
		WHERE c.org_id = d.org_id AND c.document_id = d.id AND {CV} @@ q.tq ORDER BY cr DESC, c.id LIMIT 1) bc ON TRUE
	WHERE d.org_id = $1 AND {SCOPE} AND {TEAM} AND d.id IN (
		SELECT d2.id FROM documents d2 WHERE d2.org_id = $1 AND {DV2} @@ (SELECT tq FROM q)
		UNION SELECT c2.document_id FROM comments c2 WHERE c2.org_id = $1 AND c2.document_id IS NOT NULL AND {CV2} @@ (SELECT tq FROM q))`))
	}

	order := "h.rank DESC, h.updated_at DESC, h.id DESC"
	switch f.Sort {
	case "updated":
		order = "h.updated_at DESC, h.id DESC"
	case "created":
		order = "h.created_at DESC, h.id DESC"
	}
	marks, opts := arg(searchMarkOn+searchMarkOff), arg("StartSel="+searchMarkOn+", StopSel="+searchMarkOff+", MaxFragments=1, MinWords=8, MaxWords=25, ShortWord=3")
	lim, off := arg(f.Limit+1), arg(f.Offset)
	sql := `WITH q AS (SELECT websearch_to_tsquery('english'::regconfig, $2) AS tq),
hits (kind, id, identifier, slug, title, state, state_type, team_key, archived, grp, rank, is_ref, matched, src, created_at, updated_at) AS (` + strings.Join(parts, "\n\tUNION ALL") + `),
page AS (
	SELECT h.*, row_number() OVER (ORDER BY h.is_ref DESC, h.grp, ` + order + `) AS rn
	FROM hits h ORDER BY rn OFFSET ` + off + ` LIMIT ` + lim + `)
SELECT p.kind, p.id, p.identifier, p.slug, p.title, p.state, p.state_type, p.team_key, p.archived, p.matched,
	p.created_at, p.updated_at,
	CASE WHEN p.src = '' THEN '' ELSE ts_headline('english'::regconfig, translate(left(p.src, ` + strconv.Itoa(searchHeadlineChars) + `), ` + marks + `, ''), (SELECT tq FROM q), ` + opts + `) END
FROM page p ORDER BY p.rn`

	if len(parts) == 0 {
		return SearchPage{Items: []SearchHit{}}, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SearchPage{}, fmt.Errorf("search begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT set_config('statement_timeout', '5000', true)"); err != nil {
		return SearchPage{}, fmt.Errorf("search timeout: %w", err)
	}
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return SearchPage{}, searchErr(err)
	}
	defer rows.Close()
	page := SearchPage{Items: []SearchHit{}}
	for rows.Next() {
		var h SearchHit
		var created, updated time.Time
		var headline string
		if err := rows.Scan(&h.Type, &h.ID, &h.Identifier, &h.Slug, &h.Title, &h.State, &h.StateType, &h.TeamKey, &h.Archived,
			&h.MatchedIn, &created, &updated, &headline); err != nil {
			return SearchPage{}, fmt.Errorf("scan search hit: %w", err)
		}
		h.CreatedAt, h.UpdatedAt = created.UTC().Format(time.RFC3339Nano), updated.UTC().Format(time.RFC3339Nano)
		h.Snippet = snippetSegments(headline)
		page.Items = append(page.Items, h)
	}
	if err := rows.Err(); err != nil {
		return SearchPage{}, searchErr(err)
	}
	if len(page.Items) > f.Limit {
		page.Items = page.Items[:f.Limit]
		if next := f.Offset + f.Limit; next < searchMaxWindow {
			c := strconv.Itoa(next)
			page.NextCursor = &c
		}
	}
	return page, nil
}

// searchErr turns a statement timeout into 503; any other error is internal.
// The error text is not wrapped with the query.
func searchErr(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "57014" {
		e := httpx.Errorf(503, httpx.CodeOverloaded, "search took too long; use fewer or more specific words")
		e.RetryAfter = 5
		return e
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("search: %w", err)
}

var searchSpace = regexp.MustCompile(`\s+`)

// snippetSegments splits a ts_headline result at the private-use marks into
// plain-text runs (T91 #14). Whitespace runs become one space. The marks are
// removed from the source text before ts_headline, so stored text cannot
// forge a match.
func snippetSegments(h string) []SearchSegment {
	out := []SearchSegment{}
	if strings.TrimSpace(h) == "" {
		return out
	}
	h = searchSpace.ReplaceAllString(h, " ")
	match := false
	for len(h) > 0 {
		mark := searchMarkOn
		if match {
			mark = searchMarkOff
		}
		i := strings.Index(h, mark)
		seg := h
		if i >= 0 {
			seg, h = h[:i], h[i+len(mark):]
		} else {
			h = ""
		}
		if seg != "" {
			out = append(out, SearchSegment{Text: seg, Match: match})
		}
		match = !match
	}
	return out
}
