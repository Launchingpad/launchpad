package tracker

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/httpx"
)

// The org data export (LAUN-324, decisions-T56-export.md): a readable copy of
// the issues, issue comments, projects and cycles the caller may see. It is a
// read: no event, no write. The rows come from one read-only snapshot
// transaction, in keyset pages of exportPage rows, so the server holds one page
// at a time. Every query carries the team scope of T20, so a hidden row is
// absent, and a reference to a hidden row (a parent, a project, a label) is
// left out. People are usernames only; no email, token or sealed value is
// selected.

const (
	// ExportTimeout bounds one export from the first query to the last row.
	ExportTimeout = 15 * time.Minute
	exportPage    = 500
	// exportIdleTimeout ends the snapshot when it sits idle in a transaction
	// (the page is out and the client is slow); exportStatementTimeout bounds
	// one query.
	exportIdleTimeout      = "120s"
	exportStatementTimeout = "120s"
)

// ExportMaxRows is the most rows one entity may have in one export. A larger
// export is refused before the first byte (413); narrowing by team is the way.
// A variable so a test can lower it.
var ExportMaxRows = 200_000

// ExportEntities are the entity names, in the order of the output.
var ExportEntities = []string{"issues", "comments", "projects", "cycles"}

// exportEntity is one entity's query: cols are the output names (the first is
// the keyset id); sel is the select list (one expression per col); from is the
// FROM and WHERE (the scope and the team filter included); key is the column
// the keyset pages on.
type exportEntity struct {
	cols []string
	sel  string
	from string
	key  string
	// args are the bind values of the query; the from text uses the first
	// fromN (the count query binds only those: Postgres refuses a parameter
	// no text names).
	args  []any
	fromN int
}

// exportArgs collects the bind values of one entity's query, org id first.
type exportArgs struct{ list []any }

func newExportArgs(org *auth.Org) *exportArgs { return &exportArgs{list: []any{org.ID}} }

func (a *exportArgs) arg(v any) string {
	a.list = append(a.list, v)
	return "$" + strconv.Itoa(len(a.list))
}

// Export is an open export: a snapshot transaction. Close it.
type Export struct {
	tx     pgx.Tx
	ents   map[string]exportEntity
	counts map[string]int
	cancel context.CancelFunc
	ctx    context.Context
}

// Context is the export's context: it ends at ExportTimeout.
func (e *Export) Context() context.Context { return e.ctx }

// Columns returns the output column names of an entity.
func (e *Export) Columns(entity string) []string { return e.ents[entity].cols }

// Count is the number of rows entity will stream.
func (e *Export) Count(entity string) int { return e.counts[entity] }

// Close ends the snapshot.
func (e *Export) Close() {
	_ = e.tx.Rollback(context.Background())
	e.cancel()
}

// OpenExport checks the team filter (a key or an id the caller can see; a
// hidden or unknown team is a 400 in the same words), opens the snapshot and
// counts the rows. An entity over ExportMaxRows is a 413.
func (s *Service) OpenExport(ctx context.Context, org *auth.Org, team string) (*Export, error) {
	var teamID *uuid.UUID
	if team != "" {
		t, err := resolveTeam(ctx, s.q, org, team)
		if err != nil {
			return nil, invalidRef(err, "unknown team %q", team)
		}
		teamID = &t.ID
	}
	ctx, cancel := context.WithTimeout(ctx, ExportTimeout)
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		cancel()
		return nil, fmt.Errorf("export: begin: %w", err)
	}
	e := &Export{tx: tx, cancel: cancel, ctx: ctx, counts: map[string]int{}}
	// A stalled snapshot must not outlive its client: the server ends an idle
	// transaction and a slow statement by itself.
	if _, err := tx.Exec(ctx, "SET LOCAL idle_in_transaction_session_timeout = '"+exportIdleTimeout+"'"); err != nil {
		e.Close()
		return nil, fmt.Errorf("export: set timeout: %w", err)
	}
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+exportStatementTimeout+"'"); err != nil {
		e.Close()
		return nil, fmt.Errorf("export: set timeout: %w", err)
	}
	e.ents = map[string]exportEntity{
		"issues":   exportIssues(org, teamID),
		"comments": exportComments(org, teamID),
		"projects": exportProjects(org, teamID),
		"cycles":   exportCycles(org, teamID),
	}
	for _, name := range ExportEntities {
		var n int
		if err := tx.QueryRow(ctx, fmt.Sprintf("SELECT count(*) FROM (SELECT 1 %s LIMIT %d) c", e.ents[name].from, ExportMaxRows+1), e.ents[name].args[:e.ents[name].fromN]...).Scan(&n); err != nil {
			e.Close()
			return nil, fmt.Errorf("export: count %s: %w", name, err)
		}
		if n > ExportMaxRows {
			e.Close()
			return nil, httpx.Errorf(http.StatusRequestEntityTooLarge, httpx.CodePayloadTooLarge,
				"the export holds more than %d %s; narrow it with the team parameter", ExportMaxRows, name)
		}
		e.counts[name] = n
	}
	return e, nil
}

// Stream calls fn with each row of entity, in id order, one page at a time. A
// row is one value per column: string, int64, time.Time (UTC), []string or nil.
func (e *Export) Stream(entity string, fn func(row []any) error) error {
	ent := e.ents[entity]
	last := uuid.Nil.String()
	for {
		args := append(append([]any{}, ent.args...), last)
		q := fmt.Sprintf("SELECT %s %s AND %s > $%d::uuid ORDER BY %s LIMIT %d", ent.sel, ent.from, ent.key, len(args), ent.key, exportPage)
		rows, err := e.tx.Query(e.ctx, q, args...)
		if err != nil {
			return fmt.Errorf("export: %s: %w", entity, err)
		}
		n := 0
		for rows.Next() {
			vals, err := rows.Values()
			if err != nil {
				rows.Close()
				return fmt.Errorf("export: %s: %w", entity, err)
			}
			for i, v := range vals {
				vals[i] = exportValue(v)
			}
			last = vals[0].(string)
			n++
			if err := fn(vals); err != nil {
				rows.Close()
				return err
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("export: %s: %w", entity, err)
		}
		if n < exportPage {
			return nil
		}
	}
}

// exportValue normalises a pgx value.
func exportValue(v any) any {
	switch x := v.(type) {
	case time.Time:
		return x.UTC()
	case int16:
		return int64(x)
	case int32:
		return int64(x)
	case []any:
		out := make([]string, 0, len(x))
		for _, s := range x {
			if str, ok := s.(string); ok {
				out = append(out, str)
			}
		}
		return out
	}
	return v
}

// teamEq adds the team filter on col, when there is one.
func teamEq(teamID *uuid.UUID, col string, arg argFunc) string {
	if teamID == nil {
		return ""
	}
	return " AND " + col + " = " + arg(*teamID)
}

func exportIssues(org *auth.Org, teamID *uuid.UUID) exportEntity {
	a := newExportArgs(org)
	arg := a.arg
	// The from text first: the count query binds only its arguments.
	from := `FROM issues i /* scope: team */
			JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
			JOIN workflow_states ws ON ws.org_id = i.org_id AND ws.id = i.state_id
			LEFT JOIN users a ON a.id = i.assignee_id
			LEFT JOIN users cr ON cr.id = i.creator_id
			LEFT JOIN users dg ON dg.id = i.delegate_id
			LEFT JOIN issues par ON par.org_id = i.org_id AND par.id = i.parent_id AND ` + teamScope(org, "par.team_id", arg) + ` /* scope: team */
			LEFT JOIN teams pt ON pt.org_id = par.org_id AND pt.id = par.team_id
			LEFT JOIN projects pr ON pr.org_id = i.org_id AND pr.id = i.project_id AND ` + projectScope(org, "pr", arg) + ` /* scope: project */
			LEFT JOIN milestones ms ON ms.org_id = i.org_id AND ms.id = i.milestone_id AND pr.id IS NOT NULL
			LEFT JOIN cycles cy ON cy.org_id = i.org_id AND cy.id = i.cycle_id AND cy.team_id = i.team_id
			WHERE i.org_id = $1 AND ` + teamScope(org, "i.team_id", arg) + teamEq(teamID, "i.team_id", arg)
	n := len(a.list)
	sel := `/* scope: team */ i.id::text, t.key || '-' || i.number, t.key, i.title, i.description, ws.name, ws.type, i.priority, i.estimate,
			a.username, dg.username, cr.username, pt.key || '-' || par.number, pr.name, ms.name, cy.number, i.due_date::text,
			COALESCE((SELECT array_agg(l.name ORDER BY l.name) FROM issue_labels il
				JOIN labels l ON l.org_id = il.org_id AND l.id = il.label_id
				WHERE il.org_id = i.org_id AND il.issue_id = i.id AND (l.team_id IS NULL OR ` + teamScope(org, "l.team_id", arg) + `)), '{}'::text[]),
			i.created_at, i.updated_at, i.started_at, i.completed_at, i.canceled_at, i.archived_at`
	return exportEntity{
		cols: []string{"id", "identifier", "team", "title", "description", "state", "stateType", "priority", "estimate",
			"assignee", "delegate", "creator", "parent", "project", "milestone", "cycle", "dueDate", "labels",
			"createdAt", "updatedAt", "startedAt", "completedAt", "canceledAt", "archivedAt"},
		sel: sel, from: from, key: "i.id", args: a.list, fromN: n,
	}
}

func exportComments(org *auth.Org, teamID *uuid.UUID) exportEntity {
	a := newExportArgs(org)
	arg := a.arg
	from := `FROM comments c /* scope: team */
			JOIN issues i ON i.org_id = c.org_id AND i.id = c.issue_id
			JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
			LEFT JOIN users u ON u.id = c.author_id
			WHERE c.org_id = $1 AND c.issue_id IS NOT NULL AND ` + teamScope(org, "i.team_id", arg) + teamEq(teamID, "i.team_id", arg)
	return exportEntity{
		cols: []string{"id", "issue", "parentId", "author", "body", "createdAt", "updatedAt", "editedAt"},
		sel:  `c.id::text, t.key || '-' || i.number, c.parent_id::text, u.username, c.body, c.created_at, c.updated_at, c.edited_at`,
		from: from, key: "c.id", args: a.list, fromN: len(a.list),
	}
}

func exportProjects(org *auth.Org, teamID *uuid.UUID) exportEntity {
	a := newExportArgs(org)
	arg := a.arg
	filter := ""
	if teamID != nil {
		filter = " /* scope: project */ AND EXISTS (SELECT 1 FROM project_teams ft WHERE ft.org_id = p.org_id AND ft.project_id = p.id AND ft.team_id = " + arg(*teamID) + ")"
	}
	from := `FROM projects p /* scope: project */
			JOIN project_statuses ps ON ps.org_id = p.org_id AND ps.id = p.status_id
			LEFT JOIN users u ON u.id = p.lead_id
			WHERE p.org_id = $1 AND ` + projectScope(org, "p", arg) + filter
	n := len(a.list)
	sel := `/* scope: project */ p.id::text, p.name, p.description, p.content, p.state, ps.name, u.username, p.start_date::text, p.target_date::text,
			COALESCE((SELECT array_agg(pt.key ORDER BY pt.key) FROM project_teams x
				JOIN teams pt ON pt.org_id = x.org_id AND pt.id = x.team_id
				WHERE x.org_id = p.org_id AND x.project_id = p.id AND ` + teamScope(org, "x.team_id", arg) + `), '{}'::text[]),
			p.emoji, p.created_at, p.updated_at, p.started_at, p.completed_at, p.canceled_at, p.archived_at`
	return exportEntity{
		cols: []string{"id", "name", "description", "content", "state", "status", "lead", "startDate", "targetDate", "teams", "emoji",
			"createdAt", "updatedAt", "startedAt", "completedAt", "canceledAt", "archivedAt"},
		sel: sel, from: from, key: "p.id", args: a.list, fromN: n,
	}
}

func exportCycles(org *auth.Org, teamID *uuid.UUID) exportEntity {
	a := newExportArgs(org)
	arg := a.arg
	from := `FROM cycles c /* scope: team */
			JOIN teams t ON t.org_id = c.org_id AND t.id = c.team_id
			WHERE c.org_id = $1 AND ` + teamScope(org, "c.team_id", arg) + teamEq(teamID, "c.team_id", arg)
	return exportEntity{
		cols: []string{"id", "team", "number", "name", "description", "startsAt", "endsAt", "completedAt", "createdAt", "updatedAt", "archivedAt"},
		sel:  `c.id::text, t.key, c.number, c.name, c.description, c.starts_at, c.ends_at, c.completed_at, c.created_at, c.updated_at, c.archived_at`,
		from: from, key: "c.id", args: a.list, fromN: len(a.list),
	}
}
