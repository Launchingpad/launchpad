package tracker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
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
	"devops/internal/events"
	"devops/internal/httpx"
)

// Releases (LAUN-308, docs/internal/decisions-T119-releases.md). A team has one
// release pipeline: its ordered stages. A release is one version of a team, in
// one stage, with linked issues of the same team. A stage may name a state of
// the team: when a release enters the stage, its issues move to that state,
// forward only. CI creates and fills a release with an ordinary API token.

// Limits.
const (
	maxReleaseStages     = 20
	maxStageNameRunes    = 60
	maxReleaseNameRunes  = 100
	maxReleaseVersionLen = 64
	maxReleaseListLimit  = 200
	defaultReleaseList   = 50
	maxLinkRefs          = 100
	maxSyncCommits       = 1000
	maxSyncCommitRunes   = 20000
	maxSyncIssues        = 500
)

// ReleaseStageArchived flags a stage whose target state is archived: the stage
// moves nothing until an admin picks another state.
const ReleaseStageArchived = "state_archived"

// ReleaseStage is one stage of a team's pipeline.
type ReleaseStage struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// TargetStateID is the state the issues of a release move to when it
	// enters the stage; null means no move.
	TargetStateID *uuid.UUID `json:"targetStateId"`
	// Problem is null, or state_archived.
	Problem *string `json:"problem"`
}

// ReleasePipeline is the GET and PUT answer: the stages in order.
type ReleasePipeline struct {
	TeamID uuid.UUID      `json:"teamId"`
	Stages []ReleaseStage `json:"stages"`
}

// ReleaseStageInput is one stage in a PUT. A stage with an id keeps its row
// (and its releases); one without is new.
type ReleaseStageInput struct {
	ID            *uuid.UUID           `json:"id"`
	Name          string               `json:"name"`
	TargetStateID httpx.Opt[uuid.UUID] `json:"targetStateId"`
}

// ReleasePipelineInput is the PUT body: the whole ordered list.
type ReleasePipelineInput struct {
	Stages *[]ReleaseStageInput `json:"stages"`
}

// Release is a release without its issues.
type Release struct {
	ID         uuid.UUID  `json:"id"`
	TeamID     uuid.UUID  `json:"teamId"`
	StageID    uuid.UUID  `json:"stageId"`
	Name       string     `json:"name"`
	Version    string     `json:"version"`
	CreatedBy  *uuid.UUID `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
	IssueCount int64      `json:"issueCount"`
}

// ReleaseIssue is one linked issue.
type ReleaseIssue struct {
	ID         uuid.UUID `json:"id"`
	Identifier string    `json:"identifier"`
	Title      string    `json:"title"`
	StateID    uuid.UUID `json:"stateId"`
	StateName  string    `json:"stateName"`
	StateType  string    `json:"stateType"`
	Archived   bool      `json:"archived"`
}

// ReleaseDetail is a release with its issues and its notes.
type ReleaseDetail struct {
	Release
	Issues []ReleaseIssue `json:"issues"`
	// Notes is markdown made from the linked issues on each read; it is not
	// stored.
	Notes string `json:"notes"`
}

// CreateReleaseInput is the POST body. StageID defaults to the first stage.
type CreateReleaseInput struct {
	Name    string     `json:"name"`
	Version string     `json:"version"`
	StageID *uuid.UUID `json:"stageId"`
}

// UpdateReleaseInput is the PATCH body; an absent field stays as it is.
type UpdateReleaseInput struct {
	Name    *string    `json:"name"`
	Version *string    `json:"version"`
	StageID *uuid.UUID `json:"stageId"`
}

// ReleaseIssuesInput is the body that links issues by identifier.
type ReleaseIssuesInput struct {
	Issues []string `json:"issues"`
}

// SyncReleaseInput is the CI body: the release is found by Version (created
// when it is new), and the issues named in Commits (text) or Issues
// (identifiers) are linked.
type SyncReleaseInput struct {
	Version string     `json:"version"`
	Name    *string    `json:"name"`
	StageID *uuid.UUID `json:"stageId"`
	// Commits are commit messages; every identifier of the team in them links.
	Commits []string `json:"commits"`
	// Issues are identifiers of the team.
	Issues []string `json:"issues"`
}

// SyncReleaseResult is the CI answer. Unmatched counts the identifiers that
// name no issue of the team; nothing else about them is told.
type SyncReleaseResult struct {
	Release       Release `json:"release"`
	Created       bool    `json:"created"`
	Linked        int     `json:"linked"`
	AlreadyLinked int     `json:"alreadyLinked"`
	Unmatched     int     `json:"unmatched"`
}

// --- the pipeline -----------------------------------------------------------

// GetReleasePipeline answers a team's stages (any caller who sees the team).
func (s *Service) GetReleasePipeline(ctx context.Context, org *auth.Org, teamRef string) (ReleasePipeline, error) {
	t, err := resolveTeam(ctx, s.q, org, teamRef)
	if err != nil {
		return ReleasePipeline{}, notFound(err, "team")
	}
	return releasePipelineOf(ctx, s.q, org.ID, t.ID)
}

func releasePipelineOf(ctx context.Context, q *dbq.Queries, orgID, teamID uuid.UUID) (ReleasePipeline, error) {
	stages, err := q.ListReleaseStages(ctx, dbq.ListReleaseStagesParams{OrgID: orgID, TeamID: teamID})
	if err != nil {
		return ReleasePipeline{}, fmt.Errorf("list release stages: %w", err)
	}
	states, err := q.ListTeamStatesWithArchived(ctx, dbq.ListTeamStatesWithArchivedParams{OrgID: orgID, TeamID: teamID})
	if err != nil {
		return ReleasePipeline{}, fmt.Errorf("list states: %w", err)
	}
	archived := map[uuid.UUID]bool{}
	for _, st := range states {
		if st.ArchivedAt != nil {
			archived[st.ID] = true
		}
	}
	out := ReleasePipeline{TeamID: teamID, Stages: make([]ReleaseStage, 0, len(stages))}
	for _, st := range stages {
		rs := ReleaseStage{ID: st.ID, Name: st.Name, TargetStateID: st.TargetStateID}
		if st.TargetStateID != nil && archived[*st.TargetStateID] {
			p := ReleaseStageArchived
			rs.Problem = &p
		}
		out.Stages = append(out.Stages, rs)
	}
	return out, nil
}

// SetReleasePipeline replaces a team's stages (org admin; the route refuses
// agents). A stage that holds releases cannot be left out (409 conflict). A
// change emits team.updated with changes ["releasePipeline"] as the last write;
// a PUT of the same stages emits nothing.
func (s *Service) SetReleasePipeline(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, in ReleasePipelineInput) (ReleasePipeline, error) {
	if in.Stages == nil {
		return ReleasePipeline{}, httpx.Invalid("stages is required; send an empty list to remove the pipeline")
	}
	if len(*in.Stages) > maxReleaseStages {
		return ReleasePipeline{}, httpx.Invalid("stages has at most %d entries", maxReleaseStages)
	}
	var out ReleasePipeline
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		t, err := resolveTeam(ctx, q, org, teamRef)
		if err != nil {
			return notFound(err, "team")
		}
		// The team row lock serialises every release write of one team.
		if _, err := q.LockTeam(ctx, dbq.LockTeamParams{OrgID: org.ID, ID: t.ID}); err != nil {
			return notFound(err, "team")
		}
		states, err := q.ListTeamStatesWithArchived(ctx, dbq.ListTeamStatesWithArchivedParams{OrgID: org.ID, TeamID: t.ID})
		if err != nil {
			return fmt.Errorf("list states: %w", err)
		}
		live := map[uuid.UUID]bool{}
		for _, st := range states {
			if st.ArchivedAt == nil {
				live[st.ID] = true
			}
		}
		cur, err := q.ListReleaseStages(ctx, dbq.ListReleaseStagesParams{OrgID: org.ID, TeamID: t.ID})
		if err != nil {
			return fmt.Errorf("list release stages: %w", err)
		}
		byID := make(map[uuid.UUID]dbq.ReleaseStage, len(cur))
		for _, st := range cur {
			byID[st.ID] = st
		}
		type want struct {
			id     *uuid.UUID
			name   string
			target *uuid.UUID
		}
		wants := make([]want, 0, len(*in.Stages))
		seenID := map[uuid.UUID]bool{}
		seenName := map[string]bool{}
		for _, si := range *in.Stages {
			name, err := cleanName(si.Name, maxStageNameRunes, "a stage name")
			if err != nil {
				return err
			}
			if key := strings.ToLower(name); seenName[key] {
				return httpx.Invalid("stage names must be different")
			} else {
				seenName[key] = true
			}
			w := want{name: name}
			if si.ID != nil {
				if _, ok := byID[*si.ID]; !ok {
					return httpx.Invalid("id must be a stage of this team")
				}
				if seenID[*si.ID] {
					return httpx.Invalid("a stage may appear once")
				}
				seenID[*si.ID] = true
				id := *si.ID
				w.id = &id
			}
			if si.TargetStateID.Set && !si.TargetStateID.Null {
				id := si.TargetStateID.V
				if !live[id] {
					// A kept stage may keep an archived target it already has.
					if w.id == nil || byID[*w.id].TargetStateID == nil || *byID[*w.id].TargetStateID != id {
						return httpx.Invalid("targetStateId must be a state of this team that is not archived")
					}
				}
				w.target = &id
			}
			wants = append(wants, w)
		}
		changed := len(wants) != len(cur)
		for i, w := range wants {
			if changed || w.id == nil || *w.id != cur[i].ID || w.name != cur[i].Name || !sameUUIDPtr(w.target, cur[i].TargetStateID) {
				changed = true
				break
			}
		}
		if !changed {
			out, err = releasePipelineOf(ctx, q, org.ID, t.ID)
			return err
		}
		// A stage left out must hold no release.
		for _, st := range cur {
			if seenID[st.ID] {
				continue
			}
			n, err := q.CountReleasesInStage(ctx, dbq.CountReleasesInStageParams{OrgID: org.ID, TeamID: t.ID, StageID: st.ID})
			if err != nil {
				return fmt.Errorf("count releases in stage: %w", err)
			}
			if n > 0 {
				return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "stage %q holds releases; move them to another stage first", st.Name)
			}
			if err := q.DeleteReleaseStage(ctx, dbq.DeleteReleaseStageParams{OrgID: org.ID, TeamID: t.ID, ID: st.ID}); err != nil {
				return fmt.Errorf("delete release stage: %w", err)
			}
		}
		// The position key is deferred, so any order of writes is fine.
		for i, w := range wants {
			if w.id != nil {
				if err := q.UpdateReleaseStage(ctx, dbq.UpdateReleaseStageParams{OrgID: org.ID, TeamID: t.ID, ID: *w.id, Name: w.name, Position: int32(i), TargetStateID: w.target}); err != nil {
					return fmt.Errorf("update release stage: %w", err)
				}
				continue
			}
			if _, err := q.InsertReleaseStage(ctx, dbq.InsertReleaseStageParams{OrgID: org.ID, TeamID: t.ID, Name: w.name, Position: int32(i), TargetStateID: w.target}); err != nil {
				return fmt.Errorf("insert release stage: %w", err)
			}
		}
		if out, err = releasePipelineOf(ctx, q, org.ID, t.ID); err != nil {
			return err
		}
		return emitAll(ctx, q, org.ID, events.ScopeTeams(t.ID), []events.Event{{
			Type: events.TeamUpdated, EntityType: "team", EntityID: t.ID, ActorID: &p.UserID,
			Payload: map[string]any{"id": t.ID, "key": t.Key, "changes": []string{"releasePipeline"}},
		}})
	})
	if err != nil {
		return ReleasePipeline{}, err
	}
	return out, nil
}

func sameUUIDPtr(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// cleanName trims a name and checks its length and characters.
func cleanName(s string, maxRunes int, what string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", httpx.Invalid("%s is required", what)
	}
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxRunes {
		return "", httpx.Invalid("%s is at most %d characters", what, maxRunes)
	}
	if strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", httpx.Invalid("%s must not hold control characters", what)
	}
	return s, nil
}

func cleanVersion(s string) (string, error) {
	v, err := cleanName(s, maxReleaseVersionLen, "version")
	if err != nil {
		return "", err
	}
	if strings.ContainsFunc(v, unicode.IsSpace) {
		return "", httpx.Invalid("version must not hold spaces")
	}
	return v, nil
}

// --- reads -------------------------------------------------------------------

func releaseOf(r dbq.Release, count int64) Release {
	return Release{ID: r.ID, TeamID: r.TeamID, StageID: r.StageID, Name: r.Name, Version: r.Version,
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, IssueCount: count}
}

// ListReleases lists a team's releases, newest first (keyset on created_at,
// id; an id alone is not insertion order). stage filters by stage id; limit
// defaults to 50 and is at most 200; cursor is the nextCursor of the page
// before (400 when it is not one). The returned cursor is nil on the last page.
func (s *Service) ListReleases(ctx context.Context, org *auth.Org, teamRef string, stage *uuid.UUID, limit int, cursorStr string) ([]Release, *string, error) {
	t, err := resolveTeam(ctx, s.q, org, teamRef)
	if err != nil {
		return nil, nil, notFound(err, "team")
	}
	if limit <= 0 {
		limit = defaultReleaseList
	}
	limit = min(limit, maxReleaseListLimit)
	p := dbq.ListReleasesParams{OrgID: org.ID, TeamID: t.ID, StageID: stage, RowLimit: int32(limit + 1)}
	if cursorStr != "" {
		c, err := decodeCursor(cursorStr)
		if err != nil || c.OrderBy != "release" {
			return nil, nil, httpx.Invalid("invalid cursor")
		}
		p.AfterAt, p.AfterID = &c.At, &c.ID
	}
	rows, err := s.q.ListReleases(ctx, p)
	if err != nil {
		return nil, nil, fmt.Errorf("list releases: %w", err)
	}
	var next *string
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		n := encodeCursor(cursor{OrderBy: "release", At: last.CreatedAt, ID: last.ID})
		next = &n
	}
	out := make([]Release, 0, len(rows))
	for _, r := range rows {
		out = append(out, releaseOf(dbq.Release{ID: r.ID, TeamID: r.TeamID, StageID: r.StageID, Name: r.Name, Version: r.Version,
			CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}, r.IssueCount))
	}
	return out, next, nil
}

// GetRelease answers one release with its issues and notes.
func (s *Service) GetRelease(ctx context.Context, org *auth.Org, teamRef string, id uuid.UUID) (ReleaseDetail, error) {
	t, err := resolveTeam(ctx, s.q, org, teamRef)
	if err != nil {
		return ReleaseDetail{}, notFound(err, "team")
	}
	rel, err := s.q.GetRelease(ctx, dbq.GetReleaseParams{OrgID: org.ID, TeamID: t.ID, ID: id})
	if err != nil {
		return ReleaseDetail{}, notFound(err, "release")
	}
	return releaseDetailOf(ctx, s.q, org.ID, t, rel)
}

func releaseDetailOf(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, t dbq.Team, rel dbq.Release) (ReleaseDetail, error) {
	rows, err := q.ListReleaseIssues(ctx, dbq.ListReleaseIssuesParams{OrgID: orgID, ReleaseID: rel.ID})
	if err != nil {
		return ReleaseDetail{}, fmt.Errorf("list release issues: %w", err)
	}
	d := ReleaseDetail{Release: releaseOf(rel, int64(len(rows))), Issues: make([]ReleaseIssue, 0, len(rows))}
	for _, r := range rows {
		d.Issues = append(d.Issues, ReleaseIssue{ID: r.ID, Identifier: Identifier(t.Key, r.Number), Title: r.Title,
			StateID: r.StateID, StateName: r.StateName, StateType: r.StateType, Archived: r.ArchivedAt != nil})
	}
	d.Notes = releaseNotes(rel, d.Issues)
	return d, nil
}

// releaseNotes writes the notes of a release as markdown: the name and
// version, then one line per linked issue, completed ones first. It is made
// on each read, so it always follows the issues.
func releaseNotes(rel dbq.Release, issues []ReleaseIssue) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s (%s)\n", rel.Name, rel.Version)
	if len(issues) == 0 {
		b.WriteString("\nNo issues are linked to this release.\n")
		return b.String()
	}
	section := func(title string, keep func(ReleaseIssue) bool) {
		var lines []string
		for _, is := range issues {
			if keep(is) {
				lines = append(lines, fmt.Sprintf("- %s %s", is.Identifier, is.Title))
			}
		}
		if len(lines) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n## %s\n\n%s\n", title, strings.Join(lines, "\n"))
	}
	section("Completed", func(is ReleaseIssue) bool { return is.StateType == "completed" })
	section("Not completed", func(is ReleaseIssue) bool { return is.StateType != "completed" && is.StateType != "canceled" })
	section("Canceled", func(is ReleaseIssue) bool { return is.StateType == "canceled" })
	return b.String()
}

// --- writes ------------------------------------------------------------------

// releaseTx is the start of every release write: the team, the locks, and the
// team's stages. The rank lock comes first (a stage move writes issue ranks, so
// this is the order of the webhook and the team delete), then the team row lock
// that serialises the release writes of one team.
func (s *Service) releaseTx(ctx context.Context, tx pgx.Tx, org *auth.Org, teamRef string) (*dbq.Queries, dbq.Team, []dbq.ReleaseStage, error) {
	q := s.q.WithTx(tx)
	t, err := resolveTeam(ctx, q, org, teamRef)
	if err != nil {
		return nil, t, nil, notFound(err, "team")
	}
	if err := rankLock(ctx, tx, t.ID); err != nil {
		return nil, t, nil, err
	}
	if _, err := q.LockTeam(ctx, dbq.LockTeamParams{OrgID: org.ID, ID: t.ID}); err != nil {
		return nil, t, nil, notFound(err, "team")
	}
	stages, err := q.ListReleaseStages(ctx, dbq.ListReleaseStagesParams{OrgID: org.ID, TeamID: t.ID})
	if err != nil {
		return nil, t, nil, fmt.Errorf("list release stages: %w", err)
	}
	return q, t, stages, nil
}

func stageByID(stages []dbq.ReleaseStage, id uuid.UUID) (dbq.ReleaseStage, bool) {
	for _, st := range stages {
		if st.ID == id {
			return st, true
		}
	}
	return dbq.ReleaseStage{}, false
}

// pickStage is the stage a new release starts in: the one asked for (it must
// be a stage of the team: 400 otherwise) or the first.
func pickStage(stages []dbq.ReleaseStage, want *uuid.UUID) (dbq.ReleaseStage, error) {
	if len(stages) == 0 {
		return dbq.ReleaseStage{}, httpx.Invalid("the team has no release pipeline; an admin must add a stage first")
	}
	if want == nil {
		return stages[0], nil
	}
	st, ok := stageByID(stages, *want)
	if !ok {
		return dbq.ReleaseStage{}, httpx.Invalid("stageId must be a stage of this team")
	}
	return st, nil
}

func releaseEvent(typ string, rel dbq.Release, actor *uuid.UUID, changes []string) events.Event {
	payload := map[string]any{"id": rel.ID, "teamId": rel.TeamID, "stageId": rel.StageID}
	if changes != nil {
		payload["changes"] = changes
	}
	return events.Event{Type: typ, EntityType: "release", EntityID: rel.ID, ActorID: actor, Payload: payload}
}

// CreateRelease makes a release in a stage (the first by default). A version
// the team has already is 409 conflict. A new release moves no issue: it has
// none yet.
func (s *Service) CreateRelease(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, in CreateReleaseInput) (Release, error) {
	name, err := cleanName(in.Name, maxReleaseNameRunes, "name")
	if err != nil {
		return Release{}, err
	}
	version, err := cleanVersion(in.Version)
	if err != nil {
		return Release{}, err
	}
	var out Release
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q, t, stages, err := s.releaseTx(ctx, tx, org, teamRef)
		if err != nil {
			return err
		}
		stage, err := pickStage(stages, in.StageID)
		if err != nil {
			return err
		}
		rel, err := insertRelease(ctx, q, org.ID, t.ID, stage.ID, name, version, p.UserID)
		if err != nil {
			return err
		}
		out = releaseOf(rel, 0)
		return emitAll(ctx, q, org.ID, events.ScopeTeams(t.ID), []events.Event{releaseEvent(events.ReleaseCreated, rel, &p.UserID, nil)})
	})
	return out, err
}

func insertRelease(ctx context.Context, q *dbq.Queries, orgID, teamID, stageID uuid.UUID, name, version string, by uuid.UUID) (dbq.Release, error) {
	if _, err := q.GetReleaseByVersion(ctx, dbq.GetReleaseByVersionParams{OrgID: orgID, TeamID: teamID, Version: version}); err == nil {
		return dbq.Release{}, httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "this team has a release with version %q already", version)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return dbq.Release{}, fmt.Errorf("release by version: %w", err)
	}
	rel, err := q.InsertRelease(ctx, dbq.InsertReleaseParams{OrgID: orgID, TeamID: teamID, StageID: stageID, Name: name, Version: version, CreatedBy: &by})
	if err != nil {
		return dbq.Release{}, fmt.Errorf("insert release: %w", err)
	}
	return rel, nil
}

// UpdateRelease changes the name, the version or the stage. A new stage moves
// every linked issue by the stage's target state (forward only).
func (s *Service) UpdateRelease(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, id uuid.UUID, in UpdateReleaseInput) (ReleaseDetail, error) {
	var out ReleaseDetail
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q, t, stages, err := s.releaseTx(ctx, tx, org, teamRef)
		if err != nil {
			return err
		}
		cur, err := q.GetRelease(ctx, dbq.GetReleaseParams{OrgID: org.ID, TeamID: t.ID, ID: id})
		if err != nil {
			return notFound(err, "release")
		}
		next := cur
		var changes []string
		if in.Name != nil {
			n, err := cleanName(*in.Name, maxReleaseNameRunes, "name")
			if err != nil {
				return err
			}
			if n != cur.Name {
				next.Name = n
				changes = append(changes, "name")
			}
		}
		if in.Version != nil {
			v, err := cleanVersion(*in.Version)
			if err != nil {
				return err
			}
			if v != cur.Version {
				if other, err := q.GetReleaseByVersion(ctx, dbq.GetReleaseByVersionParams{OrgID: org.ID, TeamID: t.ID, Version: v}); err == nil && other.ID != cur.ID {
					return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "this team has a release with version %q already", v)
				} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return fmt.Errorf("release by version: %w", err)
				}
				next.Version = v
				changes = append(changes, "version")
			}
		}
		var enter *dbq.ReleaseStage
		if in.StageID != nil && *in.StageID != cur.StageID {
			st, ok := stageByID(stages, *in.StageID)
			if !ok {
				return httpx.Invalid("stageId must be a stage of this team")
			}
			next.StageID = st.ID
			enter = &st
			changes = append(changes, "stage")
		}
		if changes == nil {
			out, err = releaseDetailOf(ctx, q, org.ID, t, cur)
			return err
		}
		rel, err := q.UpdateRelease(ctx, dbq.UpdateReleaseParams{OrgID: org.ID, TeamID: t.ID, ID: cur.ID, Name: next.Name, Version: next.Version, StageID: next.StageID})
		if err != nil {
			return fmt.Errorf("update release: %w", err)
		}
		var evs []events.Event
		if enter != nil {
			ids, err := q.ListReleaseIssueIDs(ctx, dbq.ListReleaseIssueIDsParams{OrgID: org.ID, ReleaseID: rel.ID})
			if err != nil {
				return fmt.Errorf("list release issue ids: %w", err)
			}
			if evs, err = s.moveForStage(ctx, q, org.ID, t, *enter, rel.ID, ids, &p.UserID); err != nil {
				return err
			}
		}
		evs = append(evs, releaseEvent(events.ReleaseUpdated, rel, &p.UserID, changes))
		if out, err = releaseDetailOf(ctx, q, org.ID, t, rel); err != nil {
			return err
		}
		return emitAll(ctx, q, org.ID, events.ScopeTeams(t.ID), evs)
	})
	return out, err
}

// DeleteRelease removes a release (org admin). Its issues keep their state.
func (s *Service) DeleteRelease(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, id uuid.UUID) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q, t, _, err := s.releaseTx(ctx, tx, org, teamRef)
		if err != nil {
			return err
		}
		rel, err := q.GetRelease(ctx, dbq.GetReleaseParams{OrgID: org.ID, TeamID: t.ID, ID: id})
		if err != nil {
			return notFound(err, "release")
		}
		if err := q.DeleteRelease(ctx, dbq.DeleteReleaseParams{OrgID: org.ID, TeamID: t.ID, ID: rel.ID}); err != nil {
			return fmt.Errorf("delete release: %w", err)
		}
		return emitAll(ctx, q, org.ID, events.ScopeTeams(t.ID), []events.Event{releaseEvent(events.ReleaseDeleted, rel, &p.UserID, nil)})
	})
}

// numberSet collects distinct issue numbers in order and refuses more than max.
type numberSet struct {
	seen map[int32]bool
	list []int32
	max  int
}

func newNumberSet(max int) *numberSet { return &numberSet{seen: map[int32]bool{}, max: max} }

// add records n; it reports false once the set would hold more than max.
func (ns *numberSet) add(n int32) bool {
	if ns.seen[n] {
		return true
	}
	if len(ns.list) >= ns.max {
		return false
	}
	ns.seen[n] = true
	ns.list = append(ns.list, n)
	return true
}

// teamIdentifierNumbers parses identifiers that must name issues of team key
// and adds them to ns (400 when one is not, or when ns is full).
func teamIdentifierNumbers(refs []string, key string, ns *numberSet) error {
	for _, ref := range refs {
		k, n, ok := ParseIdentifier(strings.TrimSpace(ref))
		if !ok || k != key {
			return httpx.Invalid("issues must be identifiers of team %s, like %s-12", key, key)
		}
		if !ns.add(n) {
			return httpx.Invalid("at most %d distinct issues per call", ns.max)
		}
	}
	return nil
}

// linkIssues links the issues with these numbers to the release. It returns
// the ids it linked now, the count already linked, and the numbers that name
// no issue of the team. The issue rows are locked in id order.
func linkIssues(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, rel dbq.Release, numbers []int32) (added []uuid.UUID, already int, missing []int32, err error) {
	if len(numbers) == 0 {
		return nil, 0, nil, nil
	}
	found, err := q.ListTeamIssuesByNumber(ctx, dbq.ListTeamIssuesByNumberParams{OrgID: orgID, TeamID: rel.TeamID, Column3: numbers})
	if err != nil {
		return nil, 0, nil, fmt.Errorf("find issues: %w", err)
	}
	have := map[int32]bool{}
	for _, f := range found {
		have[f.Number] = true
		// The issue row lock: a delete of the issue waits for this link.
		if _, err := q.LockIssue(ctx, dbq.LockIssueParams{OrgID: orgID, ID: f.ID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			return nil, 0, nil, fmt.Errorf("lock issue: %w", err)
		}
		n, err := q.InsertReleaseIssue(ctx, dbq.InsertReleaseIssueParams{OrgID: orgID, ReleaseID: rel.ID, IssueID: f.ID})
		if err != nil {
			return nil, 0, nil, fmt.Errorf("link issue: %w", err)
		}
		if n > 0 {
			added = append(added, f.ID)
		} else {
			already++
		}
	}
	for _, n := range numbers {
		if !have[n] {
			missing = append(missing, n)
		}
	}
	return added, already, missing, nil
}

// LinkReleaseIssues links issues of the team by identifier (400 for an
// identifier of another team or an issue that is not there). Each newly linked
// issue moves by the release's current stage (forward only).
func (s *Service) LinkReleaseIssues(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, id uuid.UUID, in ReleaseIssuesInput) (ReleaseDetail, error) {
	if len(in.Issues) == 0 || len(in.Issues) > maxLinkRefs {
		return ReleaseDetail{}, httpx.Invalid("issues needs 1 to %d identifiers", maxLinkRefs)
	}
	var out ReleaseDetail
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q, t, stages, err := s.releaseTx(ctx, tx, org, teamRef)
		if err != nil {
			return err
		}
		rel, err := q.GetRelease(ctx, dbq.GetReleaseParams{OrgID: org.ID, TeamID: t.ID, ID: id})
		if err != nil {
			return notFound(err, "release")
		}
		ns := newNumberSet(maxLinkRefs)
		if err := teamIdentifierNumbers(in.Issues, t.Key, ns); err != nil {
			return err
		}
		added, _, missing, err := linkIssues(ctx, q, org.ID, rel, ns.list)
		if err != nil {
			return err
		}
		if len(missing) > 0 {
			return httpx.Invalid("unknown issue %s", Identifier(t.Key, missing[0]))
		}
		evs, err := s.afterLink(ctx, q, org.ID, t, stages, rel, added, &p.UserID)
		if err != nil {
			return err
		}
		if out, err = releaseDetailOf(ctx, q, org.ID, t, rel); err != nil {
			return err
		}
		return emitAll(ctx, q, org.ID, events.ScopeTeams(t.ID), evs)
	})
	return out, err
}

// afterLink moves the newly linked issues by the release's stage and returns
// the events: the issue moves, then release.updated (the last), or nothing
// when no issue was linked.
func (s *Service) afterLink(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, t dbq.Team, stages []dbq.ReleaseStage, rel dbq.Release, added []uuid.UUID, actor *uuid.UUID) ([]events.Event, error) {
	if len(added) == 0 {
		return nil, nil
	}
	var evs []events.Event
	if st, ok := stageByID(stages, rel.StageID); ok {
		var err error
		if evs, err = s.moveForStage(ctx, q, orgID, t, st, rel.ID, added, actor); err != nil {
			return nil, err
		}
	}
	return append(evs, releaseEvent(events.ReleaseUpdated, rel, actor, []string{"issues"})), nil
}

// UnlinkReleaseIssue removes the link of one issue (an identifier of the
// team). The issue keeps its state. An issue not linked is 404.
func (s *Service) UnlinkReleaseIssue(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, id uuid.UUID, issueRef string) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q, t, _, err := s.releaseTx(ctx, tx, org, teamRef)
		if err != nil {
			return err
		}
		rel, err := q.GetRelease(ctx, dbq.GetReleaseParams{OrgID: org.ID, TeamID: t.ID, ID: id})
		if err != nil {
			return notFound(err, "release")
		}
		k, n, ok := ParseIdentifier(strings.TrimSpace(issueRef))
		if !ok || k != t.Key {
			return httpx.NotFound("issue")
		}
		found, err := q.ListTeamIssuesByNumber(ctx, dbq.ListTeamIssuesByNumberParams{OrgID: org.ID, TeamID: t.ID, Column3: []int32{n}})
		if err != nil {
			return fmt.Errorf("find issue: %w", err)
		}
		if len(found) == 0 {
			return httpx.NotFound("issue")
		}
		rows, err := q.DeleteReleaseIssue(ctx, dbq.DeleteReleaseIssueParams{OrgID: org.ID, ReleaseID: rel.ID, IssueID: found[0].ID})
		if err != nil {
			return fmt.Errorf("unlink issue: %w", err)
		}
		if rows == 0 {
			return httpx.NotFound("issue")
		}
		return emitAll(ctx, q, org.ID, events.ScopeTeams(t.ID), []events.Event{releaseEvent(events.ReleaseUpdated, rel, &p.UserID, []string{"issues"})})
	})
}

// SyncRelease is the CI route. It finds the release by version, or creates it
// (in the first stage, or StageID), names it (an existing one is renamed when
// Name differs), moves it to StageID when that differs, and links every issue
// of the team named in the commit messages or the identifier list. A second
// call with the same version links what is new. The caller is an ordinary API
// token with write scope (decisions-T119 #14).
func (s *Service) SyncRelease(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, in SyncReleaseInput) (SyncReleaseResult, error) {
	version, err := cleanVersion(in.Version)
	if err != nil {
		return SyncReleaseResult{}, err
	}
	var name *string
	if in.Name != nil {
		n, err := cleanName(*in.Name, maxReleaseNameRunes, "name")
		if err != nil {
			return SyncReleaseResult{}, err
		}
		name = &n
	}
	if len(in.Commits) > maxSyncCommits || len(in.Issues) > maxSyncIssues {
		return SyncReleaseResult{}, httpx.Invalid("at most %d commits and %d issues per call", maxSyncCommits, maxSyncIssues)
	}
	for _, c := range in.Commits {
		if utf8.RuneCountInString(c) > maxSyncCommitRunes {
			return SyncReleaseResult{}, httpx.Invalid("a commit message is at most %d characters", maxSyncCommitRunes)
		}
	}
	// Parse before any lock: the team is read to get its key, the text is
	// scanned with a cap, and only then does the transaction start.
	t0, err := resolveTeam(ctx, s.q, org, teamRef)
	if err != nil {
		return SyncReleaseResult{}, notFound(err, "team")
	}
	ns := newNumberSet(maxSyncIssues)
	if err := teamIdentifierNumbers(in.Issues, t0.Key, ns); err != nil {
		return SyncReleaseResult{}, err
	}
	if err := commitNumbers(in.Commits, t0.Key, ns); err != nil {
		return SyncReleaseResult{}, err
	}
	numbers := ns.list
	var res SyncReleaseResult
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q, t, stages, err := s.releaseTx(ctx, tx, org, teamRef)
		if err != nil {
			return err
		}
		var evs []events.Event
		var changes []string
		rel, err := q.GetReleaseByVersion(ctx, dbq.GetReleaseByVersionParams{OrgID: org.ID, TeamID: t.ID, Version: version})
		var enter *dbq.ReleaseStage
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			stage, err := pickStage(stages, in.StageID)
			if err != nil {
				return err
			}
			nm := version
			if name != nil {
				nm = *name
			}
			if rel, err = insertRelease(ctx, q, org.ID, t.ID, stage.ID, nm, version, p.UserID); err != nil {
				return err
			}
			res.Created = true
		case err != nil:
			return fmt.Errorf("release by version: %w", err)
		default:
			next := rel
			if name != nil && *name != rel.Name {
				next.Name = *name
				changes = append(changes, "name")
			}
			if in.StageID != nil && *in.StageID != rel.StageID {
				st, ok := stageByID(stages, *in.StageID)
				if !ok {
					return httpx.Invalid("stageId must be a stage of this team")
				}
				next.StageID = st.ID
				enter = &st
				changes = append(changes, "stage")
			}
			if changes != nil {
				if rel, err = q.UpdateRelease(ctx, dbq.UpdateReleaseParams{OrgID: org.ID, TeamID: t.ID, ID: rel.ID, Name: next.Name, Version: rel.Version, StageID: next.StageID}); err != nil {
					return fmt.Errorf("update release: %w", err)
				}
			}
		}

		added, already, missing, err := linkIssues(ctx, q, org.ID, rel, numbers)
		if err != nil {
			return err
		}
		res.Linked, res.AlreadyLinked, res.Unmatched = len(added), already, len(missing)
		if len(added) > 0 {
			changes = append(changes, "issues")
		}

		// Move: a stage change moves every linked issue, else only the new links.
		moveIDs := added
		if enter != nil {
			if moveIDs, err = q.ListReleaseIssueIDs(ctx, dbq.ListReleaseIssueIDsParams{OrgID: org.ID, ReleaseID: rel.ID}); err != nil {
				return fmt.Errorf("list release issue ids: %w", err)
			}
		}
		if st, ok := stageByID(stages, rel.StageID); ok {
			if evs, err = s.moveForStage(ctx, q, org.ID, t, st, rel.ID, moveIDs, &p.UserID); err != nil {
				return err
			}
		}
		switch {
		case res.Created:
			evs = append(evs, releaseEvent(events.ReleaseCreated, rel, &p.UserID, nil))
		case changes != nil:
			evs = append(evs, releaseEvent(events.ReleaseUpdated, rel, &p.UserID, changes))
		}
		n, err := q.ListReleaseIssueIDs(ctx, dbq.ListReleaseIssueIDsParams{OrgID: org.ID, ReleaseID: rel.ID})
		if err != nil {
			return fmt.Errorf("list release issue ids: %w", err)
		}
		res.Release = releaseOf(rel, int64(len(n)))
		return emitAll(ctx, q, org.ID, events.ScopeTeams(t.ID), evs)
	})
	return res, err
}

// commitNumbers adds the issue numbers the commit messages name with the
// team's key to ns, in upper case, as KEY-12. Another key and a lower case key
// name nothing: a stray word must not link an issue. It stops with a 400 as
// soon as ns is full, so a large body costs little.
func commitNumbers(commits []string, key string, ns *numberSet) error {
	re := regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])` + regexp.QuoteMeta(key) + `-([1-9][0-9]{0,8})\b`)
	for _, c := range commits {
		for _, m := range re.FindAllStringSubmatch(c, -1) {
			n, err := strconv.ParseInt(m[1], 10, 32)
			if err != nil {
				continue
			}
			if !ns.add(int32(n)) {
				return httpx.Invalid("at most %d distinct issues per call", ns.max)
			}
		}
	}
	return nil
}

// moveForStage moves the given issues of a release to the stage's target state
// (forward only, never out of a completed or canceled state, never into an
// archived state, an archived issue never moves). It writes the history row with
// source system and the caller as the actor, and returns the issue.updated events
// with source "release". The caller holds the team's rank lock (releaseTx).
func (s *Service) moveForStage(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, t dbq.Team, stage dbq.ReleaseStage,
	releaseID uuid.UUID, issueIDs []uuid.UUID, actor *uuid.UUID) ([]events.Event, error) {
	if stage.TargetStateID == nil || len(issueIDs) == 0 {
		return nil, nil
	}
	ids := slices.Clone(issueIDs)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	var out []events.Event
	for _, id := range ids {
		cur, err := q.LockIssue(ctx, dbq.LockIssueParams{OrgID: orgID, ID: id})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			return nil, fmt.Errorf("lock issue: %w", err)
		}
		if cur.TeamID != t.ID {
			continue
		}
		e, cascaded, err := s.moveByRule(ctx, q, orgID, cur, gitMove{target: stage.TargetStateID}, Identifier(t.Key, cur.Number), "system", nil, actor)
		if err != nil {
			return nil, err
		}
		if e == nil {
			continue
		}
		if m, ok := e.Payload.(map[string]any); ok {
			delete(m, "mergeRequest")
			m["source"], m["releaseId"] = "release", releaseID
		}
		out = append(out, *e)
		out = append(out, cascaded...)
	}
	return out, nil
}
