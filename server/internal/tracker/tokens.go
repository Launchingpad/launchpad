package tracker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"devops/internal/audit"
	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/httpx"
)

// Token management covers the tokens PINNED to the org in the path. A token
// made here is always pinned to that org, so an org admin can never mint or
// see a credential for another org. (Unpinned tokens are minted only by a
// future account screen; see docs/internal/decisions-T1.md.)

// TokenInput is the POST /tokens body.
type TokenInput struct {
	Name          string   `json:"name"`
	Scopes        []string `json:"scopes"`
	User          string   `json:"user"`          // username of the caller or an agent; default: the caller
	ExpiresInDays *int     `json:"expiresInDays"` // 1-365 and required for an agent; optional 1-3650 for a human
	// Teams limits the token to these teams (keys or ids; LAUN-300, T67). Absent
	// is no limit. The token sees the teams of its owner that are also listed
	// here; a limit never widens, and it cannot be edited (make a new token).
	Teams []string `json:"teams"`
}

// maxTokenTeams caps the team list of one token.
const maxTokenTeams = 50

// Token lifetime limits (decisions-T6a #18-19, decisions-T11).
const (
	maxHumanTokenDays = 3650
	maxAgentTokenDays = 365
	// A token from a web session always expires, in 1-365 days (decisions-T11 #2).
	maxSessionTokenDays = 365
)

func toToken(r dbq.ListOrgTokensRow, teams map[uuid.UUID][]string) Token {
	t := Token{ID: r.ID, Kind: r.Kind, Name: r.Name, Prefix: r.Prefix, Scopes: r.Scopes,
		User:      UserRef{ID: r.UserID, Username: r.Username, Name: r.UserName},
		CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, LastUsedAt: r.LastUsedAt, RevokedAt: r.RevokedAt}
	if r.TeamLimited {
		t.Teams = teams[r.ID]
		if t.Teams == nil {
			t.Teams = []string{}
		}
	}
	return t
}

// ListTokens lists the tokens pinned to the org, newest first.
func (s *Service) ListTokens(ctx context.Context, org *auth.Org) ([]Token, error) {
	rows, err := s.q.ListOrgTokens(ctx, &org.ID)
	if err != nil {
		return nil, fmt.Errorf("list tokens: %w", err)
	}
	keys, err := s.q.ListOrgTokenTeamKeys(ctx, org.ID)
	if err != nil {
		return nil, fmt.Errorf("list token teams: %w", err)
	}
	teams := map[uuid.UUID][]string{}
	for _, k := range keys {
		teams[k.TokenID] = append(teams[k.TokenID], k.Key)
	}
	out := make([]Token, 0, len(rows))
	for _, r := range rows {
		out = append(out, toToken(r, teams))
	}
	return out, nil
}

// CreateToken mints a PAT pinned to org. The secret is returned once.
//
// Rules (decisions-T6a #18-19, decisions-T11): a web session of an org admin
// may mint, but its token always expires (1-365 days) and never has the admin
// scope, so a stolen cookie cannot become a long-lived or admin credential;
// an agent token must expire (1-365 days); and a token made with a bearer
// token never outlives that token.
func (s *Service) CreateToken(ctx context.Context, org *auth.Org, p *auth.Principal, in TokenInput) (CreatedToken, error) {
	fromSession := auth.IsLoginKind(p.TokenKind)
	target := UserRef{ID: p.UserID, Username: p.Username, Name: p.Name}
	targetRole := org.Role
	targetIsAgent := p.IsAgent
	if in.User != "" && in.User != p.Username {
		m, err := s.q.GetOrgMemberByUsername(ctx, dbq.GetOrgMemberByUsernameParams{OrgID: org.ID, Username: strings.ToLower(in.User)})
		if err != nil {
			return CreatedToken{}, invalidRef(err, "user %q is not a member of this org", in.User)
		}
		// No impersonation: an admin may mint for an agent (the reviewer and
		// MCP bots), never for another human, whose secret they would hold.
		if !m.IsAgent {
			return CreatedToken{}, httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden,
				"a token can be minted only for yourself or for an agent user")
		}
		target = UserRef{ID: m.ID, Username: m.Username, Name: m.Name}
		targetRole = m.Role
		targetIsAgent = m.IsAgent
	}
	name, strScopes, expires, err := s.tokenRules(in, targetRole, targetIsAgent, fromSession)
	if err != nil {
		return CreatedToken{}, err
	}
	// A bearer token never mints one that outlives it. A session is no
	// credential to copy (30 days, and the cookie dies at logout), so its
	// expiry does not cap the new token (decisions-T11 #5).
	if !fromSession && p.ExpiresAt != nil && (expires == nil || expires.After(*p.ExpiresAt)) {
		t := *p.ExpiresAt
		expires = &t
	}
	// The teams are resolved with the caller's own access: a team the caller
	// cannot see is "unknown team", as in every other body (T20 #10).
	teams, err := resolveTokenTeams(ctx, s.q, org, in.Teams)
	if err != nil {
		return CreatedToken{}, err
	}
	// The audit row commits with the token (decisions-T89 #6).
	aud := &audit.Entry{OrgID: &org.ID, Action: audit.TokenCreated, ActorID: &p.UserID, Via: audit.ViaFromKind(p.TokenKind),
		SubjectType: audit.SubjectToken}
	return s.insertPAT(ctx, org.ID, target, name, strScopes, &p.UserID, expires, teams, aud)
}

// resolveTokenTeams resolves the teams of a team-limited token (T67). nil in
// is no limit and gives nil; an empty list is refused (it would mean "no
// limit" to a careless client, or "no team" to a careful one). Each team must
// be one the caller sees; duplicates collapse; at most 50.
func resolveTokenTeams(ctx context.Context, q *dbq.Queries, org *auth.Org, refs []string) ([]dbq.Team, error) {
	if refs == nil {
		return nil, nil
	}
	if len(refs) == 0 {
		return nil, httpx.Invalid("teams must name at least one team; leave it out for a token with no limit")
	}
	if len(refs) > maxTokenTeams {
		return nil, httpx.Invalid("at most %d teams", maxTokenTeams)
	}
	out := make([]dbq.Team, 0, len(refs))
	for _, r := range refs {
		t, err := resolveTeam(ctx, q, org, strings.TrimSpace(r))
		if err != nil {
			return nil, invalidRef(err, "unknown team %q", r)
		}
		if !slices.ContainsFunc(out, func(x dbq.Team) bool { return x.ID == t.ID }) {
			out = append(out, t)
		}
	}
	return out, nil
}

// tokenRules are the POST /tokens checks that do not depend on who mints:
// the name, the scopes, the admin scope only for an org admin, and the
// lifetime (an agent token must expire, 1-365 days; a human one may, 1-3650).
// A token minted by a web session (fromSession) must expire in 1-365 days
// and cannot have the admin scope (decisions-T11 #2-3).
// `server mint-token` applies exactly these with fromSession false
// (decisions-T10 #6).
func (s *Service) tokenRules(in TokenInput, targetRole string, targetIsAgent, fromSession bool) (string, []string, *time.Time, error) {
	name := strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 200 {
		return "", nil, nil, httpx.Invalid("name must be 1-200 characters")
	}
	scopes, err := auth.ParseScopes(in.Scopes)
	if err != nil {
		return "", nil, nil, httpx.Invalid("%v", err)
	}
	if fromSession && slices.Contains(scopes, auth.ScopeAdmin) {
		return "", nil, nil, httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden,
			"a web session cannot make a token with the admin scope; use a personal access token or the server command")
	}
	if in.Teams != nil && slices.Contains(scopes, auth.ScopeAdmin) {
		return "", nil, nil, httpx.Invalid("a team-limited token cannot have the admin scope: admin routes act on the whole org")
	}
	if slices.Contains(scopes, auth.ScopeAdmin) && targetRole != "admin" {
		return "", nil, nil, httpx.Invalid("the admin scope needs a user with the org admin role")
	}
	maxDays := maxHumanTokenDays
	switch {
	case targetIsAgent:
		maxDays = maxAgentTokenDays
		if in.ExpiresInDays == nil {
			return "", nil, nil, httpx.Invalid("expiresInDays (1-%d) is required for an agent token", maxAgentTokenDays)
		}
	case fromSession:
		maxDays = maxSessionTokenDays
		if in.ExpiresInDays == nil {
			return "", nil, nil, httpx.Invalid("expiresInDays (1-%d) is required for a token made in the web app", maxSessionTokenDays)
		}
	}
	if fromSession {
		maxDays = min(maxDays, maxSessionTokenDays)
	}
	var expires *time.Time
	if in.ExpiresInDays != nil {
		if *in.ExpiresInDays < 1 || *in.ExpiresInDays > maxDays {
			return "", nil, nil, httpx.Invalid("expiresInDays must be 1-%d", maxDays)
		}
		t := s.now().Add(time.Duration(*in.ExpiresInDays) * 24 * time.Hour)
		expires = &t
	}
	strScopes := make([]string, len(scopes))
	for i, sc := range scopes {
		strScopes[i] = string(sc)
	}
	return name, strScopes, expires, nil
}

// insertPAT stores a new org-pinned PAT for target: only sha256 of the
// secret and its 12-character prefix are stored. The secret is returned once.
//
// teams (T67) limits the token: nil is no limit. The token row and its team
// rows are one transaction.
func (s *Service) insertPAT(ctx context.Context, orgID uuid.UUID, target UserRef, name string, scopes []string,
	createdBy *uuid.UUID, expires *time.Time, teams []dbq.Team, aud *audit.Entry) (CreatedToken, error) {
	nt, err := auth.GenerateToken()
	if err != nil {
		return CreatedToken{}, err
	}
	var row dbq.ApiToken
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		var err error
		row, err = q.InsertAPIToken(ctx, dbq.InsertAPITokenParams{
			UserID: target.ID, OrgID: &orgID, Kind: auth.KindPAT, Name: name, TokenHash: nt.Hash,
			Prefix: nt.Prefix, Scopes: scopes, CreatedBy: createdBy, ExpiresAt: expires, TeamLimited: teams != nil,
		})
		if err != nil {
			return err
		}
		if teams != nil {
			ids := make([]uuid.UUID, len(teams))
			for i, t := range teams {
				ids[i] = t.ID
			}
			if err := q.InsertTokenTeams(ctx, dbq.InsertTokenTeamsParams{OrgID: orgID, TokenID: row.ID, TeamIds: ids}); err != nil {
				return err
			}
		}
		if aud == nil {
			return nil
		}
		e := *aud
		e.SubjectID = &row.ID
		return audit.Write(ctx, q, e)
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == database.CodeForeignKeyViolation {
		switch pg.ConstraintName {
		case "api_tokens_user_id_fkey":
			// The user was deleted (DELETE /agents/{user}, decisions-T47) after the lookup: not found.
			return CreatedToken{}, httpx.NotFound("user")
		case "token_teams_org_id_team_id_fkey":
			// A listed team was deleted after the lookup.
			return CreatedToken{}, httpx.Invalid("unknown team")
		}
	}
	if err != nil {
		return CreatedToken{}, fmt.Errorf("insert token: %w", err)
	}
	t := Token{ID: row.ID, Kind: row.Kind, Name: row.Name, Prefix: row.Prefix, Scopes: row.Scopes, User: target,
		CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt}
	if teams != nil {
		t.Teams = make([]string, len(teams))
		for i, tm := range teams {
			t.Teams[i] = tm.Key
		}
		slices.Sort(t.Teams)
	}
	return CreatedToken{Token: t, Secret: nt.Plaintext}, nil
}

// ErrMintNotFound is MintOperatorToken's answer for an unknown org, or a
// username that is not an active member of it.
var ErrMintNotFound = errors.New("not found")

// MintOperatorToken is `server mint-token` (decisions-T10 #5-8): the operator
// of the install, who can already reach the database, mints an org-pinned PAT
// for any active member of the org, an agent or a human (the rescue when
// every admin token is lost). There is no calling token, so there is no web
// session refusal, no impersonation rule and no "outlive the caller" cap;
// every other rule is tokenRules. created_by is NULL: no user minted it.
func (s *Service) MintOperatorToken(ctx context.Context, orgSlug string, in TokenInput) (CreatedToken, error) {
	org, err := s.q.GetOrgBySlug(ctx, strings.ToLower(strings.TrimSpace(orgSlug)))
	if errors.Is(err, pgx.ErrNoRows) {
		return CreatedToken{}, fmt.Errorf("org %q: %w", orgSlug, ErrMintNotFound)
	}
	if err != nil {
		return CreatedToken{}, fmt.Errorf("org lookup: %w", err)
	}
	username := strings.ToLower(strings.TrimSpace(in.User))
	m, err := s.q.GetOrgMemberByUsername(ctx, dbq.GetOrgMemberByUsernameParams{OrgID: org.ID, Username: username})
	if errors.Is(err, pgx.ErrNoRows) {
		return CreatedToken{}, fmt.Errorf("user %q is not an active member of org %q: %w", username, org.Slug, ErrMintNotFound)
	}
	if err != nil {
		return CreatedToken{}, fmt.Errorf("member lookup: %w", err)
	}
	name, scopes, expires, err := s.tokenRules(in, m.Role, m.IsAgent, false)
	if err != nil {
		return CreatedToken{}, err
	}
	// The operator can reach the whole install: every team of the org is one
	// it may name.
	teams, err := resolveTokenTeams(ctx, s.q, &auth.Org{ID: org.ID, Slug: org.Slug, Role: "admin", Access: auth.TeamAccess{All: true}}, in.Teams)
	if err != nil {
		return CreatedToken{}, err
	}
	return s.insertPAT(ctx, org.ID, UserRef{ID: m.ID, Username: m.Username, Name: m.Name}, name, scopes, nil, expires, teams,
		// Host access: no actor (an operator has no account), via "cli"
		// (decisions-T126 #2).
		&audit.Entry{OrgID: &org.ID, Action: audit.TokenCreated, Via: audit.ViaCLI, SubjectType: audit.SubjectToken})
}

// RevokedToken is what RevokeToken tells the audit line. Never the secret.
type RevokedToken struct {
	ID        uuid.UUID
	Name      string
	Owner     string
	Scopes    []string
	ExpiresAt *time.Time
	// Newly is true for the call that revoked the token, false for a repeat.
	Newly bool
}

// RevokeToken revokes a token pinned to org. Revoking twice is a no-op
// (Newly is false the second time).
// The audit row commits with the revoke (a repeat writes none).
func (s *Service) RevokeToken(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) (RevokedToken, error) {
	var out RevokedToken
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		r, err := q.RevokeOrgToken(ctx, dbq.RevokeOrgTokenParams{OrgID: &org.ID, ID: id})
		if err != nil {
			return notFound(err, "token")
		}
		out = RevokedToken{ID: r.ID, Name: r.Name, Owner: r.OwnerUsername, Scopes: r.Scopes, ExpiresAt: r.ExpiresAt, Newly: r.NewlyRevoked}
		if !r.NewlyRevoked {
			return nil
		}
		return audit.Write(ctx, q, audit.Entry{OrgID: &org.ID, Action: audit.TokenRevoked, ActorID: &p.UserID,
			Via: audit.ViaFromKind(p.TokenKind), SubjectType: audit.SubjectToken, SubjectID: &r.ID})
	})
	return out, err
}

// Standing is a member's role and team access as read now.
type Standing struct {
	Role   string
	Access auth.TeamAccess
}

// StillAuthorized re-checks the credentials of a long-lived request (the
// SSE stream): the token must still be live, its user active, and the user
// still a member of the org. A stream ends at the first false. It also
// returns the member's current role and team access (T20 #13), read again on
// every call, so the event stream follows an access change (#56). A missing
// membership row is false, never an empty restricted set.
func (s *Service) StillAuthorized(ctx context.Context, p *auth.Principal, orgID uuid.UUID) (Standing, bool, error) {
	st, err := s.q.GetTokenAuthState(ctx, p.TokenID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Standing{}, false, nil
	}
	if err != nil {
		return Standing{}, false, fmt.Errorf("token state: %w", err)
	}
	if st.RevokedAt != nil || st.DeactivatedAt != nil || (st.ExpiresAt != nil && !s.now().Before(*st.ExpiresAt)) {
		return Standing{}, false, nil
	}
	if p.PinnedOrgID != nil && *p.PinnedOrgID != orgID {
		return Standing{}, false, nil
	}
	m, err := s.q.GetMembership(ctx, dbq.GetMembershipParams{OrgID: orgID, UserID: p.UserID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Standing{}, false, nil
		}
		return Standing{}, false, fmt.Errorf("membership: %w", err)
	}
	var ids []uuid.UUID
	if auth.NeedsTeamRows(m.Role, m.TeamAccess) {
		ids, err = s.q.ListMemberTeamIDs(ctx, dbq.ListMemberTeamIDsParams{OrgID: orgID, UserID: p.UserID})
		if err != nil {
			return Standing{}, false, fmt.Errorf("team access: %w", err)
		}
	}
	st2 := Standing{Role: m.Role, Access: auth.NewTeamAccess(m.Role, m.TeamAccess, ids)}
	if p.TeamLimited {
		// The same narrowing as the auth middleware (T67), read again here so
		// a stream follows a change of the owner's access.
		tids, err := s.q.ListTokenTeamIDs(ctx, dbq.ListTokenTeamIDsParams{OrgID: orgID, TokenID: p.TokenID})
		if err != nil {
			return Standing{}, false, fmt.Errorf("token teams: %w", err)
		}
		st2.Role, st2.Access = auth.LimitedRole, st2.Access.Narrow(tids)
	}
	return st2, true, nil
}

// ListEvents reads the caller's feed after seq, oldest first (T20 #55): an
// org admin reads every event, an unrestricted member every event but the
// admin ones, a restricted member only the events of teams they see and the
// org-level ones. The filter is in the query, before the limit.
func (s *Service) ListEvents(ctx context.Context, org *auth.Org, after int64, limit int32) ([]Event, error) {
	all, ids := org.Access.Args()
	rows, err := s.q.ListEventsAfter(ctx, dbq.ListEventsAfterParams{OrgID: org.ID, Seq: after, Limit: limit,
		IsAdmin: org.Role == "admin", AllTeams: all, TeamIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	out := make([]Event, 0, len(rows))
	for _, r := range rows {
		out = append(out, Event{Seq: r.Seq, Type: r.Type, EntityType: r.EntityType, EntityID: r.EntityID,
			Actor: userRef(r.ActorID, r.ActorUsername, r.ActorName), Payload: r.Payload, CreatedAt: r.CreatedAt})
	}
	return out, nil
}

// LatestEventSeq is the org's newest seq, or 0.
func (s *Service) LatestEventSeq(ctx context.Context, orgID uuid.UUID) (int64, error) {
	seq, err := s.q.LatestEventSeq(ctx, orgID)
	if err != nil {
		return 0, fmt.Errorf("latest event seq: %w", err)
	}
	return seq, nil
}
