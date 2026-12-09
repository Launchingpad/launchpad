package tracker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
)

// Workflow state admin (LAUN-408, docs/internal/decisions-T134-workflow-states.md): create, edit (name, colour,
// description, archive), reorder and delete a team's states. Admin scope; the team row and the team's state rows
// are locked, so the type minimum, the in-use counts and the order see a stable set.

// maxTeamStates bounds the active states of one team.
const maxTeamStates = 50

// WorkflowStateInput is the POST /teams/{team}/states body.
type WorkflowStateInput struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

// UpdateWorkflowStateInput is the PATCH /teams/{team}/states/{state} body. The type never changes.
type UpdateWorkflowStateInput struct {
	Name        httpx.Opt[string] `json:"name"`
	Color       httpx.Opt[string] `json:"color"`
	Description httpx.Opt[string] `json:"description"`
	Archived    httpx.Opt[bool]   `json:"archived"`
}

// ReorderWorkflowStatesInput is the PUT /teams/{team}/states/order body.
type ReorderWorkflowStatesInput struct {
	IDs []uuid.UUID `json:"ids"`
}

func toWorkflowState(r dbq.WorkflowState) WorkflowState {
	return WorkflowState{ID: r.ID, Name: r.Name, Type: r.Type, Color: r.Color, Description: r.Description,
		Position: r.Position, TeamID: r.TeamID, ArchivedAt: r.ArchivedAt}
}

func validateStateName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if l := utf8.RuneCountInString(n); l < 1 || l > 100 {
		return "", httpx.Invalid("name must be 1-100 characters")
	}
	return n, nil
}

// noCommaInStateName: GET /issues?state= and the MCP state filter split on commas (as project statuses refuse
// them). Checked on create and when a rename CHANGES the name: an imported name that has a comma stays as it is.
func noCommaInStateName(n string) error {
	if strings.Contains(n, ",") {
		return httpx.Invalid("name cannot contain a comma")
	}
	return nil
}

func validateStateDescription(d string) (string, error) {
	d = strings.TrimSpace(d)
	if utf8.RuneCountInString(d) > 500 {
		return "", httpx.Invalid("description must be at most 500 characters")
	}
	return d, nil
}

// stateNameFree is a 409 when another state of the team (archived too: the key is unique per team) has the name.
func stateNameFree(states []dbq.WorkflowState, name string, self uuid.UUID) error {
	for _, st := range states {
		if st.ID != self && strings.EqualFold(st.Name, name) {
			return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "a state named %q exists in this team", st.Name)
		}
	}
	return nil
}

// lockTeamStates resolves the team and takes the team row and its state rows, in that order.
func (s *Service) lockTeamStates(ctx context.Context, tx pgx.Tx, q *dbq.Queries, org *auth.Org, teamRef string) (dbq.Team, []dbq.WorkflowState, error) {
	t, err := resolveTeam(ctx, q, org, teamRef)
	if err != nil {
		return t, nil, notFound(err, "team")
	}
	// The rank lock first, like every issue writer (an issue write holds it, then a key share on its state; a
	// cascade can take a second state): rank, then team row, then state rows.
	if err := rankLock(ctx, tx, t.ID); err != nil {
		return t, nil, err
	}
	if t, err = q.LockTeam(ctx, dbq.LockTeamParams{OrgID: org.ID, ID: t.ID}); err != nil {
		return t, nil, notFound(err, "team")
	}
	if _, err := q.LockTeamStates(ctx, dbq.LockTeamStatesParams{OrgID: org.ID, TeamID: t.ID}); err != nil {
		return t, nil, fmt.Errorf("lock team states: %w", err)
	}
	states, err := q.ListTeamStatesWithArchived(ctx, dbq.ListTeamStatesWithArchivedParams{OrgID: org.ID, TeamID: t.ID})
	if err != nil {
		return t, nil, fmt.Errorf("list states: %w", err)
	}
	return t, states, nil
}

func emitStatesChanged(ctx context.Context, q *dbq.Queries, org *auth.Org, p *auth.Principal, t dbq.Team) error {
	// Ids and a fixed word only; scoped to the team (T20 #54).
	return emitAll(ctx, q, org.ID, events.ScopeTeams(t.ID), []events.Event{{
		Type: events.TeamUpdated, EntityType: "team", EntityID: t.ID, ActorID: &p.UserID,
		Payload: map[string]any{"id": t.ID, "key": t.Key, "changes": []string{"workflowStates"}},
	}})
}

func activeCount(states []dbq.WorkflowState) int {
	n := 0
	for _, st := range states {
		if st.ArchivedAt == nil {
			n++
		}
	}
	return n
}

// stateInUse is a 409 state_in_use.
func stateInUse(format string, a ...any) error {
	return httpx.Errorf(http.StatusConflict, httpx.CodeStateInUse, format, a...)
}

// CreateWorkflowState adds a state at the end of its type group.
func (s *Service) CreateWorkflowState(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, in WorkflowStateInput) (WorkflowState, error) {
	if !validStateTypes[in.Type] {
		return WorkflowState{}, httpx.Invalid("type must be one of triage, backlog, unstarted, started, completed, canceled")
	}
	name, err := validateStateName(in.Name)
	if err == nil {
		err = noCommaInStateName(name)
	}
	if err != nil {
		return WorkflowState{}, err
	}
	color := in.Color
	if color == "" {
		color = "#95a2b3"
	}
	if !colorRe.MatchString(color) {
		return WorkflowState{}, httpx.Invalid("color must be a #rrggbb hex value")
	}
	desc, err := validateStateDescription(in.Description)
	if err != nil {
		return WorkflowState{}, err
	}
	var out dbq.WorkflowState
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		t, states, err := s.lockTeamStates(ctx, tx, q, org, teamRef)
		if err != nil {
			return err
		}
		if activeCount(states) >= maxTeamStates {
			return httpx.Invalid("at most %d states per team", maxTeamStates)
		}
		if err := stateNameFree(states, name, uuid.Nil); err != nil {
			return err
		}
		if out, err = q.InsertTeamState(ctx, dbq.InsertTeamStateParams{OrgID: org.ID, TeamID: t.ID, Name: name, Type: in.Type,
			Color: strings.ToLower(color), Description: desc, Position: positionAtEndOfType(states, in.Type)}); err != nil {
			return fmt.Errorf("insert state: %w", err)
		}
		return emitStatesChanged(ctx, q, org, p, t)
	})
	if err != nil {
		return WorkflowState{}, err
	}
	return toWorkflowState(out), nil
}

// positionAtEndOfType is a position after the last active state of the type (or an earlier type) and before the
// first state of a later type, so the board keeps its type groups.
func positionAtEndOfType(states []dbq.WorkflowState, typ string) float64 {
	rank := stateTypeRank[typ]
	var lower, upper *float64
	for _, st := range states {
		if st.ArchivedAt != nil {
			continue
		}
		pos := st.Position
		if stateTypeRank[st.Type] <= rank {
			if lower == nil || pos > *lower {
				lower = &pos
			}
		} else if upper == nil || pos < *upper {
			upper = &pos
		}
	}
	switch {
	case lower != nil && upper != nil:
		return (*lower + *upper) / 2
	case lower != nil:
		return *lower + 1
	case upper != nil:
		return *upper - 1
	}
	return 0
}

// UpdateWorkflowState renames, recolours, describes, archives or restores a state. A PATCH that changes nothing
// writes nothing.
func (s *Service) UpdateWorkflowState(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, id uuid.UUID, in UpdateWorkflowStateInput) (WorkflowState, error) {
	var out dbq.WorkflowState
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		t, states, err := s.lockTeamStates(ctx, tx, q, org, teamRef)
		if err != nil {
			return err
		}
		idx := slices.IndexFunc(states, func(st dbq.WorkflowState) bool { return st.ID == id })
		if idx < 0 {
			return httpx.NotFound("state")
		}
		cur := states[idx]
		out = cur
		name, color, desc, archivedAt, position := cur.Name, cur.Color, cur.Description, cur.ArchivedAt, cur.Position
		changed := false
		if in.Name.Set {
			if in.Name.Null {
				return httpx.Invalid("name cannot be null")
			}
			n, err := validateStateName(in.Name.V)
			if err != nil {
				return err
			}
			if n != cur.Name {
				if err := noCommaInStateName(n); err != nil {
					return err
				}
				if err := stateNameFree(states, n, id); err != nil {
					return err
				}
				name, changed = n, true
			}
		}
		if in.Color.Set {
			if in.Color.Null || !colorRe.MatchString(in.Color.V) {
				return httpx.Invalid("color must be a #rrggbb hex value")
			}
			if c := strings.ToLower(in.Color.V); c != cur.Color {
				color, changed = c, true
			}
		}
		if in.Description.Set {
			if in.Description.Null {
				return httpx.Invalid("description cannot be null")
			}
			d, err := validateStateDescription(in.Description.V)
			if err != nil {
				return err
			}
			if d != cur.Description {
				desc, changed = d, true
			}
		}
		if in.Archived.Set {
			if in.Archived.Null {
				return httpx.Invalid("archived cannot be null")
			}
			switch {
			case in.Archived.V && cur.ArchivedAt == nil:
				if err := s.checkStateRemovable(ctx, q, org, t, states, cur, true); err != nil {
					return err
				}
				now := s.now()
				archivedAt, changed = &now, true
			case !in.Archived.V && cur.ArchivedAt != nil:
				if activeCount(states) >= maxTeamStates {
					return httpx.Invalid("at most %d states per team", maxTeamStates)
				}
				// The old position is stale (a reorder skips archived rows): go to the end of the type group.
				archivedAt, position, changed = nil, positionAtEndOfType(states, cur.Type), true
			}
		}
		if !changed {
			return nil
		}
		if out, err = q.UpdateTeamState(ctx, dbq.UpdateTeamStateParams{OrgID: org.ID, TeamID: t.ID, ID: id, Name: name,
			Color: color, Description: desc, ArchivedAt: archivedAt, Position: position}); err != nil {
			return fmt.Errorf("update state: %w", err)
		}
		return emitStatesChanged(ctx, q, org, p, t)
	})
	if err != nil {
		return WorkflowState{}, err
	}
	return toWorkflowState(out), nil
}

// checkStateRemovable is the rules shared by archive and delete (the caller holds the team and state locks): the
// team's default state stays, an archive keeps the built-in git anchors, every type but Triage keeps an active state
// (Triage too while the team's Triage is on), and no issue is left in the state.
func (s *Service) checkStateRemovable(ctx context.Context, q *dbq.Queries, org *auth.Org, t dbq.Team, states []dbq.WorkflowState, cur dbq.WorkflowState, archive bool) error {
	verb := "deleted"
	if archive {
		verb = "archived"
	}
	if t.DefaultStateID != nil && *t.DefaultStateID == cur.ID {
		return stateInUse("%q is the default state of team %s; choose another default state first", cur.Name, t.Key)
	}
	if archive && ((t.ReviewStateID != nil && *t.ReviewStateID == cur.ID) || (t.TestingStateID != nil && *t.TestingStateID == cur.ID)) {
		return stateInUse("%q is a built-in git move target of team %s and cannot be archived", cur.Name, t.Key)
	}
	if cur.ArchivedAt == nil && (cur.Type != "triage" || t.TriageEnabled) {
		others := 0
		for _, st := range states {
			if st.ID != cur.ID && st.Type == cur.Type && st.ArchivedAt == nil {
				others++
			}
		}
		if others == 0 {
			return httpx.Errorf(http.StatusConflict, httpx.CodeStateLastOfType,
				"%q is the only active %s state; every team keeps at least one state of that type", cur.Name, cur.Type)
		}
	}
	n, err := q.CountIssuesInState(ctx, dbq.CountIssuesInStateParams{OrgID: org.ID, TeamID: t.ID, StateID: cur.ID})
	if err != nil {
		return fmt.Errorf("count issues in state: %w", err)
	}
	if n > 0 {
		return stateInUse("%d issue(s) are in the state %q; move them to another state first", n, cur.Name)
	}
	if archive {
		return nil
	}
	if n, err = q.CountStateChangesOfState(ctx, dbq.CountStateChangesOfStateParams{OrgID: org.ID, FromStateID: &cur.ID}); err != nil {
		return fmt.Errorf("count state changes: %w", err)
	} else if n > 0 {
		return stateInUse("the state %q is in the history of issues and cannot be %s; archive it instead", cur.Name, verb)
	}
	if n, err = q.CountReleaseStagesOfState(ctx, dbq.CountReleaseStagesOfStateParams{OrgID: org.ID, TeamID: t.ID, TargetStateID: &cur.ID}); err != nil {
		return fmt.Errorf("count release stages: %w", err)
	} else if n > 0 {
		return stateInUse("a release stage targets the state %q; change the pipeline first", cur.Name)
	}
	if n, err = countGitRules(ctx, q, org.ID, t.ID, cur.ID); err != nil {
		return err
	} else if n > 0 {
		return stateInUse("a git workflow rule uses the state %q; change the rules first", cur.Name)
	}
	return nil
}

func countGitRules(ctx context.Context, q *dbq.Queries, orgID, teamID, stateID uuid.UUID) (int64, error) {
	n, err := q.CountGitRulesOfState(ctx, dbq.CountGitRulesOfStateParams{OrgID: orgID, TeamID: teamID, StateID: &stateID})
	if err != nil {
		return 0, fmt.Errorf("count git rules: %w", err)
	}
	return n, nil
}

// DeleteWorkflowState removes a state nothing uses (see checkStateRemovable). A state that held issues once is in
// their history: it is archived, not deleted.
func (s *Service) DeleteWorkflowState(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, id uuid.UUID) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		t, states, err := s.lockTeamStates(ctx, tx, q, org, teamRef)
		if err != nil {
			return err
		}
		idx := slices.IndexFunc(states, func(st dbq.WorkflowState) bool { return st.ID == id })
		if idx < 0 {
			return httpx.NotFound("state")
		}
		cur := states[idx]
		if err := s.checkStateRemovable(ctx, q, org, t, states, cur, false); err != nil {
			return err
		}
		if err := q.DeleteTeamState(ctx, dbq.DeleteTeamStateParams{OrgID: org.ID, TeamID: t.ID, ID: id}); err != nil {
			// Defence in depth: the counts hold under the locks, but the keys are the last word.
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == database.CodeForeignKeyViolation {
				return stateInUse("the state %q is still referenced; archive it instead", cur.Name)
			}
			return fmt.Errorf("delete state: %w", err)
		}
		return emitStatesChanged(ctx, q, org, p, t)
	})
}

// ReorderWorkflowStates sets the order of the team's active states. The ids must be exactly the active set once
// (400 otherwise) and keep the type groups in board order (triage, backlog, unstarted, started, completed, canceled).
func (s *Service) ReorderWorkflowStates(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, in ReorderWorkflowStatesInput) ([]WorkflowState, error) {
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		t, states, err := s.lockTeamStates(ctx, tx, q, org, teamRef)
		if err != nil {
			return err
		}
		active := map[uuid.UUID]dbq.WorkflowState{}
		for _, st := range states {
			if st.ArchivedAt == nil {
				active[st.ID] = st
			}
		}
		seen := map[uuid.UUID]bool{}
		lastRank := -1
		for _, id := range in.IDs {
			st, ok := active[id]
			if !ok || seen[id] {
				return httpx.Invalid("ids must list each active state of this team exactly once")
			}
			seen[id] = true
			if r := stateTypeRank[st.Type]; r < lastRank {
				return httpx.Invalid("states must stay grouped by type: triage, backlog, unstarted, started, completed, canceled")
			} else {
				lastRank = r
			}
		}
		if len(in.IDs) != len(active) {
			return httpx.Invalid("ids must list each active state of this team exactly once")
		}
		moved := false
		for i, id := range in.IDs {
			if active[id].Position != float64(i) {
				moved = true
				if err := q.SetTeamStatePosition(ctx, dbq.SetTeamStatePositionParams{OrgID: org.ID, TeamID: t.ID, ID: id, Position: float64(i)}); err != nil {
					return fmt.Errorf("set state position: %w", err)
				}
			}
		}
		if !moved {
			return nil
		}
		return emitStatesChanged(ctx, q, org, p, t)
	})
	if err != nil {
		return nil, err
	}
	return s.ListStates(ctx, org, teamRef, false)
}

// holdActiveState is called in the writing transaction right before an issue write sets state_id (create, a state
// change, a team move, git and webhook moves, the automation jobs). It holds the state row FOR KEY SHARE until
// commit, so a state archive or delete (which locks the row FOR UPDATE) waits for the write, and a write that
// started after an archive sees it: 400, never an issue in an archived state.
func holdActiveState(ctx context.Context, q *dbq.Queries, orgID, stateID uuid.UUID) error {
	st, err := q.ShareLockWorkflowState(ctx, dbq.ShareLockWorkflowStateParams{OrgID: orgID, ID: stateID})
	if err != nil {
		return invalidRef(err, "the state no longer exists")
	}
	if st.ArchivedAt != nil {
		return httpx.Invalid("state %q is archived", st.Name)
	}
	return nil
}
