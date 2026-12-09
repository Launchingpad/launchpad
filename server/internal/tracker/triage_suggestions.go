package tracker

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/httpx"
)

// Triage suggestions (LAUN-314, decisions-T118-triage-suggestions.md): rule
// based hints for one issue, with no model and no outside service. Duplicates
// come from the likeness of titles (Postgres full-text lexemes); labels and an
// assignee come from those similar issues and from the latest issues of the
// same reporter. The hints are computed on read from the rows the caller can
// see (T20): a hidden team's issue is never a source and never named.

// Tuning of the rules (decisions-T118 #2 to #4).
const (
	suggestMinScore    = 0.4 // lowest title likeness (0 to 1) of a similar issue
	suggestSimilarRows = 10  // similar issues read; the sources of every hint
	// suggestCandidateCap bounds the scoring: only this many matching issues (newest first) are scored.
	suggestCandidateCap = 500
	// suggestQueryTimeout bounds the similar-issue query (#13): a slow one gives no hints, not an error.
	suggestQueryTimeout  = 1500 * time.Millisecond
	suggestMaxDuplicates = 5
	suggestMaxLabels     = 5
	suggestMaxAssignees  = 3
	suggestReporterRows  = 20 // the reporter's latest issues in the team
	suggestReporterMin   = 3  // a reporter's habit: at least this many issues...
	// ...and at least half of the reporter's rows.
)

// Hint kinds, and the fixed words of a reason (never a title or a name).
const (
	SuggestDuplicate = "duplicate"
	SuggestLabel     = "label"
	SuggestAssignee  = "assignee"

	reasonSimilar  = "similar"
	reasonReporter = "reporter"
)

// SuggestedDuplicate is an issue that may be the same as the one asked about.
type SuggestedDuplicate struct {
	Issue IssueRef `json:"issue"`
	Score float64  `json:"score"`
}

// SuggestedLabel is a label that may fit. Support is how many source issues
// carry it; Reasons are "similar" and/or "reporter".
type SuggestedLabel struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Color   string    `json:"color"`
	Reasons []string  `json:"reasons"`
	Support int       `json:"support"`
}

// SuggestedAssignee is a member who may fit. Same Support and Reasons.
type SuggestedAssignee struct {
	User    UserRef  `json:"user"`
	Reasons []string `json:"reasons"`
	Support int      `json:"support"`
}

// Suggestions is every open hint for one issue.
type Suggestions struct {
	Duplicates []SuggestedDuplicate `json:"duplicates"`
	Labels     []SuggestedLabel     `json:"labels"`
	Assignees  []SuggestedAssignee  `json:"assignees"`
}

// tally counts how many source issues name a value, per source.
type tally struct{ similar, reporter int }

func (t tally) reasons() []string {
	var r []string
	if t.similar > 0 {
		r = append(r, reasonSimilar)
	}
	if t.reporter > 0 {
		r = append(r, reasonReporter)
	}
	return r
}

// qualifies is the rule: the value is on a similar issue, or it is the
// reporter's habit (suggestReporterMin issues and half of the reporter rows).
func (t tally) qualifies(reporterRows int) bool {
	return t.similar > 0 || (t.reporter >= suggestReporterMin && t.reporter*2 >= reporterRows)
}

// suggestionsFor computes the hints of the issue ref resolves to, for the
// caller. withDecided keeps the hints the caller already decided on (accept and
// dismiss check against it); a read leaves them out.
func (s *Service) suggestionsFor(ctx context.Context, org *auth.Org, p *auth.Principal, ref string, withDecided bool) (uuid.UUID, Suggestions, error) {
	out := Suggestions{Duplicates: []SuggestedDuplicate{}, Labels: []SuggestedLabel{}, Assignees: []SuggestedAssignee{}}
	id, err := resolveIssueID(ctx, s.q, org, ref)
	if err != nil {
		return id, out, err
	}
	all, ids := org.Access.Args()
	base, err := s.q.SuggestIssueBasics(ctx, dbq.SuggestIssueBasicsParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
	if err != nil {
		return id, out, notFound(err, "issue")
	}
	decided := map[string]bool{}
	if !withDecided {
		rows, err := s.q.ListSuggestionDecisions(ctx, dbq.ListSuggestionDecisionsParams{OrgID: org.ID, IssueID: id, UserID: p.UserID})
		if err != nil {
			return id, out, fmt.Errorf("list suggestion decisions: %w", err)
		}
		for _, r := range rows {
			decided[r.Kind+":"+r.ValueID.String()] = true
		}
	}

	// The similar-issue query has its own deadline: if it is slow the hints that need it are
	// left out (no duplicates, and labels and assignee from the reporter only), never an error.
	qctx, cancel := context.WithTimeout(ctx, suggestQueryTimeout)
	similar, err := s.q.SuggestSimilarIssues(qctx, dbq.SuggestSimilarIssuesParams{
		OrgID: org.ID, ID: id, MinScore: suggestMinScore, MaxRows: suggestSimilarRows, CandCap: suggestCandidateCap, AllTeams: all, TeamIds: ids})
	cancel()
	if err != nil {
		if !isQueryTimeout(err, ctx) {
			return id, out, fmt.Errorf("similar issues: %w", err)
		}
		similar = nil
	}
	for _, c := range similar {
		if len(out.Duplicates) == suggestMaxDuplicates || decided[SuggestDuplicate+":"+c.ID.String()] {
			continue
		}
		out.Duplicates = append(out.Duplicates, SuggestedDuplicate{
			Issue: IssueRef{ID: c.ID, Identifier: Identifier(c.TeamKey, c.Number), Title: c.Title, StateName: c.StateName, StateType: c.StateType},
			Score: float64(int(c.Score*100+0.5)) / 100})
	}

	// The reporter's latest issues in this team (a reporter we do not know has none).
	var reporter []dbq.SuggestReporterIssuesRow
	if base.CreatorID != nil {
		reporter, err = s.q.SuggestReporterIssues(ctx, dbq.SuggestReporterIssuesParams{
			OrgID: org.ID, TeamID: base.TeamID, CreatorID: *base.CreatorID, IssueID: id, MaxRows: suggestReporterRows, AllTeams: all, TeamIds: ids})
		if err != nil {
			return id, out, fmt.Errorf("reporter issues: %w", err)
		}
	}

	if err := s.labelHints(ctx, org, id, base.TeamID, similar, reporter, decided, &out); err != nil {
		return id, out, err
	}
	if base.AssigneeID == nil {
		if err := s.assigneeHints(ctx, org, base.TeamID, similar, reporter, decided, &out); err != nil {
			return id, out, err
		}
	}
	return id, out, nil
}

func (s *Service) labelHints(ctx context.Context, org *auth.Org, id, teamID uuid.UUID, similar []dbq.SuggestSimilarIssuesRow,
	reporter []dbq.SuggestReporterIssuesRow, decided map[string]bool, out *Suggestions) error {
	isSimilar := map[uuid.UUID]bool{}
	src := make([]uuid.UUID, 0, len(similar)+len(reporter))
	for _, c := range similar {
		isSimilar[c.ID] = true
		src = append(src, c.ID)
	}
	isReporter := map[uuid.UUID]bool{}
	for _, r := range reporter {
		isReporter[r.ID] = true
		src = append(src, r.ID)
	}
	if len(src) == 0 {
		return nil
	}
	rows, err := s.q.SuggestLabelsOfIssues(ctx, dbq.SuggestLabelsOfIssuesParams{OrgID: org.ID, IssueIds: src, TeamID: teamID})
	if err != nil {
		return fmt.Errorf("suggest labels: %w", err)
	}
	have := map[uuid.UUID]bool{}
	own, err := s.q.SuggestIssueLabelIDs(ctx, dbq.SuggestIssueLabelIDsParams{OrgID: org.ID, IssueID: id})
	if err != nil {
		return fmt.Errorf("issue labels: %w", err)
	}
	for _, l := range own {
		have[l] = true
	}
	tallies := map[uuid.UUID]*tally{}
	info := map[uuid.UUID]SuggestedLabel{}
	for _, r := range rows {
		if have[r.LabelID] || decided[SuggestLabel+":"+r.LabelID.String()] {
			continue
		}
		t := tallies[r.LabelID]
		if t == nil {
			t = &tally{}
			tallies[r.LabelID] = t
			info[r.LabelID] = SuggestedLabel{ID: r.LabelID, Name: r.Name, Color: r.Color}
		}
		if isSimilar[r.IssueID] {
			t.similar++
		}
		if isReporter[r.IssueID] {
			t.reporter++
		}
	}
	for lid, t := range tallies {
		if !t.qualifies(len(reporter)) {
			continue
		}
		l := info[lid]
		l.Reasons, l.Support = t.reasons(), t.similar+t.reporter
		out.Labels = append(out.Labels, l)
	}
	sort.Slice(out.Labels, func(i, j int) bool {
		a, b := out.Labels[i], out.Labels[j]
		if ta, tb := tallies[a.ID], tallies[b.ID]; ta.similar != tb.similar {
			return ta.similar > tb.similar
		}
		if a.Support != b.Support {
			return a.Support > b.Support
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	if len(out.Labels) > suggestMaxLabels {
		out.Labels = out.Labels[:suggestMaxLabels]
	}
	return nil
}

func (s *Service) assigneeHints(ctx context.Context, org *auth.Org, teamID uuid.UUID, similar []dbq.SuggestSimilarIssuesRow,
	reporter []dbq.SuggestReporterIssuesRow, decided map[string]bool, out *Suggestions) error {
	tallies := map[uuid.UUID]*tally{}
	add := func(a *uuid.UUID, isSim bool) {
		if a == nil || decided[SuggestAssignee+":"+a.String()] {
			return
		}
		t := tallies[*a]
		if t == nil {
			t = &tally{}
			tallies[*a] = t
		}
		if isSim {
			t.similar++
		} else {
			t.reporter++
		}
	}
	for _, c := range similar {
		add(c.AssigneeID, true)
	}
	for _, r := range reporter {
		add(r.AssigneeID, false)
	}
	cand := []uuid.UUID{}
	for u, t := range tallies {
		if t.qualifies(len(reporter)) {
			cand = append(cand, u)
		}
	}
	if len(cand) == 0 {
		return nil
	}
	// Only a member who can see the team can take the issue (T20): the rest is dropped.
	users, err := s.q.SuggestAssignableUsers(ctx, dbq.SuggestAssignableUsersParams{OrgID: org.ID, UserIds: cand, TeamID: teamID})
	if err != nil {
		return fmt.Errorf("assignable users: %w", err)
	}
	for _, u := range users {
		t := tallies[u.ID]
		out.Assignees = append(out.Assignees, SuggestedAssignee{
			User: UserRef{ID: u.ID, Username: u.Username, Name: u.Name}, Reasons: t.reasons(), Support: t.similar + t.reporter})
	}
	sort.Slice(out.Assignees, func(i, j int) bool {
		a, b := out.Assignees[i], out.Assignees[j]
		if ta, tb := tallies[a.User.ID], tallies[b.User.ID]; ta.similar != tb.similar {
			return ta.similar > tb.similar
		}
		if a.Support != b.Support {
			return a.Support > b.Support
		}
		return a.User.Username < b.User.Username
	})
	if len(out.Assignees) > suggestMaxAssignees {
		out.Assignees = out.Assignees[:suggestMaxAssignees]
	}
	return nil
}

// ListSuggestions returns the open hints of an issue (the 404 of a missing or
// hidden issue).
func (s *Service) ListSuggestions(ctx context.Context, org *auth.Org, p *auth.Principal, ref string) (Suggestions, error) {
	_, sug, err := s.suggestionsFor(ctx, org, p, ref, false)
	return sug, err
}

// SuggestionDecisionInput is the body of accept and dismiss. Value is an issue
// identifier or id (duplicate), a label id (label) or a user id (assignee).
type SuggestionDecisionInput struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// DecideSuggestion accepts (applies) or dismisses one hint, then returns the
// open hints. The hint must be one the rules give now (a hint the caller
// decided on before still counts, so a decision can be changed). Accepting
// goes through the normal write path (UpdateIssue, CreateRelation), so it
// needs the same scope as a PATCH and emits that event; a dismissal is the
// member's private row and emits none (#9).
func (s *Service) DecideSuggestion(ctx context.Context, org *auth.Org, p *auth.Principal, ref string, accept bool, in SuggestionDecisionInput) (Suggestions, error) {
	if in.Kind != SuggestDuplicate && in.Kind != SuggestLabel && in.Kind != SuggestAssignee {
		return Suggestions{}, httpx.Invalid("kind must be duplicate, label or assignee")
	}
	id, sug, err := s.suggestionsFor(ctx, org, p, ref, true)
	if err != nil {
		return Suggestions{}, err
	}
	value := strings.TrimSpace(in.Value)
	var valueID uuid.UUID
	var apply func() error
	notCurrent := httpx.Invalid("that suggestion is not current")
	switch in.Kind {
	case SuggestDuplicate:
		found := false
		for _, d := range sug.Duplicates {
			if value == d.Issue.Identifier || value == d.Issue.ID.String() {
				found, valueID = true, d.Issue.ID
				ident := d.Issue.Identifier
				apply = func() error {
					_, err := s.CreateRelation(ctx, org, p, id.String(), RelationInput{Type: "duplicateOf", Issue: ident})
					return err
				}
			}
		}
		if !found {
			return Suggestions{}, notCurrent
		}
	case SuggestLabel:
		for _, l := range sug.Labels {
			if value == l.ID.String() {
				valueID = l.ID
				lid := l.ID.String()
				apply = func() error {
					_, err := s.UpdateIssue(ctx, org, p, id.String(), UpdateIssueInput{AddLabels: []string{lid}})
					return err
				}
			}
		}
		if apply == nil {
			return Suggestions{}, notCurrent
		}
	case SuggestAssignee:
		for _, a := range sug.Assignees {
			if value == a.User.ID.String() {
				valueID = a.User.ID
				name := a.User.Username
				apply = func() error {
					_, err := s.UpdateIssue(ctx, org, p, id.String(), UpdateIssueInput{Assignee: httpx.Opt[string]{Set: true, V: name}})
					return err
				}
			}
		}
		if apply == nil {
			return Suggestions{}, notCurrent
		}
	}
	decision := "dismissed"
	if accept {
		decision = "accepted"
		if err := apply(); err != nil {
			return Suggestions{}, err
		}
	}
	if err := s.q.UpsertSuggestionDecision(ctx, dbq.UpsertSuggestionDecisionParams{
		OrgID: org.ID, IssueID: id, UserID: p.UserID, Kind: in.Kind, ValueID: valueID, Decision: decision}); err != nil {
		return Suggestions{}, fmt.Errorf("record suggestion decision: %w", err)
	}
	return s.ListSuggestions(ctx, org, p, id.String())
}

// isQueryTimeout is true when err is the deadline of suggestQueryTimeout (or the
// server's own cancel of it), and the caller's own context is still alive.
func isQueryTimeout(err error, parent context.Context) bool {
	if parent.Err() != nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "57014" // query_canceled
}
