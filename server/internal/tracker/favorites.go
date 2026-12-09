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
	"devops/internal/httpx"
)

// Favourites (LAUN-252, decisions-T53-favorites.md): a member's own shortcuts
// to a project or a team. The rows are private to the member and emit no
// event. A favourite of a project or team the member cannot see (T20) is left
// out of the list; the row stays and returns with the access.

// MaxFavorites is the most favourites one member may have in one org.
const MaxFavorites = 50

// Favourite kinds.
const (
	FavoriteProject = "project"
	FavoriteTeam    = "team"
)

// Favorite is one favourite in the list. Key is the team key (null for a
// project); Emoji is the project emoji (null for a team or a project without).
type Favorite struct {
	ID        uuid.UUID `json:"id"`
	Kind      string    `json:"kind"`
	TargetID  uuid.UUID `json:"targetId"`
	Name      string    `json:"name"`
	Key       *string   `json:"key"`
	Emoji     *string   `json:"emoji"`
	CreatedAt time.Time `json:"createdAt"`
}

// FavoriteList is GET /me/favorites.
type FavoriteList struct {
	Limit int        `json:"limit"`
	Items []Favorite `json:"items"`
}

// FavoriteInput is the POST /me/favorites body.
type FavoriteInput struct {
	Kind     string    `json:"kind"`
	TargetID uuid.UUID `json:"targetId"`
}

// FavoriteOrderInput is the PUT /me/favorites/order body: the favourites the
// caller sees, first to last.
type FavoriteOrderInput struct {
	IDs []uuid.UUID `json:"ids"`
}

type favoriteRow struct {
	Favorite
	position int32
}

// ListFavorites reads the caller's favourites in their order. Hidden targets
// are left out.
func (s *Service) ListFavorites(ctx context.Context, org *auth.Org, p *auth.Principal) (FavoriteList, error) {
	rows, err := s.favoriteRows(ctx, s.q, org, p)
	if err != nil {
		return FavoriteList{}, err
	}
	out := FavoriteList{Limit: MaxFavorites, Items: make([]Favorite, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, r.Favorite)
	}
	return out, nil
}

func (s *Service) favoriteRows(ctx context.Context, q *dbq.Queries, org *auth.Org, p *auth.Principal) ([]favoriteRow, error) {
	all, ids := org.Access.Args()
	projects, err := q.ListMyFavoriteProjects(ctx, dbq.ListMyFavoriteProjectsParams{OrgID: org.ID, UserID: p.UserID, AllTeams: all, TeamIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list favorite projects: %w", err)
	}
	teams, err := q.ListMyFavoriteTeams(ctx, dbq.ListMyFavoriteTeamsParams{OrgID: org.ID, UserID: p.UserID, AllTeams: all, TeamIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list favorite teams: %w", err)
	}
	rows := make([]favoriteRow, 0, len(projects)+len(teams))
	for _, r := range projects {
		if r.ProjectID == nil {
			continue
		}
		rows = append(rows, favoriteRow{position: r.Position, Favorite: Favorite{ID: r.ID, Kind: FavoriteProject,
			TargetID: *r.ProjectID, Name: r.Name, Emoji: r.Emoji, CreatedAt: r.CreatedAt}})
	}
	for _, r := range teams {
		if r.TeamID == nil {
			continue
		}
		key := r.Key
		rows = append(rows, favoriteRow{position: r.Position, Favorite: Favorite{ID: r.ID, Kind: FavoriteTeam,
			TargetID: *r.TeamID, Name: r.Name, Key: &key, CreatedAt: r.CreatedAt}})
	}
	slices.SortStableFunc(rows, func(a, b favoriteRow) int {
		if a.position != b.position {
			return int(a.position) - int(b.position)
		}
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return slices.Compare(a.ID[:], b.ID[:])
	})
	return rows, nil
}

// AddFavorite makes the target a favourite of the caller (last in the order).
// A repeat changes nothing and answers the same favourite (created is false).
// A hidden, unknown or other-org target is the same `400 validation_failed`
// (a body reference, T20). More than MaxFavorites is `409 conflict`.
func (s *Service) AddFavorite(ctx context.Context, org *auth.Org, p *auth.Principal, in FavoriteInput) (fav Favorite, created bool, err error) {
	if in.Kind != FavoriteProject && in.Kind != FavoriteTeam {
		return Favorite{}, false, httpx.Invalid("kind must be project or team")
	}
	if in.TargetID == uuid.Nil {
		return Favorite{}, false, httpx.Invalid("targetId is required")
	}
	all, ids := org.Access.Args()
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockMemberForFavorite(ctx, dbq.LockMemberForFavoriteParams{OrgID: org.ID, UserID: p.UserID}); err != nil {
			return notFound(err, "member")
		}
		ins := dbq.InsertFavoriteParams{OrgID: org.ID, UserID: p.UserID, Kind: in.Kind}
		if in.Kind == FavoriteProject {
			if _, err := q.GetProject(ctx, dbq.GetProjectParams{OrgID: org.ID, ID: in.TargetID, AllTeams: all, TeamIds: ids}); err != nil {
				return invalidRef(err, "unknown project")
			}
			ins.ProjectID = &in.TargetID
		} else {
			if _, err := q.GetTeamByID(ctx, dbq.GetTeamByIDParams{OrgID: org.ID, ID: in.TargetID, AllTeams: all, TeamIds: ids}); err != nil {
				return invalidRef(err, "unknown team")
			}
			ins.TeamID = &in.TargetID
		}
		n, err := q.CountMyFavorites(ctx, dbq.CountMyFavoritesParams{OrgID: org.ID, UserID: p.UserID})
		if err != nil {
			return fmt.Errorf("count favorites: %w", err)
		}
		if ins.Position, err = q.NextMyFavoritePosition(ctx, dbq.NextMyFavoritePositionParams{OrgID: org.ID, UserID: p.UserID}); err != nil {
			return fmt.Errorf("next favorite position: %w", err)
		}
		_, err = q.InsertFavorite(ctx, ins)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return nil // already a favourite
		case database.IsPgCode(err, database.CodeForeignKeyViolation):
			// The target was deleted between the lookup and the insert: the answer of a missing one.
			return httpx.Invalid("unknown %s", in.Kind)
		case err != nil:
			return fmt.Errorf("insert favorite: %w", err)
		}
		created = true
		if n >= MaxFavorites {
			return httpx.Errorf(409, httpx.CodeConflict, "you may have at most %d favorites", MaxFavorites)
		}
		return nil
	})
	if err != nil {
		return Favorite{}, false, err
	}
	rows, err := s.favoriteRows(ctx, s.q, org, p)
	if err != nil {
		return Favorite{}, false, err
	}
	for _, r := range rows {
		if r.Kind == in.Kind && r.TargetID == in.TargetID {
			return r.Favorite, created, nil
		}
	}
	return Favorite{}, false, fmt.Errorf("favorite not found after insert")
}

// DeleteFavorite removes one of the caller's own favourites. Another member's
// row, another org's row and a made-up id are `404`.
func (s *Service) DeleteFavorite(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) error {
	_, err := s.q.DeleteMyFavorite(ctx, dbq.DeleteMyFavoriteParams{OrgID: org.ID, UserID: p.UserID, ID: id})
	return notFound(err, "favorite")
}

// OrderFavorites sets the order of the caller's favourites: the listed ids
// first, in the given order, then every other own row (a hidden target) in its
// old order. An id the caller does not own, or a repeat, is `400`.
func (s *Service) OrderFavorites(ctx context.Context, org *auth.Org, p *auth.Principal, in FavoriteOrderInput) (FavoriteList, error) {
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockMemberForFavorite(ctx, dbq.LockMemberForFavoriteParams{OrgID: org.ID, UserID: p.UserID}); err != nil {
			return notFound(err, "member")
		}
		have, err := q.ListMyFavoriteIDs(ctx, dbq.ListMyFavoriteIDsParams{OrgID: org.ID, UserID: p.UserID})
		if err != nil {
			return fmt.Errorf("list favorite ids: %w", err)
		}
		seen := make(map[uuid.UUID]bool, len(in.IDs))
		for _, id := range in.IDs {
			if seen[id] || !slices.Contains(have, id) {
				return httpx.Invalid("ids must be distinct favorites of yours")
			}
			seen[id] = true
		}
		order := slices.Clone(in.IDs)
		for _, id := range have {
			if !seen[id] {
				order = append(order, id)
			}
		}
		pos := make([]int32, len(order))
		for i := range order {
			pos[i] = int32(i)
		}
		if err := q.SetMyFavoritePositions(ctx, dbq.SetMyFavoritePositionsParams{OrgID: org.ID, UserID: p.UserID, Ids: order, Positions: pos}); err != nil {
			return fmt.Errorf("set favorite positions: %w", err)
		}
		return nil
	})
	if err != nil {
		return FavoriteList{}, err
	}
	return s.ListFavorites(ctx, org, p)
}
