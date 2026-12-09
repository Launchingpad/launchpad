package tracker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
)

// Triage settings (LAUN-283, docs/internal/decisions-T106-triage-settings.md,
// an addendum to decisions-T19-triage.md): a per-team switch, a required
// priority before an issue leaves Triage, and a list of people on duty with an
// optional rotation. A team with no setting behaves as before: Triage on, no
// required priority, nobody on duty.

// Triage modes and rotations (stored words; the CHECKs hold the same sets).
const (
	TriageModeNone   = "none"
	TriageModeNotify = "notify"
	TriageModeAssign = "assign"

	TriageRotationNone = "none"
	TriageRotationDay  = "day"
	TriageRotationWeek = "week"
)

// maxTriageDuty caps the people on duty of one team.
const maxTriageDuty = 50

// TriageSettings is the GET and PUT /teams/{team}/triage answer.
type TriageSettings struct {
	TeamID          uuid.UUID `json:"teamId"`
	Enabled         bool      `json:"enabled"`
	RequirePriority bool      `json:"requirePriority"`
	// Mode: none, notify (the people on duty get a new_issue notification) or
	// assign (the person on duty becomes the assignee).
	Mode string `json:"mode"`
	// Rotation: none (all listed people are on duty; assign picks the first),
	// day or week (one person at a time, by UTC day or ISO week).
	Rotation string `json:"rotation"`
	// Duty is the list in rotation order. A person who is no longer active or no
	// longer sees the team stays in the list, flagged not eligible; the rotation
	// skips them.
	Duty []TriageDutyEntry `json:"duty"`
	// OnDuty is who is on duty now: the members of Duty who are still active and
	// still see the team, picked by the rotation at the server clock.
	OnDuty []uuid.UUID `json:"onDuty"`
}

// TriageDutyEntry is one person in the duty list.
type TriageDutyEntry struct {
	UserID   uuid.UUID `json:"userId"`
	Eligible bool      `json:"eligible"`
}

// TriageSettingsInput is the PUT body. An absent field keeps its value (so an
// on-call tool may send only duty). A JSON null reads as absent.
type TriageSettingsInput struct {
	Enabled         *bool        `json:"enabled"`
	RequirePriority *bool        `json:"requirePriority"`
	Mode            *string      `json:"mode"`
	Rotation        *string      `json:"rotation"`
	Duty            *[]uuid.UUID `json:"duty"`
}

// pickOnDuty is the rotation: eligible is the duty list (in order) of people
// who may be on duty now. none: all of them. day: one per UTC day. week: one
// per ISO week (Monday 00:00 UTC). A pure function of the clock.
func pickOnDuty(eligible []uuid.UUID, rotation string, now time.Time) []uuid.UUID {
	n := len(eligible)
	if n == 0 {
		return []uuid.UUID{}
	}
	days := now.UTC().Unix() / 86400
	if now.UTC().Unix() < 0 && now.UTC().Unix()%86400 != 0 {
		days--
	}
	switch rotation {
	case TriageRotationDay:
		return []uuid.UUID{eligible[int(((days%int64(n))+int64(n))%int64(n))]}
	case TriageRotationWeek:
		// 1970-01-01 was a Thursday: (days+3)/7 turns over on Monday.
		w := (days + 3) / 7
		return []uuid.UUID{eligible[int(((w%int64(n))+int64(n))%int64(n))]}
	}
	return slices.Clone(eligible)
}

// triageDutyOf reads the duty list of a team and keeps the members who may be
// on duty now (active, see the team), in list order.
func triageDutyOf(ctx context.Context, q *dbq.Queries, orgID, teamID uuid.UUID) (all, eligible []uuid.UUID, err error) {
	all, err = q.ListTriageSettingsDuty(ctx, dbq.ListTriageSettingsDutyParams{OrgID: orgID, TeamID: teamID})
	if err != nil {
		return nil, nil, fmt.Errorf("list triage duty: %w", err)
	}
	if all == nil {
		all = []uuid.UUID{}
	}
	eligible = []uuid.UUID{}
	if len(all) == 0 {
		return all, eligible, nil
	}
	ok, err := q.FilterTriageSettingsDutyUsers(ctx, dbq.FilterTriageSettingsDutyUsersParams{OrgID: orgID, UserIds: all, TeamID: teamID})
	if err != nil {
		return nil, nil, fmt.Errorf("filter triage duty: %w", err)
	}
	for _, id := range all {
		if slices.Contains(ok, id) {
			eligible = append(eligible, id)
		}
	}
	return all, eligible, nil
}

// triageOnDuty is who a new Triage issue of the team is for right now: nobody
// when Triage is off or the mode is none. The caller runs it inside the
// issue's transaction (the issue's team row is the one read).
func (s *Service) triageOnDuty(ctx context.Context, q *dbq.Queries, team dbq.Team) ([]uuid.UUID, error) {
	if !team.TriageEnabled || team.TriageMode == TriageModeNone {
		return []uuid.UUID{}, nil
	}
	_, eligible, err := triageDutyOf(ctx, q, team.OrgID, team.ID)
	if err != nil {
		return nil, err
	}
	return pickOnDuty(eligible, team.TriageRotation, s.now()), nil
}

// triageSettingsOf builds the answer for a team row.
func (s *Service) triageSettingsOf(ctx context.Context, q *dbq.Queries, t dbq.Team) (TriageSettings, error) {
	all, eligible, err := triageDutyOf(ctx, q, t.OrgID, t.ID)
	if err != nil {
		return TriageSettings{}, err
	}
	duty := make([]TriageDutyEntry, 0, len(all))
	for _, id := range all {
		duty = append(duty, TriageDutyEntry{UserID: id, Eligible: slices.Contains(eligible, id)})
	}
	return TriageSettings{
		TeamID: t.ID, Enabled: t.TriageEnabled, RequirePriority: t.TriageRequirePriority,
		Mode: t.TriageMode, Rotation: t.TriageRotation, Duty: duty,
		OnDuty: pickOnDuty(eligible, t.TriageRotation, s.now()),
	}, nil
}

// GetTriageSettings answers a team's Triage settings (any token that sees the team; a
// hidden team is 404, T20 #14).
func (s *Service) GetTriageSettings(ctx context.Context, org *auth.Org, teamRef string) (TriageSettings, error) {
	t, err := resolveTeam(ctx, s.q, org, teamRef)
	if err != nil {
		return TriageSettings{}, notFound(err, "team")
	}
	return s.triageSettingsOf(ctx, s.q, t)
}

// SetTriageSettings changes a team's Triage settings (org admin scope). An agent
// token never carries admin scope (T10 #3), so agents read only; an on-call tool
// uses a human admin's token. A change emits team.updated with
// changes naming the fields as the last write; a PUT that changes nothing emits
// nothing.
func (s *Service) SetTriageSettings(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, in TriageSettingsInput) (TriageSettings, error) {
	if in.Mode != nil && !slices.Contains([]string{TriageModeNone, TriageModeNotify, TriageModeAssign}, *in.Mode) {
		return TriageSettings{}, httpx.Invalid("mode must be none, notify or assign")
	}
	if in.Rotation != nil && !slices.Contains([]string{TriageRotationNone, TriageRotationDay, TriageRotationWeek}, *in.Rotation) {
		return TriageSettings{}, httpx.Invalid("rotation must be none, day or week")
	}
	if in.Duty != nil {
		if len(*in.Duty) > maxTriageDuty {
			return TriageSettings{}, httpx.Invalid("duty has at most %d people", maxTriageDuty)
		}
		seen := map[uuid.UUID]bool{}
		for _, id := range *in.Duty {
			if seen[id] {
				return TriageSettings{}, httpx.Invalid("duty lists a person twice")
			}
			seen[id] = true
		}
	}
	var out TriageSettings
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		t, err := resolveTeam(ctx, q, org, teamRef)
		if err != nil {
			return notFound(err, "team")
		}
		// The team row lock serialises two PUTs of one team.
		// The row it returns is read under the lock.
		if t, err = q.LockTeam(ctx, dbq.LockTeamParams{OrgID: org.ID, ID: t.ID}); err != nil {
			return notFound(err, "team")
		}
		next := t
		var changes []string
		if in.Enabled != nil && *in.Enabled != t.TriageEnabled {
			next.TriageEnabled = *in.Enabled
			changes = append(changes, "enabled")
		}
		if in.RequirePriority != nil && *in.RequirePriority != t.TriageRequirePriority {
			next.TriageRequirePriority = *in.RequirePriority
			changes = append(changes, "requirePriority")
		}
		if in.Mode != nil && *in.Mode != t.TriageMode {
			next.TriageMode = *in.Mode
			changes = append(changes, "mode")
		}
		if in.Rotation != nil && *in.Rotation != t.TriageRotation {
			next.TriageRotation = *in.Rotation
			changes = append(changes, "rotation")
		}
		if next.TriageEnabled && !t.TriageEnabled {
			// LAUN-408: the state admin API can archive or delete every Triage state while Triage is off.
			if _, err := q.FirstStateOfType(ctx, dbq.FirstStateOfTypeParams{OrgID: org.ID, TeamID: t.ID, Type: "triage"}); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return httpx.Invalid("team %s has no active Triage state: add one before you turn Triage on", t.Key)
				}
				return fmt.Errorf("first triage state: %w", err)
			}
		}
		if !next.TriageEnabled && t.TriageEnabled && t.DefaultStateID != nil {
			// New issues start in the default state: a default that is a Triage
			// state would refuse every create.
			def, err := q.GetStateByIDSystem(ctx, dbq.GetStateByIDSystemParams{OrgID: org.ID, ID: *t.DefaultStateID})
			if err == nil && def.Type == "triage" {
				return httpx.Invalid("the default state of team %s is a Triage state: change it before you turn Triage off", t.Key)
			}
		}
		curDuty, err := q.ListTriageSettingsDuty(ctx, dbq.ListTriageSettingsDutyParams{OrgID: org.ID, TeamID: t.ID})
		if err != nil {
			return fmt.Errorf("list triage duty: %w", err)
		}
		if in.Duty != nil {
			// Only NEW ids are checked: a person already in the list who is no
			// longer eligible (deactivated, access removed) must not make every
			// later PUT fail; they stay, flagged, until an admin removes them.
			var fresh []uuid.UUID
			for _, id := range *in.Duty {
				if !slices.Contains(curDuty, id) {
					fresh = append(fresh, id)
				}
			}
			if len(fresh) > 0 {
				ok, err := q.FilterTriageSettingsDutyUsers(ctx, dbq.FilterTriageSettingsDutyUsersParams{OrgID: org.ID, UserIds: fresh, TeamID: t.ID})
				if err != nil {
					return fmt.Errorf("filter triage duty: %w", err)
				}
				for _, id := range fresh {
					if !slices.Contains(ok, id) {
						return httpx.Invalid("duty names a user who is not an active member of this org who sees team %s", t.Key)
					}
				}
			}
			if !slices.Equal(curDuty, *in.Duty) && !(len(curDuty) == 0 && len(*in.Duty) == 0) {
				if err := q.DeleteTriageSettingsDuty(ctx, dbq.DeleteTriageSettingsDutyParams{OrgID: org.ID, TeamID: t.ID}); err != nil {
					return fmt.Errorf("delete triage duty: %w", err)
				}
				for i, id := range *in.Duty {
					if err := q.InsertTriageSettingsDuty(ctx, dbq.InsertTriageSettingsDutyParams{OrgID: org.ID, TeamID: t.ID, UserID: id, Position: int32(i)}); err != nil {
						// The member left between the check and the insert: a body
						// reference to a missing row is 400, never 500.
						if database.IsPgCode(err, database.CodeForeignKeyViolation) {
							return httpx.Invalid("duty names a user who is no longer a member of this org")
						}
						return fmt.Errorf("insert triage duty: %w", err)
					}
				}
				changes = append(changes, "duty")
			}
		}
		if len(changes) == 0 {
			out, err = s.triageSettingsOf(ctx, q, t)
			return err
		}
		if err := q.UpdateTeamTriageSettings(ctx, dbq.UpdateTeamTriageSettingsParams{
			OrgID: org.ID, ID: t.ID, TriageEnabled: next.TriageEnabled, TriageRequirePriority: next.TriageRequirePriority,
			TriageMode: next.TriageMode, TriageRotation: next.TriageRotation}); err != nil {
			return fmt.Errorf("update team triage: %w", err)
		}
		if out, err = s.triageSettingsOf(ctx, q, next); err != nil {
			return err
		}
		// Ids and fixed words only; scoped to the team (T20 #54).
		return emitAll(ctx, q, org.ID, events.ScopeTeams(t.ID), []events.Event{{
			Type: events.TeamUpdated, EntityType: "team", EntityID: t.ID, ActorID: &p.UserID,
			Payload: map[string]any{"id": t.ID, "key": t.Key, "changes": changes},
		}})
	})
	if err != nil {
		return TriageSettings{}, err
	}
	return out, nil
}

// triageGateTypes are the destination state types the required priority guards:
// an issue that is accepted into the work. A move to a completed or canceled
// state (decline, duplicate, cancel) is never gated (decisions-T106 #3).
var triageGateTypes = []string{"backlog", "unstarted", "started"}

// checkTriagePriorityGate refuses the accept of an issue with no priority when
// the team requires one. It runs LAST in the triage entry order (after the
// rules of LAUN-282 and the duty fill), on the priority the issue will have.
func checkTriagePriorityGate(team dbq.Team, from, to *dbq.WorkflowState, priority int16) error {
	if from == nil || to == nil || from.Type != "triage" || !slices.Contains(triageGateTypes, to.Type) {
		return nil
	}
	if team.TriageEnabled && team.TriageRequirePriority && priority == 0 {
		return httpx.Invalid("set a priority before the issue leaves Triage (team %s requires it)", team.Key)
	}
	return nil
}
