package calfeed

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"devops/internal/auth"
	"devops/internal/dbq"
)

// TokenLen is the length of a feed token: 32 random bytes in unpadded
// base64url. A path of any other length or alphabet is not looked up at all.
const TokenLen = 43

// MaxConcurrent is the most feeds built at once on one server. A request over
// it, from a valid token, answers 503 with Retry-After; one with an unknown
// token never reaches the limit (decisions-T77 #11).
const MaxConcurrent = 8

// ErrBusy: too many feeds are being built.
var ErrBusy = errors.New("calendar feed busy")

// ErrNotFound: the token is unknown, revoked, rotated away, or its owner is no
// longer an active human member. One error for all, so the answer says nothing.
var ErrNotFound = errors.New("calendar feed not found")

// Service makes, rotates and revokes feed tokens and builds the feed.
type Service struct {
	pool *pgxpool.Pool
	q    *dbq.Queries
	now  func() time.Time
	sem  chan struct{} // build slots
}

// New returns the service.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, q: dbq.New(pool), now: time.Now, sem: make(chan struct{}, MaxConcurrent)}
}

// SetMax changes the number of build slots (tests; call before any request).
func (s *Service) SetMax(n int) { s.sem = make(chan struct{}, n) }

// Hold takes one build slot and returns its release, or false when none is
// free (tests fill the slots with it).
func (s *Service) Hold() (release func(), ok bool) {
	select {
	case s.sem <- struct{}{}:
		return func() { <-s.sem }, true
	default:
		return nil, false
	}
}

// SetNow sets the clock (tests).
func (s *Service) SetNow(now func() time.Time) { s.now = now }

// Hash is the stored form of a token.
func Hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// validShape reports whether token has the shape Make gives.
func validShape(token string) bool {
	if len(token) != TokenLen {
		return false
	}
	for i := 0; i < len(token); i++ {
		c := token[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Status is the state of a member's feed. It never holds the token.
type Status struct {
	Enabled   bool
	CreatedAt time.Time
}

// Get returns the caller's feed state.
func (s *Service) Get(ctx context.Context, org, user uuid.UUID) (Status, error) {
	row, err := s.q.GetMyCalendarFeed(ctx, dbq.GetMyCalendarFeedParams{OrgID: org, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return Status{}, nil
	}
	if err != nil {
		return Status{}, fmt.Errorf("calendar feed: read: %w", err)
	}
	return Status{Enabled: true, CreatedAt: row.CreatedAt}, nil
}

// Make makes the caller's feed, or rotates it (the old token stops working in
// the same statement). It returns the token: the only time it exists in clear.
func (s *Service) Make(ctx context.Context, org, user uuid.UUID) (string, Status, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", Status{}, errors.New("calendar feed: no randomness")
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	row, err := s.q.UpsertMyCalendarFeed(ctx, dbq.UpsertMyCalendarFeedParams{OrgID: org, UserID: user, TokenHash: Hash(token)})
	if err != nil {
		return "", Status{}, fmt.Errorf("calendar feed: store: %w", err)
	}
	return token, Status{Enabled: true, CreatedAt: row.CreatedAt}, nil
}

// Revoke deletes the caller's feed. It reports whether there was one.
func (s *Service) Revoke(ctx context.Context, org, user uuid.UUID) (bool, error) {
	n, err := s.q.DeleteMyCalendarFeed(ctx, dbq.DeleteMyCalendarFeedParams{OrgID: org, UserID: user})
	if err != nil {
		return false, fmt.Errorf("calendar feed: revoke: %w", err)
	}
	return n > 0, nil
}

// Feed builds the calendar of the token's owner, with the access the owner has
// NOW. Any token that is not live gives ErrNotFound. Errors never hold the token.
func (s *Service) Feed(ctx context.Context, token, baseURL string) ([]byte, error) {
	if !validShape(token) {
		return nil, ErrNotFound
	}
	owner, err := s.q.GetCalendarFeedOwner(ctx, Hash(token))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("calendar feed: owner: %w", err)
	}
	release, ok := s.Hold()
	if !ok {
		return nil, ErrBusy
	}
	defer release()
	rows, err := s.q.ListCalendarCyclesForMember(ctx, dbq.ListCalendarCyclesForMemberParams{
		OrgID: owner.OrgID, UserID: owner.UserID, Now: s.now()})
	if err != nil {
		return nil, fmt.Errorf("calendar feed: cycles: %w", err)
	}
	cs := make([]Cycle, 0, len(rows))
	for _, r := range rows {
		cs = append(cs, FromRow(r.ID, r.Number, r.Name, r.StartsAt, r.EndsAt, r.UpdatedAt, r.TeamKey, r.TeamTimezone, r.OrgSlug))
	}
	return Render(cs, baseURL), nil
}

// FromRow makes a Cycle from the columns of either query.
func FromRow(id uuid.UUID, number int32, name *string, starts, ends, updated time.Time, teamKey, tz, slug string) Cycle {
	c := Cycle{ID: id, Number: int(number), StartsAt: starts, EndsAt: ends, Updated: updated, TeamKey: teamKey, Timezone: tz, OrgSlug: slug}
	if name != nil {
		c.Name = *name
	}
	return c
}

// DownloadCycles is the one-off download of a signed-in caller: the same text,
// from rows the caller's team access allows.
func (s *Service) DownloadCycles(ctx context.Context, org *auth.Org, baseURL string) ([]byte, error) {
	all, teamIDs := org.Access.Args()
	rows, err := s.q.ListCalendarCyclesForCaller(ctx, dbq.ListCalendarCyclesForCallerParams{
		OrgID: org.ID, AllTeams: all, TeamIds: teamIDs, Now: s.now()})
	if err != nil {
		return nil, fmt.Errorf("calendar feed: cycles: %w", err)
	}
	cs := make([]Cycle, 0, len(rows))
	for _, r := range rows {
		cs = append(cs, FromRow(r.ID, r.Number, r.Name, r.StartsAt, r.EndsAt, r.UpdatedAt, r.TeamKey, r.TeamTimezone, r.OrgSlug))
	}
	return Render(cs, baseURL), nil
}
