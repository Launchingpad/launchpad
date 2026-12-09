package tracker

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
)

// Triage rules (LAUN-282, docs/internal/decisions-T105-triage-rules.md). A team
// keeps an ordered list of rules. When an issue enters a triage state (made in
// one, or moved into one from another type), the FIRST enabled rule whose
// conditions all hold sets an assignee, a project, a priority and adds labels,
// in the same transaction as the write that put the issue there. A rule never
// changes state or team, so it cannot start itself again, and it never gives
// access: an assignee who cannot see the team is skipped and flagged.

// ActSourceTriageRule is the activity source of a change a rule made.
const ActSourceTriageRule = "triage_rule"

// Limits and fixed words.
const (
	maxTriageRules       = 20
	maxTriageRuleName    = 80
	maxTriageRuleLabels  = 20
	TriageProblemNoAcces = "assignee_no_access"
	TriageProblemLabel   = "label_archived"
	TriageProblemProject = "project_no_access"
	TriageProblemNoAct   = "no_action"
)

// TriageMatch holds the conditions of a rule. Every condition that is set
// must hold; a rule with none matches every issue that enters triage.
type TriageMatch struct {
	// LabelIDs: the issue carries at least one of these (empty: no condition).
	LabelIDs []uuid.UUID `json:"labelIds"`
	// Priorities: the issue has one of these priorities, 0 to 4 (empty: no condition).
	Priorities []int `json:"priorities"`
	// Unassigned: the issue has no assignee.
	Unassigned bool `json:"unassigned"`
	// ProjectID: the issue is in this project.
	ProjectID *uuid.UUID `json:"projectId"`
}

// TriageSet holds the actions of a rule. A null field changes nothing.
type TriageSet struct {
	// AssigneeID: a user (a person or an agent) who sees the team.
	AssigneeID  *uuid.UUID  `json:"assigneeId"`
	ProjectID   *uuid.UUID  `json:"projectId"`
	Priority    *int        `json:"priority"`
	AddLabelIDs []uuid.UUID `json:"addLabelIds"`
}

// TriageRule is one rule of a team, in answer order (its position).
type TriageRule struct {
	ID      uuid.UUID   `json:"id"`
	Name    string      `json:"name"`
	Enabled bool        `json:"enabled"`
	Match   TriageMatch `json:"match"`
	Set     TriageSet   `json:"set"`
	// Problem is null, or a fixed word: no_action (the rule has no action left,
	// a project it set was deleted; it is skipped), assignee_no_access (the
	// assignee does not see the team now, the assignee action is skipped),
	// project_no_access (a project of the rule is not open to the team now) or
	// label_archived (an add-label is archived, it is not added).
	Problem *string `json:"problem"`
}

// TriageRules is the GET and PUT /teams/{team}/triage-rules answer.
type TriageRules struct {
	TeamID uuid.UUID `json:"teamId"`
	// Mode: "first" (the first matching rule runs) or "all" (every matching
	// rule runs in order; the first to set a field keeps it). LAUN-390.
	Mode  string       `json:"mode"`
	Rules []TriageRule `json:"rules"`
}

// TriageRuleInput is one rule in a PUT. The id of a rule is not sent: the
// server makes a new one for every rule on every change.
type TriageRuleInput struct {
	Name    string      `json:"name"`
	Enabled *bool       `json:"enabled"` // absent: true
	Match   TriageMatch `json:"match"`
	Set     TriageSet   `json:"set"`
}

// TriageRulesInput is the PUT body: the whole ordered list.
type TriageRulesInput struct {
	Rules *[]TriageRuleInput `json:"rules"`
	Mode  *string            `json:"mode"` // absent: keep the team's mode
}

// TriagePreviewInput is the POST .../triage-rules/preview body.
type TriagePreviewInput struct {
	Issue string `json:"issue"` // identifier or id of an issue of the team
}

// TriageSkip names an action a rule would not take, and why (fixed words).
type TriageSkip struct {
	Field  string `json:"field"`  // assignee | project | priority | labels
	Reason string `json:"reason"` // assignee_no_access | project_no_access | label_archived | milestone_set | set_by_caller | already_set | earlier_rule
}

// TriagePreviewRule is one rule of a dry run: what that rule alone would do.
type TriagePreviewRule struct {
	RuleID   uuid.UUID    `json:"ruleId"`
	RuleName string       `json:"ruleName"`
	Changes  []string     `json:"changes"`
	Skipped  []TriageSkip `json:"skipped"`
}

// TriagePreview is the answer of the dry run. Nothing was written.
type TriagePreview struct {
	Matched bool `json:"matched"`
	// Rules lists every rule that would run, in order (one in mode first).
	Rules    []TriagePreviewRule `json:"rules"`
	RuleID   *uuid.UUID          `json:"ruleId"`
	RuleName *string             `json:"ruleName"`
	Changes  []string            `json:"changes"` // fields it would change: assignee, project, priority, labels
	Skipped  []TriageSkip        `json:"skipped"`
}

// --- loading ---------------------------------------------------------------

func loadTriageRules(ctx context.Context, q *dbq.Queries, orgID, teamID uuid.UUID) ([]TriageRule, error) {
	rows, err := q.ListTriageRules(ctx, dbq.ListTriageRulesParams{OrgID: orgID, TeamID: teamID})
	if err != nil {
		return nil, fmt.Errorf("list triage rules: %w", err)
	}
	labels, err := q.ListTriageRuleLabels(ctx, dbq.ListTriageRuleLabelsParams{OrgID: orgID, TeamID: teamID})
	if err != nil {
		return nil, fmt.Errorf("list triage rule labels: %w", err)
	}
	out := make([]TriageRule, 0, len(rows))
	for _, r := range rows {
		rule := TriageRule{
			ID: r.ID, Name: r.Name, Enabled: r.Enabled,
			Match: TriageMatch{LabelIDs: []uuid.UUID{}, Priorities: []int{}, Unassigned: r.MatchUnassigned, ProjectID: r.MatchProjectID},
			Set:   TriageSet{AssigneeID: r.SetAssigneeID, ProjectID: r.SetProjectID, AddLabelIDs: []uuid.UUID{}},
		}
		for _, p := range r.MatchPriorities {
			rule.Match.Priorities = append(rule.Match.Priorities, int(p))
		}
		if r.SetPriority != nil {
			p := int(*r.SetPriority)
			rule.Set.Priority = &p
		}
		for _, l := range labels {
			if l.RuleID != r.ID {
				continue
			}
			if l.Kind == "match" {
				rule.Match.LabelIDs = append(rule.Match.LabelIDs, l.LabelID)
			} else {
				rule.Set.AddLabelIDs = append(rule.Set.AddLabelIDs, l.LabelID)
			}
		}
		out = append(out, rule)
	}
	return out, nil
}

// --- the engine ------------------------------------------------------------

// triageFacts is what a rule's conditions read: the issue as it is when it
// enters triage (the caller's own changes of the same request included).
type triageFacts struct {
	labelIDs    []uuid.UUID
	priority    int16
	assigneeID  *uuid.UUID
	projectID   *uuid.UUID
	milestoneID *uuid.UUID
	// What the caller of this request set itself (read from the REQUEST, not
	// from what changed): a rule never overwrites it.
	byCallerAssignee, byCallerProject, byCallerPriority bool
	// fillOnly: the issue RE-enters triage from another state. The rule fills
	// only fields that are empty and never overwrites a value (decisions-T105 #11).
	fillOnly bool
}

// hasAction tells whether a rule does anything. A rule whose only action
// vanished (its project was deleted) does nothing, and must not shadow the
// rules after it.
func (r TriageRule) hasAction() bool {
	return r.Set.AssigneeID != nil || r.Set.ProjectID != nil || r.Set.Priority != nil || len(r.Set.AddLabelIDs) > 0
}

func (m TriageMatch) matches(f triageFacts) bool {
	if len(m.LabelIDs) > 0 && !slices.ContainsFunc(m.LabelIDs, func(id uuid.UUID) bool { return slices.Contains(f.labelIDs, id) }) {
		return false
	}
	if len(m.Priorities) > 0 && !slices.Contains(m.Priorities, int(f.priority)) {
		return false
	}
	if m.Unassigned && f.assigneeID != nil {
		return false
	}
	if m.ProjectID != nil && (f.projectID == nil || *f.projectID != *m.ProjectID) {
		return false
	}
	return true
}

// Triage rule modes (LAUN-390, decisions-T105 #33).
const (
	TriageRulesFirst = "first" // the first matching rule runs (default)
	TriageRulesAll   = "all"   // every matching rule runs in order; the first to set a field keeps it
)

// TriageSkipEarlier is the skip reason of a field an earlier rule of the same
// run already set (mode all).
const TriageSkipEarlier = "earlier_rule"

// triagePart is what one matching rule does to one issue. A nil field is no
// change. It holds only values that DIFFER from the issue as the rule saw it;
// from* are those values (after the earlier rules of the run).
type triagePart struct {
	rule         TriageRule
	assignee     *uuid.UUID
	project      *uuid.UUID
	priority     *int16
	addLabels    []uuid.UUID
	skipped      []TriageSkip
	fromAssignee *uuid.UUID
	fromProject  *uuid.UUID
	fromPriority int16
}

func (p *triagePart) changes() []string {
	var out []string
	if p.assignee != nil {
		out = append(out, "assignee")
	}
	if p.priority != nil {
		out = append(out, "priority")
	}
	if p.project != nil {
		out = append(out, "projectId")
	}
	if len(p.addLabels) > 0 {
		out = append(out, "labels")
	}
	return out
}

// triagePlan is what the matching rules do to one issue: the merged values
// (what the write applies) and the parts, one per matching rule in order. In
// mode first there is one part.
type triagePlan struct {
	rule      TriageRule // the first matching rule
	assignee  *uuid.UUID
	project   *uuid.UUID
	priority  *int16
	addLabels []uuid.UUID
	skipped   []TriageSkip
	parts     []triagePart
}

func (p *triagePlan) changes() []string {
	var out []string
	if p.assignee != nil {
		out = append(out, "assignee")
	}
	if p.priority != nil {
		out = append(out, "priority")
	}
	if p.project != nil {
		out = append(out, "projectId")
	}
	if len(p.addLabels) > 0 {
		out = append(out, "labels")
	}
	return out
}

// firedIDs are the ids of the rules that changed something, in order.
func (p *triagePlan) firedIDs() []uuid.UUID {
	var out []uuid.UUID
	for i := range p.parts {
		if len(p.parts[i].changes()) > 0 {
			out = append(out, p.parts[i].rule.ID)
		}
	}
	return out
}

// eventFields adds the rule ids (ids only) to an event payload.
func (p *triagePlan) eventFields(payload map[string]any) {
	ids := p.firedIDs()
	if len(ids) == 0 {
		return
	}
	payload["triageRuleId"] = ids[0]
	if len(ids) > 1 {
		payload["triageRuleIds"] = ids
	}
}

// writeActivity writes the timeline rows of every part that changed something
// (source triage_rule, no actor, that rule's name).
func (p *triagePlan) writeActivity(ctx context.Context, q *dbq.Queries, orgID, issueID uuid.UUID) error {
	for i := range p.parts {
		part := &p.parts[i]
		if len(part.changes()) == 0 {
			continue
		}
		rows, err := triageRows(ctx, q, orgID, part)
		if err != nil {
			return err
		}
		if err := insertTriageActivity(ctx, q, orgID, issueID, part.rule.Name, rows); err != nil {
			return err
		}
	}
	return nil
}

// planTriage picks the enabled rules that match and works out what they would
// change. Mode first: the first match only. Mode all: every match in order, the
// conditions read from the issue as it enters (not as the earlier rules left
// it); the first rule to set a field keeps it. It writes nothing. A nil plan:
// no rule matched.
func planTriage(ctx context.Context, q *dbq.Queries, orgID, teamID uuid.UUID, rules []TriageRule, mode string, f triageFacts) (*triagePlan, error) {
	plan := &triagePlan{}
	cur := f
	cur.labelIDs = slices.Clone(f.labelIDs)
	var claimed triageClaimed
	for _, r := range rules {
		if !r.Enabled || !r.hasAction() || !r.Match.matches(f) {
			continue
		}
		part, err := planTriageRule(ctx, q, orgID, teamID, r, cur, &claimed)
		if err != nil {
			return nil, err
		}
		plan.parts = append(plan.parts, part)
		if part.assignee != nil {
			plan.assignee = part.assignee
			cur.assigneeID = part.assignee
		}
		if part.project != nil {
			plan.project = part.project
			cur.projectID = part.project
		}
		if part.priority != nil {
			plan.priority = part.priority
			cur.priority = *part.priority
		}
		plan.addLabels = append(plan.addLabels, part.addLabels...)
		cur.labelIDs = append(cur.labelIDs, part.addLabels...)
		for _, sk := range part.skipped {
			if !slices.Contains(plan.skipped, sk) {
				plan.skipped = append(plan.skipped, sk)
			}
		}
		if mode != TriageRulesAll {
			break
		}
	}
	if len(plan.parts) == 0 {
		return nil, nil
	}
	plan.rule = plan.parts[0].rule
	return plan, nil
}

// triageClaimed marks the fields an earlier rule of the run already set.
type triageClaimed struct{ assignee, project, priority bool }

// planTriageRule works out one rule against the issue as it stands now.
func planTriageRule(ctx context.Context, q *dbq.Queries, orgID, teamID uuid.UUID, r TriageRule, f triageFacts, claimed *triageClaimed) (triagePart, error) {
	p := triagePart{rule: r, fromAssignee: f.assigneeID, fromProject: f.projectID, fromPriority: f.priority}
	if a := r.Set.AssigneeID; a != nil && !eqPtr(a, f.assigneeID) {
		switch {
		case claimed.assignee:
			p.skipped = append(p.skipped, TriageSkip{"assignee", TriageSkipEarlier})
		case f.byCallerAssignee:
			p.skipped = append(p.skipped, TriageSkip{"assignee", "set_by_caller"})
		case f.fillOnly && f.assigneeID != nil:
			p.skipped = append(p.skipped, TriageSkip{"assignee", "already_set"})
		default:
			if _, err := q.TriageUserSeesTeam(ctx, dbq.TriageUserSeesTeamParams{OrgID: orgID, UserID: *a, TeamID: teamID}); err != nil {
				if err != pgx.ErrNoRows {
					return p, fmt.Errorf("triage assignee access: %w", err)
				}
				p.skipped = append(p.skipped, TriageSkip{"assignee", TriageProblemNoAcces})
			} else {
				p.assignee = a
				claimed.assignee = true
			}
		}
	}
	if pr := r.Set.Priority; pr != nil && int16(*pr) != f.priority {
		if claimed.priority {
			p.skipped = append(p.skipped, TriageSkip{"priority", TriageSkipEarlier})
		} else if f.byCallerPriority {
			p.skipped = append(p.skipped, TriageSkip{"priority", "set_by_caller"})
		} else if f.fillOnly && f.priority != 0 {
			p.skipped = append(p.skipped, TriageSkip{"priority", "already_set"})
		} else {
			v := int16(*pr)
			p.priority = &v
			claimed.priority = true
		}
	}
	if pj := r.Set.ProjectID; pj != nil && !eqPtr(pj, f.projectID) {
		switch {
		case claimed.project:
			p.skipped = append(p.skipped, TriageSkip{"project", TriageSkipEarlier})
		case f.byCallerProject:
			p.skipped = append(p.skipped, TriageSkip{"project", "set_by_caller"})
		case f.fillOnly && f.projectID != nil:
			p.skipped = append(p.skipped, TriageSkip{"project", "already_set"})
		case f.milestoneID != nil:
			// A milestone belongs to one project: the rule never clears it.
			p.skipped = append(p.skipped, TriageSkip{"project", "milestone_set"})
		default:
			if _, err := q.TriageProjectOpenToTeam(ctx, dbq.TriageProjectOpenToTeamParams{OrgID: orgID, ID: *pj, TeamID: teamID}); err == nil {
				p.project = pj
				claimed.project = true
			} else if err == pgx.ErrNoRows {
				// Not open to the team now (its teams changed since the PUT): skipped and flagged.
				p.skipped = append(p.skipped, TriageSkip{"project", TriageProblemProject})
			} else {
				return p, fmt.Errorf("triage project: %w", err)
			}
		}
	}
	if len(r.Set.AddLabelIDs) > 0 {
		live, err := q.TriageLabelsLive(ctx, dbq.TriageLabelsLiveParams{OrgID: orgID, Ids: r.Set.AddLabelIDs, TeamID: teamID})
		if err != nil {
			return p, fmt.Errorf("triage labels: %w", err)
		}
		for _, l := range r.Set.AddLabelIDs {
			switch {
			case !slices.Contains(live, l):
				if !slices.Contains(p.skipped, TriageSkip{"labels", TriageProblemLabel}) {
					p.skipped = append(p.skipped, TriageSkip{"labels", TriageProblemLabel})
				}
			case !slices.Contains(f.labelIDs, l):
				p.addLabels = append(p.addLabels, l)
			}
		}
	}
	return p, nil
}

// enteredTriage tells whether a state change puts an issue into triage: the
// new state is of type triage and the old one is not.
func enteredTriage(from, to *dbq.WorkflowState) bool {
	return from != nil && to != nil && to.Type == "triage" && from.Type != "triage"
}

// triageRows makes the timeline rows of one rule's part.
func triageRows(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, p *triagePart) ([]activityRow, error) {
	fromAssignee, fromProject, fromPriority := p.fromAssignee, p.fromProject, p.fromPriority
	var rows []activityRow
	if p.assignee != nil {
		from, err := snapUser(ctx, q, fromAssignee)
		if err != nil {
			return nil, err
		}
		to, err := snapUser(ctx, q, p.assignee)
		if err != nil {
			return nil, err
		}
		rows = append(rows, activityRow{ActAssignee, from, to})
	}
	if p.priority != nil {
		rows = append(rows, activityRow{ActPriority, fromPriority, *p.priority})
	}
	if p.project != nil {
		from, err := snapProject(ctx, q, orgID, fromProject)
		if err != nil {
			return nil, err
		}
		to, err := snapProject(ctx, q, orgID, p.project)
		if err != nil {
			return nil, err
		}
		rows = append(rows, activityRow{ActProject, from, to})
	}
	snaps, err := labelSnaps(ctx, q, orgID, p.addLabels)
	if err != nil {
		return nil, err
	}
	for _, sn := range snaps {
		rows = append(rows, activityRow{kind: ActLabelAdded, to: sn})
	}
	return rows, nil
}

// insertTriageActivity writes a plan's rows: source triage_rule, no actor,
// the rule's name.
func insertTriageActivity(ctx context.Context, q *dbq.Queries, orgID, issueID uuid.UUID, ruleName string, rows []activityRow) error {
	for _, r := range rows {
		from, err := jsonOrNull(r.from)
		if err != nil {
			return fmt.Errorf("activity from: %w", err)
		}
		to, err := jsonOrNull(r.to)
		if err != nil {
			return fmt.Errorf("activity to: %w", err)
		}
		name := ruleName
		if err := q.InsertIssueActivity(ctx, dbq.InsertIssueActivityParams{
			OrgID: orgID, IssueID: issueID, Source: ActSourceTriageRule, Kind: r.kind,
			FromValue: from, ToValue: to, RuleName: &name,
		}); err != nil {
			return fmt.Errorf("insert triage activity: %w", err)
		}
	}
	return nil
}

// --- the routes ------------------------------------------------------------

// GetTriageRules answers a team's rules (any member who sees the team; the
// route refuses agents). A hidden team is 404 (T20 #14).
func (s *Service) GetTriageRules(ctx context.Context, org *auth.Org, teamRef string) (TriageRules, error) {
	t, err := resolveTeam(ctx, s.q, org, teamRef)
	if err != nil {
		return TriageRules{}, notFound(err, "team")
	}
	return triageRulesOf(ctx, s.q, org.ID, t.ID, t.TriageRulesMode)
}

func triageRulesOf(ctx context.Context, q *dbq.Queries, orgID, teamID uuid.UUID, mode string) (TriageRules, error) {
	rules, err := loadTriageRules(ctx, q, orgID, teamID)
	if err != nil {
		return TriageRules{}, err
	}
	// Flag what no longer works: an assignee who cannot see the team now, an
	// archived add-label. Both are live checks, so the flag is never stale.
	for i := range rules {
		r := &rules[i]
		if !r.hasAction() {
			p := TriageProblemNoAct
			r.Problem = &p
			continue
		}
		if a := r.Set.AssigneeID; a != nil {
			if _, err := q.TriageUserSeesTeam(ctx, dbq.TriageUserSeesTeamParams{OrgID: orgID, UserID: *a, TeamID: teamID}); err != nil {
				if err != pgx.ErrNoRows {
					return TriageRules{}, fmt.Errorf("triage assignee access: %w", err)
				}
				p := TriageProblemNoAcces
				r.Problem = &p
				continue
			}
		}
		for _, pj := range []*uuid.UUID{r.Set.ProjectID, r.Match.ProjectID} {
			if pj == nil {
				continue
			}
			if _, err := q.TriageProjectOpenToTeam(ctx, dbq.TriageProjectOpenToTeamParams{OrgID: orgID, ID: *pj, TeamID: teamID}); err != nil {
				if err != pgx.ErrNoRows {
					return TriageRules{}, fmt.Errorf("triage project: %w", err)
				}
				p := TriageProblemProject
				r.Problem = &p
			}
		}
		if r.Problem != nil {
			continue
		}
		if len(r.Set.AddLabelIDs) > 0 {
			live, err := q.TriageLabelsLive(ctx, dbq.TriageLabelsLiveParams{OrgID: orgID, Ids: r.Set.AddLabelIDs, TeamID: teamID})
			if err != nil {
				return TriageRules{}, fmt.Errorf("triage labels: %w", err)
			}
			if len(live) != len(r.Set.AddLabelIDs) {
				p := TriageProblemLabel
				r.Problem = &p
			}
		}
	}
	return TriageRules{TeamID: teamID, Mode: mode, Rules: rules}, nil
}

// SetTriageRules replaces a team's rules (org admin; the route refuses
// agents). Every reference must be valid for the team: a label of the org or
// the team, a project of the org, an assignee who is an active member and sees
// the team (400 validation_failed otherwise, also for another org's row). A
// change emits team.updated with changes ["triageRules"] as the last write; the
// same list again changes nothing and emits nothing.
func (s *Service) SetTriageRules(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, in TriageRulesInput) (TriageRules, error) {
	if in.Rules == nil {
		return TriageRules{}, httpx.Invalid("rules is required; send an empty list to remove every rule")
	}
	if len(*in.Rules) > maxTriageRules {
		return TriageRules{}, httpx.Invalid("rules has at most %d entries", maxTriageRules)
	}
	var out TriageRules
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		t, err := resolveTeam(ctx, q, org, teamRef)
		if err != nil {
			return notFound(err, "team")
		}
		locked, err := q.LockTeam(ctx, dbq.LockTeamParams{OrgID: org.ID, ID: t.ID})
		if err != nil {
			return notFound(err, "team")
		}
		mode := locked.TriageRulesMode
		if in.Mode != nil {
			if *in.Mode != TriageRulesFirst && *in.Mode != TriageRulesAll {
				return httpx.Invalid("mode must be %q or %q", TriageRulesFirst, TriageRulesAll)
			}
			mode = *in.Mode
		}
		cur, err := loadTriageRules(ctx, q, org.ID, t.ID)
		if err != nil {
			return err
		}
		next, err := s.validateTriageRules(ctx, q, org, t.ID, *in.Rules, cur)
		if err != nil {
			return err
		}
		if sameTriageRules(cur, next) && mode == locked.TriageRulesMode {
			out, err = triageRulesOf(ctx, q, org.ID, t.ID, mode)
			return err
		}
		if mode != locked.TriageRulesMode {
			if err := q.SetTeamTriageRulesMode(ctx, dbq.SetTeamTriageRulesModeParams{OrgID: org.ID, ID: t.ID, TriageRulesMode: mode}); err != nil {
				return fmt.Errorf("set triage rules mode: %w", err)
			}
		}
		if err := q.DeleteTriageRules(ctx, dbq.DeleteTriageRulesParams{OrgID: org.ID, TeamID: t.ID}); err != nil {
			return fmt.Errorf("delete triage rules: %w", err)
		}
		for i, r := range next {
			prios := make([]int16, 0, len(r.Match.Priorities))
			for _, pr := range r.Match.Priorities {
				prios = append(prios, int16(pr))
			}
			var setPrio *int16
			if r.Set.Priority != nil {
				v := int16(*r.Set.Priority)
				setPrio = &v
			}
			id, err := q.InsertTriageRule(ctx, dbq.InsertTriageRuleParams{
				OrgID: org.ID, TeamID: t.ID, Position: int32(i), Name: r.Name, Enabled: r.Enabled,
				MatchPriorities: prios, MatchUnassigned: r.Match.Unassigned, MatchProjectID: r.Match.ProjectID,
				SetAssigneeID: r.Set.AssigneeID, SetProjectID: r.Set.ProjectID, SetPriority: setPrio,
			})
			if err != nil {
				return fmt.Errorf("insert triage rule: %w", err)
			}
			for kind, ids := range map[string][]uuid.UUID{"match": r.Match.LabelIDs, "add": r.Set.AddLabelIDs} {
				for _, l := range ids {
					if err := q.InsertTriageRuleLabel(ctx, dbq.InsertTriageRuleLabelParams{OrgID: org.ID, RuleID: id, LabelID: l, Kind: kind}); err != nil {
						return fmt.Errorf("insert triage rule label: %w", err)
					}
				}
			}
		}
		if out, err = triageRulesOf(ctx, q, org.ID, t.ID, mode); err != nil {
			return err
		}
		// Ids and a fixed word only; scoped to the team (T20 #54). LAST write.
		return emitAll(ctx, q, org.ID, events.ScopeTeams(t.ID), []events.Event{{
			Type: events.TeamUpdated, EntityType: "team", EntityID: t.ID, ActorID: &p.UserID,
			Payload: map[string]any{"id": t.ID, "key": t.Key, "changes": []string{"triageRules"}},
		}})
	})
	if err != nil {
		return TriageRules{}, err
	}
	return out, nil
}

func sortedUUIDs(in []uuid.UUID) []uuid.UUID {
	out := slices.Clone(in)
	slices.SortFunc(out, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return out
}

// validateTriageRules checks a PUT and returns the rules normalised: ids and
// priorities sorted, no duplicates, enabled defaulted.
func (s *Service) validateTriageRules(ctx context.Context, q *dbq.Queries, org *auth.Org, teamID uuid.UUID, in []TriageRuleInput, cur []TriageRule) ([]TriageRule, error) {
	out := make([]TriageRule, 0, len(in))
	for _, r := range in {
		name := strings.TrimSpace(r.Name)
		if n := utf8.RuneCountInString(name); n < 1 || n > maxTriageRuleName {
			return nil, httpx.Invalid("a rule name must be 1-%d characters", maxTriageRuleName)
		}
		if strings.IndexFunc(name, badNameRune) >= 0 {
			return nil, httpx.Invalid("a rule name must be plain text: no control, format or line-break characters")
		}
		rule := TriageRule{Name: name, Enabled: r.Enabled == nil || *r.Enabled,
			Match: TriageMatch{LabelIDs: []uuid.UUID{}, Priorities: []int{}, Unassigned: r.Match.Unassigned, ProjectID: r.Match.ProjectID},
			Set:   TriageSet{AssigneeID: r.Set.AssigneeID, ProjectID: r.Set.ProjectID, Priority: r.Set.Priority, AddLabelIDs: []uuid.UUID{}}}
		if len(r.Match.LabelIDs) > maxTriageRuleLabels || len(r.Set.AddLabelIDs) > maxTriageRuleLabels {
			return nil, httpx.Invalid("a rule takes at most %d labels in each list", maxTriageRuleLabels)
		}
		for _, p := range r.Match.Priorities {
			if p < 0 || p > 4 {
				return nil, httpx.Invalid("priorities must be 0 (none), 1 (urgent), 2 (high), 3 (medium) or 4 (low)")
			}
			if !slices.Contains(rule.Match.Priorities, p) {
				rule.Match.Priorities = append(rule.Match.Priorities, p)
			}
		}
		slices.Sort(rule.Match.Priorities)
		if r.Set.Priority != nil && (*r.Set.Priority < 0 || *r.Set.Priority > 4) {
			return nil, httpx.Invalid("set.priority must be 0 (none), 1 (urgent), 2 (high), 3 (medium) or 4 (low)")
		}
		for _, f := range []struct {
			src  []uuid.UUID
			dst  *[]uuid.UUID
			what string
		}{{r.Match.LabelIDs, &rule.Match.LabelIDs, "match.labelIds"}, {r.Set.AddLabelIDs, &rule.Set.AddLabelIDs, "set.addLabelIds"}} {
			ids := sortedUUIDs(f.src)
			ids = slices.Compact(ids)
			if len(ids) > 0 {
				refs := make([]string, len(ids))
				for i, id := range ids {
					refs[i] = id.String()
				}
				// resolveLabels: an unknown label, another org's or another
				// team's is 400 validation_failed.
				if _, err := resolveLabels(ctx, q, org.ID, teamID, refs); err != nil {
					return nil, httpx.Invalid("%s must be labels of this org or team", f.what)
				}
			}
			*f.dst = append(*f.dst, ids...)
		}
		for _, f := range []struct {
			id   *uuid.UUID
			what string
		}{{r.Match.ProjectID, "match.projectId"}, {r.Set.ProjectID, "set.projectId"}} {
			if f.id == nil {
				continue
			}
			// Open to the team, as for a normal create: a project linked only to
			// other teams is refused, so a rule never points at a hidden project.
			if _, err := q.TriageProjectOpenToTeam(ctx, dbq.TriageProjectOpenToTeamParams{OrgID: org.ID, ID: *f.id, TeamID: teamID}); err != nil {
				return nil, invalidRef(err, "%s must be a project of this org that is open to this team", f.what)
			}
		}
		if a := r.Set.AssigneeID; a != nil {
			if _, err := q.TriageUserSeesTeam(ctx, dbq.TriageUserSeesTeamParams{OrgID: org.ID, UserID: *a, TeamID: teamID}); err != nil {
				return nil, invalidRef(err, "set.assigneeId must be an active member of this org who sees the team")
			}
		}
		// A rule needs an action. A rule that lost its only action (the project it
		// set was deleted) is flagged `no_action` by the GET and may be sent back
		// unchanged, or the whole team could never save again.
		if !rule.hasAction() && !slices.ContainsFunc(cur, func(c TriageRule) bool { return sameTriageRule(c, rule) }) {
			return nil, httpx.Invalid("a rule needs at least one action (set.assigneeId, set.projectId, set.priority or set.addLabelIds)")
		}
		out = append(out, rule)
	}
	return out, nil
}

// badNameRune: a rule name is plain text. Control characters (newline too),
// format characters (zero width, bidi override) and line or paragraph
// separators are refused.
func badNameRune(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
}

// sameTriageRule compares two rules by content (ids and problem are ignored).
func sameTriageRule(x, y TriageRule) bool {
	return x.Name == y.Name && x.Enabled == y.Enabled && x.Match.Unassigned == y.Match.Unassigned &&
		eqPtr(x.Match.ProjectID, y.Match.ProjectID) && eqPtr(x.Set.AssigneeID, y.Set.AssigneeID) &&
		eqPtr(x.Set.ProjectID, y.Set.ProjectID) && eqPtr(x.Set.Priority, y.Set.Priority) &&
		slices.Equal(x.Match.Priorities, y.Match.Priorities) &&
		slices.Equal(sortedUUIDs(x.Match.LabelIDs), sortedUUIDs(y.Match.LabelIDs)) &&
		slices.Equal(sortedUUIDs(x.Set.AddLabelIDs), sortedUUIDs(y.Set.AddLabelIDs))
}

// sameTriageRules compares two lists by content (ids are ignored).
func sameTriageRules(a, b []TriageRule) bool {
	return slices.EqualFunc(a, b, sameTriageRule)
}

// PreviewTriageRules is the dry run: which rule the issue would meet if it
// entered triage now, and what that rule would change. It writes nothing and
// emits nothing. The issue must be a visible issue of the team (404 for a
// hidden or other-org one, 400 for an issue of another team).
func (s *Service) PreviewTriageRules(ctx context.Context, org *auth.Org, teamRef string, in TriagePreviewInput) (TriagePreview, error) {
	t, err := resolveTeam(ctx, s.q, org, teamRef)
	if err != nil {
		return TriagePreview{}, notFound(err, "team")
	}
	if strings.TrimSpace(in.Issue) == "" {
		return TriagePreview{}, httpx.Invalid("issue is required")
	}
	id, err := resolveIssueID(ctx, s.q, org, in.Issue)
	if err != nil {
		return TriagePreview{}, asInvalid(err, "unknown issue %q", in.Issue)
	}
	is, err := s.q.GetIssueForTriage(ctx, dbq.GetIssueForTriageParams{OrgID: org.ID, ID: id})
	if err != nil {
		return TriagePreview{}, notFound(err, "issue")
	}
	if is.TeamID != t.ID {
		return TriagePreview{}, httpx.Invalid("issue %q is not an issue of this team", in.Issue)
	}
	labels, err := s.q.ListIssueLabelIDs(ctx, dbq.ListIssueLabelIDsParams{OrgID: org.ID, IssueID: id})
	if err != nil {
		return TriagePreview{}, fmt.Errorf("issue labels: %w", err)
	}
	rules, err := loadTriageRules(ctx, s.q, org.ID, t.ID)
	if err != nil {
		return TriagePreview{}, err
	}
	plan, err := planTriage(ctx, s.q, org.ID, t.ID, rules, t.TriageRulesMode, triageFacts{
		labelIDs: labels, priority: is.Priority, assigneeID: is.AssigneeID, projectID: is.ProjectID, milestoneID: is.MilestoneID,
	})
	if err != nil {
		return TriagePreview{}, err
	}
	out := TriagePreview{Rules: []TriagePreviewRule{}, Changes: []string{}, Skipped: []TriageSkip{}}
	if plan == nil {
		return out, nil
	}
	out.Matched, out.RuleID, out.RuleName = true, &plan.rule.ID, &plan.rule.Name
	for _, part := range plan.parts {
		ch, sk := part.changes(), part.skipped
		if ch == nil {
			ch = []string{}
		}
		if sk == nil {
			sk = []TriageSkip{}
		}
		out.Rules = append(out.Rules, TriagePreviewRule{RuleID: part.rule.ID, RuleName: part.rule.Name, Changes: ch, Skipped: sk})
	}
	out.Changes = append(out.Changes, plan.changes()...)
	out.Skipped = append(out.Skipped, plan.skipped...)
	return out, nil
}
