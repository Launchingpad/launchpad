package tracker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/httpx"
)

// Issue reads are hand-written pgx because the list is built from optional
// filters. Every value is a bind parameter; the only text spliced into the
// SQL is from fixed allowlists (the description column form and orderBy).

// issueSelect is the issue SELECT and its joins, with desc as the description
// column form. It binds the caller's access through arg, so the joins that
// name another row are scoped (T20 #11):
//   - the parent is joined only when the caller sees its team, so a hidden
//     parent gives parent null (#42);
//   - projectId is the project only when the caller sees it (#36, #40);
//   - milestoneId is the milestone only when the caller sees its project (#38,
//     #40).
//
// This is read-time redaction: the stored row is unchanged. The caller adds
// the WHERE, which must hold teamScope on i.team_id.
func issueSelect(org *auth.Org, arg argFunc, desc string) string {
	return fmt.Sprintf(`/* scope: team */
SELECT i.id, i.team_id, t.key, t.name, i.number, i.title, %s, i.priority, i.estimate,
       i.state_id, s.name, s.type, s.color,
       i.assignee_id, a.username, a.name,
       i.delegate_id, dg.username, dg.name,
       i.creator_id, c.username, c.name,
       p.id, pt.key, p.number, p.title,
       pj.id, ms.id, i.cycle_id, i.due_date, i.version,
       i.created_at, i.updated_at, i.started_at, i.completed_at, i.canceled_at, i.archived_at, i.sort_order,
       CASE WHEN si.id IS NULL THEN NULL ELSE sc.id END, si.id, st.key, si.number, si.title
FROM issues i
JOIN teams t            ON t.org_id = i.org_id AND t.id = i.team_id
JOIN workflow_states s  ON s.org_id = i.org_id AND s.id = i.state_id
LEFT JOIN users a       ON a.id = i.assignee_id
LEFT JOIN users dg      ON dg.id = i.delegate_id
LEFT JOIN users c       ON c.id = i.creator_id
LEFT JOIN issues p      ON p.org_id = i.org_id AND p.id = i.parent_id AND %s
LEFT JOIN teams pt      ON pt.org_id = p.org_id AND pt.id = p.team_id
LEFT JOIN projects pj   ON pj.org_id = i.org_id AND pj.id = i.project_id AND %s
LEFT JOIN milestones ms ON ms.org_id = i.org_id AND ms.id = i.milestone_id
	AND EXISTS (SELECT 1 FROM projects mp WHERE mp.org_id = ms.org_id AND mp.id = ms.project_id AND %s)
LEFT JOIN comments sc   ON sc.org_id = i.org_id AND sc.id = i.source_comment_id
LEFT JOIN issues si     ON si.org_id = sc.org_id AND si.id = sc.issue_id AND %s
LEFT JOIN teams st      ON st.org_id = si.org_id AND st.id = si.team_id
`, desc, teamScope(org, "p.team_id", arg), projectScope(org, "pj", arg), projectScope(org, "mp", arg), teamScope(org, "si.team_id", arg))
}

// listDescriptionRunes is the description cut for list responses.
const listDescriptionRunes = 400

const descFull = "i.description"

// descList is the list form: one rune over the cut, so the reader can tell a
// cut happened.
var descList = fmt.Sprintf("left(i.description, %d)", listDescriptionRunes+1)

type issueRow struct {
	ID                                          uuid.UUID
	TeamID                                      uuid.UUID
	TeamKey, TeamName                           string
	Number                                      int32
	Title, Description                          string
	Priority                                    int16
	Estimate                                    *int32
	StateID                                     uuid.UUID
	StateName, StateType, StateColor            string
	AssigneeID                                  *uuid.UUID
	AssigneeUsername, AssigneeName              *string
	DelegateID                                  *uuid.UUID
	DelegateUsername, DelegateName              *string
	CreatorID                                   *uuid.UUID
	CreatorUsername, CreatorName                *string
	ParentID                                    *uuid.UUID
	ParentTeamKey                               *string
	ParentNumber                                *int32
	ParentTitle                                 *string
	ProjectID, MilestoneID, CycleID             *uuid.UUID
	DueDate                                     *time.Time
	Version                                     int32
	CreatedAt, UpdatedAt                        time.Time
	StartedAt, CompletedAt, CanceledAt, Archive *time.Time
	SortOrder                                   float64
	SourceCommentID, SourceIssueID              *uuid.UUID
	SourceTeamKey                               *string
	SourceNumber                                *int32
	SourceTitle                                 *string
}

func scanIssue(row pgx.Row) (issueRow, error) {
	var r issueRow
	err := row.Scan(&r.ID, &r.TeamID, &r.TeamKey, &r.TeamName, &r.Number, &r.Title, &r.Description, &r.Priority, &r.Estimate,
		&r.StateID, &r.StateName, &r.StateType, &r.StateColor,
		&r.AssigneeID, &r.AssigneeUsername, &r.AssigneeName,
		&r.DelegateID, &r.DelegateUsername, &r.DelegateName,
		&r.CreatorID, &r.CreatorUsername, &r.CreatorName,
		&r.ParentID, &r.ParentTeamKey, &r.ParentNumber, &r.ParentTitle,
		&r.ProjectID, &r.MilestoneID, &r.CycleID, &r.DueDate, &r.Version,
		&r.CreatedAt, &r.UpdatedAt, &r.StartedAt, &r.CompletedAt, &r.CanceledAt, &r.Archive, &r.SortOrder,
		&r.SourceCommentID, &r.SourceIssueID, &r.SourceTeamKey, &r.SourceNumber, &r.SourceTitle)
	return r, err
}

// toIssue builds the wire object. gitBranchName uses the assignee's username,
// or the caller's when the issue is unassigned (docs/internal/decisions-T1.md).
func (r issueRow) toIssue(viewer string, truncate bool) Issue {
	desc, cut := r.Description, false
	if truncate {
		desc, cut = truncateRunes(r.Description, listDescriptionRunes)
	}
	branchUser := viewer
	if r.AssigneeUsername != nil {
		branchUser = *r.AssigneeUsername
	}
	is := Issue{
		ID: r.ID, Identifier: Identifier(r.TeamKey, r.Number), Number: r.Number,
		Title: r.Title, Description: desc, DescriptionTruncated: cut,
		Priority: r.Priority, PriorityLabel: PriorityLabel(r.Priority), Estimate: r.Estimate,
		Team:      TeamRef{ID: r.TeamID, Key: r.TeamKey, Name: r.TeamName},
		State:     StateRef{ID: r.StateID, Name: r.StateName, Type: r.StateType, Color: r.StateColor},
		Assignee:  userRef(r.AssigneeID, r.AssigneeUsername, r.AssigneeName),
		Delegate:  userRef(r.DelegateID, r.DelegateUsername, r.DelegateName),
		Creator:   userRef(r.CreatorID, r.CreatorUsername, r.CreatorName),
		Labels:    []LabelRef{},
		ProjectID: r.ProjectID, MilestoneID: r.MilestoneID, CycleID: r.CycleID,
		DueDate:       formatDate(r.DueDate),
		GitBranchName: GitBranchName(branchUser, r.TeamKey, r.Number, r.Title),
		Version:       r.Version, SortOrder: r.SortOrder,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		StartedAt: r.StartedAt, CompletedAt: r.CompletedAt, CanceledAt: r.CanceledAt, ArchivedAt: r.Archive,
	}
	if r.ParentID != nil && r.ParentTeamKey != nil && r.ParentNumber != nil {
		title := ""
		if r.ParentTitle != nil {
			title = *r.ParentTitle
		}
		is.Parent = &IssueRef{ID: *r.ParentID, Identifier: Identifier(*r.ParentTeamKey, *r.ParentNumber), Title: title}
	}
	if r.SourceCommentID != nil && r.SourceIssueID != nil && r.SourceTeamKey != nil && r.SourceNumber != nil {
		title := ""
		if r.SourceTitle != nil {
			title = *r.SourceTitle
		}
		is.SourceComment = &SourceCommentRef{ID: *r.SourceCommentID,
			Issue: IssueRef{ID: *r.SourceIssueID, Identifier: Identifier(*r.SourceTeamKey, *r.SourceNumber), Title: title}}
	}
	return is
}

// attachLabels fills Labels for a batch of issues with ONE query (no N+1).
func attachLabels(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, issues []Issue) error {
	if len(issues) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(issues))
	idx := make(map[uuid.UUID]int, len(issues))
	for i, is := range issues {
		ids[i] = is.ID
		idx[is.ID] = i
	}
	rows, err := q.ListLabelsForIssues(ctx, dbq.ListLabelsForIssuesParams{OrgID: orgID, IssueIds: ids})
	if err != nil {
		return fmt.Errorf("list issue labels: %w", err)
	}
	for _, r := range rows {
		i := idx[r.IssueID]
		issues[i].Labels = append(issues[i].Labels, LabelRef{ID: r.ID, Name: r.Name, Color: r.Color})
	}
	return nil
}

// ListFilter is a parsed GET /issues query string.
type ListFilter struct {
	Assignee   string // username, "me", or "none"; "me" from an agent also matches its delegations (LAUN-265)
	Delegate   string // username, "me", or "none" (LAUN-265)
	CreatedBy  string // username or "me" (LAUN-292)
	Subscriber bool   // subscriber=me: the caller holds a `subscribed` row (LAUN-292)
	Involved   bool   // involved=me: assigned, commented, mentioned or authored a change request (LAUN-292)
	Blocked    *bool  // true: an open blocker in a visible team; false: none (LAUN-292)
	States     []string
	StateTypes []string
	Team       string
	Product    string // product slug or id (T18 #20)
	Labels     []string
	Project    string
	// Milestone is a milestone id, or "none" for the issues in no milestone (LAUN-279).
	Milestone string
	Cycle     string // number, "active", or a cycle id (dev-ops or imported Linear)
	Parent    string
	Priority  *int16
	Query     string
	// Filter is the typed filter object (LAUN-288, decisions-T81); it narrows the flat parameters.
	Filter       *FilterNode
	CreatedSince *time.Time
	UpdatedSince *time.Time
	// UpdatedBefore is an upper bound on updated_at (LAUN-257: the count in the auto-cancel warning).
	UpdatedBefore   *time.Time
	OrderBy         string // createdAt | updatedAt | manual
	IncludeArchived bool
	// ArchivedOnly lists only archived issues (the archive view, LAUN-257).
	ArchivedOnly bool
	Full         bool
	Limit        int
	Cursor       *cursor
	// TriageSnoozed is "hide" (leave out the caller's active triage snoozes) or
	// "only" (list just those); empty: no filter (LAUN-281, decisions-T94 #16).
	TriageSnoozed string
}

var validStateTypes = map[string]bool{"triage": true, "backlog": true, "unstarted": true, "started": true, "completed": true, "canceled": true}

func splitList(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// knownListParams guards against a misspelled filter silently matching all.
var knownListParams = map[string]bool{
	"assignee": true, "delegate": true, "state": true, "stateType": true, "team": true, "label": true,
	"project": true, "milestone": true, "cycle": true, "parent": true, "priority": true, "query": true,
	"createdAt": true, "updatedAt": true, "orderBy": true, "includeArchived": true,
	"full": true, "limit": true, "cursor": true, "sort": true, "product": true,
	"createdBy": true, "archived": true, "filter": true, "updatedBefore": true, "subscriber": true, "involved": true, "blocked": true,
	"triageSnoozed": true,
}

// ParseListFilter validates the GET /issues query string.
func ParseListFilter(v url.Values, now time.Time) (ListFilter, error) {
	for k := range v {
		if !knownListParams[k] {
			return ListFilter{}, httpx.Invalid("unknown query parameter %q", k)
		}
	}
	f := ListFilter{
		Assignee: v.Get("assignee"), Delegate: v.Get("delegate"), States: splitList(v.Get("state")), StateTypes: splitList(v.Get("stateType")),
		Team: v.Get("team"), Product: strings.TrimSpace(v.Get("product")), Labels: splitList(v.Get("label")), Project: v.Get("project"),
		Milestone: strings.TrimSpace(v.Get("milestone")),
		Cycle:     v.Get("cycle"), Parent: v.Get("parent"), Query: strings.TrimSpace(v.Get("query")),
		OrderBy: v.Get("orderBy"), Limit: 50,
	}
	if m := f.Milestone; m != "" && !strings.EqualFold(m, "none") {
		if _, err := uuid.Parse(m); err != nil {
			return f, httpx.Invalid("milestone must be a milestone id or \"none\"")
		}
	}
	f.CreatedBy = strings.TrimSpace(v.Get("createdBy"))
	if raw := strings.TrimSpace(v.Get("filter")); raw != "" {
		fn, err := ParseIssueFilter([]byte(raw), now)
		if err != nil {
			return f, err
		}
		f.Filter = fn
	}
	for name, dst := range map[string]*bool{"subscriber": &f.Subscriber, "involved": &f.Involved} {
		switch val := v.Get(name); {
		case val == "":
		case strings.EqualFold(val, "me"):
			*dst = true
		default:
			return f, httpx.Invalid("%s must be me", name)
		}
	}
	if b := v.Get("blocked"); b != "" {
		bv, err := strconv.ParseBool(b)
		if err != nil {
			return f, httpx.Invalid("blocked must be true or false")
		}
		f.Blocked = &bv
	}
	switch ts := v.Get("triageSnoozed"); ts {
	case "", "hide", "only":
		f.TriageSnoozed = ts
	default:
		return f, httpx.Invalid("triageSnoozed must be hide or only")
	}
	for _, st := range f.StateTypes {
		if !validStateTypes[st] {
			return f, httpx.Invalid("unknown stateType %q", st)
		}
	}
	if p := v.Get("priority"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 4 {
			return f, httpx.Invalid("priority must be 0-4")
		}
		pr := int16(n)
		f.Priority = &pr
	}
	if c := f.Cycle; c != "" && c != "active" {
		if _, err := uuid.Parse(c); err != nil {
			if n, err := strconv.Atoi(c); err != nil || n < 1 {
				return f, httpx.Invalid("cycle must be a number, \"active\" or a cycle id")
			}
		}
	}
	for name, dst := range map[string]**time.Time{"createdAt": &f.CreatedSince, "updatedAt": &f.UpdatedSince} {
		if s := v.Get(name); s != "" {
			t, err := ParseTimeFilter(s, now)
			if err != nil {
				return f, httpx.Invalid("%s: %v", name, err)
			}
			*dst = &t
		}
	}
	var err error
	if f.ArchivedOnly, err = parseBool(v.Get("archived")); err != nil {
		return f, httpx.Invalid("archived must be true or false")
	}
	if sv := v.Get("updatedBefore"); sv != "" {
		t, err := ParseTimeFilter(sv, now)
		if err != nil {
			return f, httpx.Invalid("updatedBefore: %v", err)
		}
		f.UpdatedBefore = &t
	}
	// sort=manual is the same as orderBy=manual: the stored board order
	// (decisions-T14). No other value of sort exists.
	if sv := v.Get("sort"); sv != "" {
		if sv != "manual" {
			return f, httpx.Invalid("sort must be manual")
		}
		if f.OrderBy != "" && f.OrderBy != "manual" {
			return f, httpx.Invalid("sort=manual and orderBy=%s disagree", f.OrderBy)
		}
		f.OrderBy = "manual"
	}
	switch f.OrderBy {
	case "":
		f.OrderBy = "updatedAt"
		if f.ArchivedOnly {
			f.OrderBy = "archivedAt" // the archive view: newest archive first (decisions-T80 #11)
		}
	case "updatedAt", "createdAt", "manual", "customerRequests", "customerRevenue":
	case "archivedAt":
		if !f.ArchivedOnly {
			return f, httpx.Invalid("orderBy=archivedAt needs archived=true")
		}
	default:
		return f, httpx.Invalid("orderBy must be createdAt, updatedAt, manual, archivedAt, customerRequests or customerRevenue")
	}
	if l := v.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 || n > 250 {
			return f, httpx.Invalid("limit must be 1-250")
		}
		f.Limit = n
	}
	if f.IncludeArchived, err = parseBool(v.Get("includeArchived")); err != nil {
		return f, httpx.Invalid("includeArchived must be true or false")
	}
	if f.Full, err = parseBool(v.Get("full")); err != nil {
		return f, httpx.Invalid("full must be true or false")
	}
	if c := v.Get("cursor"); c != "" {
		cur, err := decodeCursor(c)
		if err != nil {
			return f, httpx.Invalid("malformed cursor")
		}
		if cur.OrderBy != f.OrderBy {
			return f, httpx.Invalid("cursor was made for orderBy=%s", cur.OrderBy)
		}
		f.Cursor = &cur
	}
	return f, nil
}

func parseBool(s string) (bool, error) {
	if s == "" {
		return false, nil
	}
	return strconv.ParseBool(s)
}

// likePattern escapes LIKE metacharacters so user text matches literally.
func likePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

// ListIssues returns one keyset page.
func (s *Service) ListIssues(ctx context.Context, org *auth.Org, p *auth.Principal, f ListFilter) (httpx.Page[Issue], error) {
	args := []any{org.ID}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	where, matchExpr, refKey, refNum, isRef, err := s.listWhere(ctx, org, p, f, arg)
	if err != nil {
		return httpx.Page[Issue]{}, err
	}
	col, dir, cmp := "i.updated_at", "DESC", "<"
	switch f.OrderBy {
	case "createdAt":
		col = "i.created_at"
	case "archivedAt":
		col = "i.archived_at"
	case "customerRequests", "customerRevenue":
		// LAUN-394 (decisions-T143): the sort key is computed over the issue's own
		// requests. The issue is already in the caller's visible set, so a hidden row
		// adds nothing to a count or sum. Largest first; id breaks ties.
		col = customerSortKey(f.OrderBy, "i")
	case "manual":
		// Ascending rank; ranks are per column, so a list over several
		// columns interleaves them by number. id breaks ties (uuidv7 is not
		// monotonic, but it is a total order, which a keyset needs).
		col, dir, cmp = "i.sort_order", "ASC", ">"
	}
	wake := f.TriageSnoozed != "" && f.OrderBy == "updatedAt" && !p.IsAgent
	if wake {
		// LAUN-377 (decisions-T121 #6): a snooze that the clock ended returns by its wake time.
		col = triageWakeKey(arg(p.UserID), arg(s.now()))
	}
	if f.Cursor != nil {
		var after string
		if f.OrderBy == "manual" {
			if f.Cursor.Rank == nil {
				return httpx.Page[Issue]{}, httpx.Invalid("malformed cursor")
			}
			after = fmt.Sprintf("(%s, i.id) > (%s::float8, %s)", col, arg(*f.Cursor.Rank), arg(f.Cursor.ID))
		} else if f.OrderBy == "customerRequests" || f.OrderBy == "customerRevenue" {
			if f.Cursor.Key == nil {
				return httpx.Page[Issue]{}, httpx.Invalid("malformed cursor")
			}
			after = fmt.Sprintf("(%s, i.id) %s (%s::bigint, %s)", col, cmp, arg(*f.Cursor.Key), arg(f.Cursor.ID))
		} else {
			after = fmt.Sprintf("(%s, i.id) %s (%s, %s)", col, cmp, arg(f.Cursor.At), arg(f.Cursor.ID))
		}
		switch {
		case matchExpr == "":
		case f.Cursor.Match:
			// The last row was a ticket match: more matches, then every other row.
			after = fmt.Sprintf("(NOT %s OR %s)", matchExpr, after)
		default:
			after = fmt.Sprintf("(NOT %s AND %s)", matchExpr, after)
		}
		where = append(where, after)
	}
	desc := descList
	if f.Full {
		desc = descFull
	}
	sel := issueSelect(org, arg, desc)
	order := fmt.Sprintf("%s %s, i.id %[2]s", col, dir)
	if matchExpr != "" {
		order = matchExpr + " DESC, " + order
	}
	sql := sel + " WHERE " + strings.Join(where, " AND ") +
		fmt.Sprintf(" ORDER BY %s LIMIT %s", order, arg(f.Limit+1))

	raw, err := s.runListQuery(ctx, sql, args, f.Limit+1)
	if err != nil {
		return httpx.Page[Issue]{}, err
	}
	items := make([]Issue, 0, f.Limit+1)
	page := httpx.Page[Issue]{}
	if len(raw) > f.Limit {
		raw = raw[:f.Limit]
		last := raw[len(raw)-1]
		cur := cursor{OrderBy: f.OrderBy, At: last.UpdatedAt, ID: last.ID}
		if wake {
			var at time.Time
			err := s.pool.QueryRow(ctx, fmt.Sprintf(`/* scope: own */ SELECT %s FROM issues i WHERE i.org_id = $1 AND i.id = $4`, triageWakeKey("$2", "$3")),
				org.ID, p.UserID, s.now(), last.ID).Scan(&at)
			if err != nil {
				return httpx.Page[Issue]{}, fmt.Errorf("triage wake key: %w", err)
			}
			cur.At = at
		}
		switch f.OrderBy {
		case "createdAt":
			cur.At = last.CreatedAt
		case "archivedAt":
			if last.Archive != nil {
				cur.At = *last.Archive
			}
		case "manual":
			rank := last.SortOrder
			cur.Rank = &rank
		case "customerRequests", "customerRevenue":
			var key int64
			err := s.pool.QueryRow(ctx, fmt.Sprintf(`/* scope: own */ SELECT %s FROM issues i WHERE i.org_id = $1 AND i.id = $2`, customerSortKey(f.OrderBy, "i")),
				org.ID, last.ID).Scan(&key)
			if err != nil {
				return httpx.Page[Issue]{}, fmt.Errorf("customer sort key: %w", err)
			}
			cur.Key = &key
		}
		if isRef {
			// The last row is a ticket match when its live identifier or an old
			// one (LAUN-256) names it; the same expression sorted the list. It runs
			// with its own parameters: Postgres cannot type unused ones.
			mArgs := []any{org.ID, last.ID}
			mArg := func(v any) string { mArgs = append(mArgs, v); return "$" + strconv.Itoa(len(mArgs)) }
			expr := ticketMatchExpr(refKey, refNum, mArg)
			if err := s.pool.QueryRow(ctx, "SELECT "+expr+" /* scope: resolved */ FROM issues i JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id WHERE i.org_id = $1 AND i.id = $2", mArgs...).Scan(&cur.Match); err != nil {
				return httpx.Page[Issue]{}, fmt.Errorf("ticket match: %w", err)
			}
		}
		c := encodeCursor(cur)
		page.NextCursor = &c
	}
	for _, r := range raw {
		items = append(items, r.toIssue(p.Username, !f.Full))
	}
	if err := attachLabels(ctx, s.q, org.ID, items); err != nil {
		return httpx.Page[Issue]{}, err
	}
	page.Items = items
	return page, nil
}

// listWhere builds the filter predicates of an issue list from f, for the FROM
// of issueSelect (aliases i, t, s, a, c). arg binds to a list whose $1 is the
// org id. The first predicates are the org and the caller's team scope (T20), so
// a filter can only narrow what the caller may read. The insights route
// (LAUN-304) reuses it, so both read the same filter semantics. When the query
// names a ticket, matchExpr is the condition that sorts it first.
func (s *Service) listWhere(ctx context.Context, org *auth.Org, p *auth.Principal, f ListFilter, arg argFunc) (where []string, matchExpr, refKey string, refNum int32, isRef bool, err error) {
	where = []string{"i.org_id = $1", teamScope(org, "i.team_id", arg)}
	switch {
	case f.ArchivedOnly:
		where = append(where, "i.archived_at IS NOT NULL")
	case !f.IncludeArchived:
		where = append(where, "i.archived_at IS NULL")
	}
	switch strings.ToLower(f.Assignee) {
	case "":
	case "me":
		if p.IsAgent {
			// An agent's own list holds the issues delegated to it too (LAUN-265, T104 #5).
			me := arg(p.UserID)
			where = append(where, "(i.assignee_id = "+me+" OR i.delegate_id = "+me+")")
		} else {
			where = append(where, "i.assignee_id = "+arg(p.UserID))
		}
	case "none", "null":
		where = append(where, "i.assignee_id IS NULL")
	default:
		where = append(where, "a.username = "+arg(strings.ToLower(f.Assignee)))
	}
	switch strings.ToLower(f.Delegate) {
	case "":
	case "me":
		where = append(where, "i.delegate_id = "+arg(p.UserID))
	case "none", "null":
		where = append(where, "i.delegate_id IS NULL")
	default:
		where = append(where, "dg.username = "+arg(strings.ToLower(f.Delegate)))
	}
	switch strings.ToLower(f.CreatedBy) {
	case "":
	case "me":
		where = append(where, "i.creator_id = "+arg(p.UserID))
	default:
		where = append(where, "c.username = "+arg(strings.ToLower(f.CreatedBy)))
	}
	if f.Subscriber {
		// The caller's own stored `subscribed` row (a muted row, or the implicit rules, do not count).
		// A hidden team's issue is out by the team predicate above, so no title leaks (T20).
		where = append(where, `/* scope: team */ EXISTS (SELECT 1 FROM issue_subscriptions sb WHERE sb.org_id = i.org_id AND sb.issue_id = i.id
			AND sb.user_id = `+arg(p.UserID)+` AND sb.state = 'subscribed')`)
	}
	if f.Involved {
		// LAUN-292 (T61): assigned to me now, a comment of mine, a mention of me (a stored `mentioned` row), or a
		// change request my linked handle opened (T57 #1: a claim that picks rows only).
		me := arg(p.UserID)
		where = append(where, `/* scope: team */ (i.assignee_id = `+me+` OR i.delegate_id = `+me+`
			OR /* scope: team */ EXISTS (SELECT 1 FROM comments cm WHERE cm.org_id = i.org_id AND cm.issue_id = i.id AND cm.author_id = `+me+`)
			OR /* scope: team */ EXISTS (SELECT 1 FROM issue_subscriptions im WHERE im.org_id = i.org_id AND im.issue_id = i.id
				AND im.user_id = `+me+` AND im.reason = 'mentioned' AND im.state = 'subscribed')
			OR /* scope: team */ EXISTS (SELECT 1 FROM mr_links ml JOIN git_identities gi ON gi.org_id = ml.org_id AND gi.integration_id = ml.integration_id
				WHERE ml.org_id = i.org_id AND ml.issue_id = i.id AND gi.user_id = `+me+`
				AND ml.author ~ '^[\x01-\x7f]+$' AND gi.handle_key = lower(ml.author)))`)
	}
	if f.Blocked != nil {
		// An open blocker counts only when its team is visible to the caller (T20): a hidden blocker is no blocker here.
		cond := `/* scope: team */ EXISTS (SELECT 1 FROM issue_relations br
			JOIN issues bi ON bi.org_id = br.org_id AND bi.id = br.issue_id
			JOIN workflow_states bs ON bs.org_id = bi.org_id AND bs.id = bi.state_id
			WHERE br.org_id = i.org_id AND br.type = 'blocks' AND br.related_issue_id = i.id
			AND bi.archived_at IS NULL AND bs.type NOT IN ('completed', 'canceled')
			AND ` + teamScope(org, "bi.team_id", arg) + `)`
		if !*f.Blocked {
			cond = "NOT " + cond
		}
		where = append(where, cond)
	}
	if f.TriageSnoozed != "" {
		// A private row of the caller's: an agent has none and is refused (decisions-T94 #16).
		if p.IsAgent {
			return nil, "", "", 0, false, httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "triage snoozes are not available to agent users")
		}
		u := arg(p.UserID)
		cond := triageSnoozeActive(u, arg(s.now()))
		if f.TriageSnoozed == "hide" {
			cond = "NOT " + cond
		}
		where = append(where, cond)
	}
	if len(f.States) > 0 {
		ids := []uuid.UUID{}
		names := []string{}
		for _, st := range f.States {
			if id, err := uuid.Parse(st); err == nil {
				ids = append(ids, id)
			} else {
				names = append(names, strings.ToLower(st))
			}
		}
		where = append(where, fmt.Sprintf("(i.state_id = ANY(%s::uuid[]) OR lower(s.name) = ANY(%s::text[]))", arg(ids), arg(names)))
	}
	if len(f.StateTypes) > 0 {
		where = append(where, "s.type = ANY("+arg(f.StateTypes)+"::text[])")
	}
	if f.Team != "" {
		if id, err := uuid.Parse(f.Team); err == nil {
			if id, err = teamFilterID(ctx, s.q, org, id); err != nil {
				return nil, "", "", 0, false, err
			}
			where = append(where, "i.team_id = "+arg(id))
		} else {
			where = append(where, "t.key = "+arg(strings.ToUpper(f.Team)))
		}
	}
	if f.Product != "" {
		// The union of ALL joined teams, archived ones included (T18 #20).
		// An unknown product (or one of another org) matches nothing (#9).
		pr, err := resolveProduct(ctx, s.q, org, f.Product)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			where = append(where, "FALSE")
		case err != nil:
			return nil, "", "", 0, false, fmt.Errorf("resolve product filter: %w", err)
		default:
			where = append(where, "/* scope: team */ i.team_id IN (SELECT pt.team_id FROM product_teams pt WHERE pt.org_id = $1 AND pt.product_id = "+arg(pr.ID)+")")
		}
	}
	if len(f.Labels) > 0 {
		lower := make([]string, len(f.Labels))
		for i, l := range f.Labels {
			lower[i] = strings.ToLower(l)
		}
		// A team label of a hidden team never matches (T20 #8).
		where = append(where, `/* scope: team */ EXISTS (SELECT 1 FROM issue_labels il
			JOIN labels l ON l.org_id = il.org_id AND l.id = il.label_id
			WHERE il.org_id = i.org_id AND il.issue_id = i.id AND lower(l.name) = ANY(`+arg(lower)+`::text[])
			AND (l.team_id IS NULL OR `+teamScope(org, "l.team_id", arg)+`))`)
	}
	if f.Project != "" {
		if strings.EqualFold(f.Project, "none") {
			// LAUN-179: the issues that are in no project (a project named "none" is found by its id).
			// A project the caller cannot see counts as none, so the filter
			// agrees with the redacted projectId (T20 #40).
			where = append(where, `/* scope: project */ (i.project_id IS NULL OR NOT EXISTS (SELECT 1 FROM projects pn
				WHERE pn.org_id = i.org_id AND pn.id = i.project_id AND `+projectScope(org, "pn", arg)+`))`)
		} else {
			// Only a project the caller sees matches (T20 #40): a hidden
			// project's id or name is the empty list of an unknown one, so
			// the filter cannot confirm a hidden project's name.
			var cond string
			if id, err := uuid.Parse(f.Project); err == nil {
				cond = "pr.id = " + arg(id)
			} else {
				cond = "lower(pr.name) = " + arg(strings.ToLower(f.Project))
			}
			where = append(where, `/* scope: project */ EXISTS (SELECT 1 FROM projects pr WHERE pr.org_id = i.org_id AND pr.id = i.project_id
				AND `+cond+` AND `+projectScope(org, "pr", arg)+`)`)
		}
	}
	if f.Milestone != "" {
		if strings.EqualFold(f.Milestone, "none") {
			// A milestone of a project the caller cannot see counts as none, as the
			// redacted milestoneId does (T20 #40).
			where = append(where, `/* scope: project */ (i.milestone_id IS NULL OR NOT EXISTS (SELECT 1 FROM milestones mn
				JOIN projects mnp ON mnp.org_id = mn.org_id AND mnp.id = mn.project_id
				WHERE mn.org_id = i.org_id AND mn.id = i.milestone_id AND `+projectScope(org, "mnp", arg)+`))`)
		} else {
			// Only a milestone of a project the caller sees matches (T20 #38, #40): a
			// hidden or unknown id is the same empty list.
			id, _ := uuid.Parse(f.Milestone) // validated by ParseListFilter
			where = append(where, `/* scope: project */ EXISTS (SELECT 1 FROM milestones mf
				JOIN projects mfp ON mfp.org_id = mf.org_id AND mfp.id = mf.project_id
				WHERE mf.org_id = i.org_id AND mf.id = i.milestone_id AND mf.id = `+arg(id)+` AND `+projectScope(org, "mfp", arg)+`)`)
		}
	}
	if f.Cycle != "" {
		cond := "cy.starts_at <= now() AND cy.ends_at > now() AND cy.completed_at IS NULL"
		if id, err := uuid.Parse(f.Cycle); err == nil {
			cid, err := resolveCycleID(ctx, s.q, org, id)
			if err != nil {
				// A filter value is a reference: unknown is a 400.
				return nil, "", "", 0, false, invalidRef(err, "unknown cycle %q", f.Cycle)
			}
			cond = "cy.id = " + arg(cid)
		} else if f.Cycle != "active" {
			n, _ := strconv.Atoi(f.Cycle) // validated by ParseListFilter
			cond = "cy.number = " + arg(int32(n))
		}
		where = append(where, "/* scope: team */ EXISTS (SELECT 1 FROM cycles cy WHERE cy.org_id = i.org_id AND cy.id = i.cycle_id AND "+cond+
			" AND "+teamScope(org, "cy.team_id", arg)+")")
	}
	if f.Parent != "" {
		pid, err := resolveIssueID(ctx, s.q, org, f.Parent)
		if err != nil {
			// A filter value is not the request path: unknown is a 400.
			return nil, "", "", 0, false, asInvalid(err, "unknown parent %q", f.Parent)
		}
		where = append(where, "i.parent_id = "+arg(pid))
	}
	if f.Priority != nil {
		where = append(where, "i.priority = "+arg(*f.Priority))
	}
	if f.Filter != nil {
		cond, cerr := s.compileFilter(ctx, org, p, f.Filter, arg)
		if cerr != nil {
			return nil, "", "", 0, false, cerr
		}
		where = append(where, cond)
	}
	matchExpr = "" // set when the query names a ticket: those rows sort first
	if f.Query != "" {
		cond := fmt.Sprintf("(i.title ILIKE %s OR i.description ILIKE %[1]s", arg(likePattern(f.Query)))
		if key, n, ok := ParseTicketRef(f.Query); ok {
			// LAUN-133: "LAUN-113" or "#laun-113" names one ticket; "113" and
			// "#113" name that number in every team the other filters allow
			// (a team filter is the team in scope). The ticket comes first.
			isRef, refKey, refNum = true, key, n
			// LAUN-256 (decisions-T93 #26): the identifier the issue had before a
			// team move names it too.
			matchExpr = ticketMatchExpr(key, n, arg)
			cond += " OR " + matchExpr
		}
		where = append(where, cond+")")
	}
	if f.CreatedSince != nil {
		where = append(where, "i.created_at >= "+arg(*f.CreatedSince))
	}
	if f.UpdatedSince != nil {
		where = append(where, "i.updated_at >= "+arg(*f.UpdatedSince))
	}
	if f.UpdatedBefore != nil {
		where = append(where, "i.updated_at < "+arg(*f.UpdatedBefore))
	}
	return where, matchExpr, refKey, refNum, isRef, nil
}

// ListStatementTimeout bounds one list query (LAUN-361, T131 #6). A filter on
// a big org can scan a lot; Postgres cancels the statement and the caller gets
// 503 overloaded with a text that says to narrow the filter. A variable so a
// test can lower it.
var ListStatementTimeout = 15 * time.Second

// runListQuery runs the list SELECT in a read-only transaction with a LOCAL
// statement_timeout (the setting ends with the transaction, so it never leaks
// to another request on the pooled connection).
func (s *Service) runListQuery(ctx context.Context, sql string, args []any, capHint int) ([]issueRow, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("list issues: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL statement_timeout = %d", ListStatementTimeout.Milliseconds())); err != nil {
		return nil, fmt.Errorf("list issues: %w", err)
	}
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, listErr(err)
	}
	defer rows.Close()
	raw := make([]issueRow, 0, capHint)
	for rows.Next() {
		r, err := scanIssue(rows)
		if err != nil {
			return nil, fmt.Errorf("scan issue: %w", err)
		}
		raw = append(raw, r)
	}
	if err := rows.Err(); err != nil {
		return nil, listErr(err)
	}
	return raw, nil
}

// listErr maps a Postgres query_canceled (57014, the statement timeout) to a
// 503 that names no row; anything else is internal.
func listErr(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "57014" && !errors.Is(err, context.Canceled) {
		return httpx.Errorf(http.StatusServiceUnavailable, httpx.CodeOverloaded,
			"the list took too long; narrow the filter and try again")
	}
	return fmt.Errorf("list issues: %w", err)
}

// Includes is the parsed ?include= list for GET /issues/{id}.
type Includes struct {
	Relations, Attachments, StateHistory, Comments, ChangeRequests bool
}

// ParseIncludes validates include=relations,attachments,stateHistory,comments.
func ParseIncludes(v string) (Includes, error) {
	var inc Includes
	for _, part := range splitList(v) {
		switch part {
		case "relations":
			inc.Relations = true
		case "attachments":
			inc.Attachments = true
		case "stateHistory":
			inc.StateHistory = true
		case "comments":
			inc.Comments = true
		case "changeRequests":
			inc.ChangeRequests = true
		default:
			return inc, httpx.Invalid("unknown include %q (want relations, attachments, stateHistory, comments, changeRequests)", part)
		}
	}
	return inc, nil
}

// GetIssue reads one issue by identifier or id, with the requested includes.
func (s *Service) GetIssue(ctx context.Context, org *auth.Org, p *auth.Principal, ref string, inc Includes) (Issue, error) {
	id, err := resolveIssueID(ctx, s.q, org, ref)
	if err != nil {
		return Issue{}, err
	}
	return s.getIssueByID(ctx, org, p, id, inc)
}

func (s *Service) getIssueByID(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID, inc Includes) (Issue, error) {
	orgID := org.ID
	args := []any{orgID, id}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	sel := issueSelect(org, arg, descFull)
	r, err := scanIssue(s.pool.QueryRow(ctx, sel+" WHERE i.org_id = $1 AND i.id = $2 AND "+teamScope(org, "i.team_id", arg), args...))
	if err != nil {
		return Issue{}, notFound(err, "issue")
	}
	items := []Issue{r.toIssue(p.Username, false)}
	if err := attachLabels(ctx, s.q, orgID, items); err != nil {
		return Issue{}, err
	}
	is := items[0]
	set, err := loadReactions(ctx, s.q, orgID, []uuid.UUID{id}, nil, nil)
	if err != nil {
		return Issue{}, err
	}
	is.Reactions = set.forIssue(id)
	if inc.Relations {
		rel, err := s.relationsFor(ctx, org, id)
		if err != nil {
			return Issue{}, err
		}
		is.Relations = &rel
	}
	if inc.StateHistory {
		rows, err := s.q.ListStateChanges(ctx, dbq.ListStateChangesParams{OrgID: orgID, IssueID: id})
		if err != nil {
			return Issue{}, fmt.Errorf("list state changes: %w", err)
		}
		is.StateHistory = make([]StateChange, 0, len(rows))
		for _, r := range rows {
			// T20 #23 (decisions-T93 #35): a state of a team the caller cannot see
			// is not shown. A row that moves INTO such a state is left out (the
			// row is the other team's history); a hidden FROM state reads as null.
			if !org.Access.Can(r.ToTeamID) {
				continue
			}
			from := StateChange{FromStateID: r.FromStateID, FromStateName: r.FromStateName}
			if r.FromTeamID != nil && !org.Access.Can(*r.FromTeamID) {
				from = StateChange{}
			}
			is.StateHistory = append(is.StateHistory, StateChange{
				ID: r.ID, FromStateID: from.FromStateID, FromStateName: from.FromStateName,
				ToStateID: r.ToStateID, ToStateName: r.ToStateName,
				Actor: userRef(r.ActorID, r.ActorUsername, r.ActorName), Source: r.Source, CreatedAt: r.CreatedAt,
			})
		}
	}
	if inc.Comments {
		cs, err := s.listComments(ctx, s.q, orgID, id)
		if err != nil {
			return Issue{}, err
		}
		is.Comments = cs
	}
	if inc.Attachments {
		as, err := s.listAttachments(ctx, org.Slug, orgID, id)
		if err != nil {
			return Issue{}, err
		}
		is.Attachments = as
	}
	if inc.ChangeRequests {
		crs, err := s.listChangeRequests(ctx, orgID, id)
		if err != nil {
			return Issue{}, err
		}
		if len(crs) > 0 { // an issue with no MR has no key at all
			is.ChangeRequests = crs
		}
	}
	return is, nil
}

// ticketMatchExpr is the SQL condition "this row is the ticket the query names"
// (LAUN-133), by its live identifier or by one it had before a team move
// (LAUN-256, decisions-T93 #26). A bare number (key "") matches in every team.
func ticketMatchExpr(key string, n int32, arg func(any) string) string {
	if key != "" {
		kp, np := arg(key), arg(n)
		return fmt.Sprintf("/* scope: resolved */ ((t.key = %s AND i.number = %s) OR EXISTS (SELECT 1 FROM issue_aliases ia JOIN teams iat ON iat.org_id = ia.org_id AND iat.id = ia.team_id WHERE ia.org_id = i.org_id AND ia.issue_id = i.id AND iat.key = %s AND ia.number = %s))", kp, np, kp, np)
	}
	np := arg(n)
	return fmt.Sprintf("/* scope: resolved */ (i.number = %s OR EXISTS (SELECT 1 FROM issue_aliases ia WHERE ia.org_id = i.org_id AND ia.issue_id = i.id AND ia.number = %s))", np, np)
}

// customerSortKey is the SQL expression of the customer sorts for issue alias a
// (LAUN-394, decisions-T143). customerRequests counts the requests attached to
// the issue; customerRevenue sums the revenue of the DISTINCT customers of those
// requests (a customer with two requests counts once; no revenue is 0). Both
// filter by org_id. The caller's team scope is the list's own WHERE: a request
// is visible exactly when its issue is.
func customerSortKey(orderBy, a string) string {
	q := `(/* scope: resolved */ SELECT COUNT(*)::bigint FROM customer_requests cr WHERE cr.org_id = @.org_id AND cr.issue_id = @.id)`
	if orderBy == "customerRevenue" {
		q = `(/* scope: resolved */ SELECT COALESCE(SUM(cu.revenue), 0)::bigint FROM customers cu WHERE cu.org_id = @.org_id AND cu.id IN (
			SELECT cr.customer_id FROM customer_requests cr WHERE cr.org_id = @.org_id AND cr.issue_id = @.id))`
	}
	return strings.ReplaceAll(q, "@", a)
}
