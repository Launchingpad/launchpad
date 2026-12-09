package tracker

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
)

// The generic inbound webhook (LAUN-318, docs/internal/decisions-T109-inbound-hooks.md).
// A hook belongs to one team. A sender POSTs to /api/v1/hooks/{id} with the
// secret in the X-Launchpad-Hook-Secret header; the server checks it (sha256,
// constant time) BEFORE it reads the body, then maps the body to one issue in
// the team. The mapping is pure: it reads the body and nothing else, and no
// outside service is called.

// InboundHookSecretHeader is the header that carries the hook secret.
const InboundHookSecretHeader = "X-Launchpad-Hook-Secret"

// Hook kinds. The kind picks the body mapping.
const (
	InboundKindGeneric = "generic"
	InboundKindSentry  = "sentry"
)

// InboundHookKinds is the closed list of kinds, in the order of the API.
var InboundHookKinds = []string{InboundKindGeneric, InboundKindSentry}

const (
	// MaxInboundHooksPerTeam bounds the hooks of one team.
	MaxInboundHooksPerTeam = 10
	// MaxInboundBodyBytes bounds a hook body. It is read only after the secret
	// check.
	MaxInboundBodyBytes = 256 << 10
	// MaxInboundSecretBytes bounds the header: a longer value is refused
	// before any lookup.
	maxInboundSecretBytes = 200
	maxInboundLabels      = 20
	inboundSecretPrefix   = "lpin_"
)

// errInboundAuth is every authentication failure of the public route: a
// malformed id, an unknown hook, a disabled hook, a wrong or missing secret.
// One answer, so nothing says whether a hook exists.
var errInboundAuth = httpx.Errorf(http.StatusUnauthorized, httpx.CodeUnauthenticated, "invalid or missing hook secret")

// InboundHook is a hook as the admin routes show it. It never holds the secret.
type InboundHook struct {
	ID        uuid.UUID  `json:"id"`
	TeamID    uuid.UUID  `json:"teamId"`
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`
	Enabled   bool       `json:"enabled"`
	CreatedBy *uuid.UUID `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

// InboundHookSecret is the answer of a create or a rotation: the hook and its
// secret, shown this once. The route is never idempotency-stored.
type InboundHookSecret struct {
	ID        uuid.UUID  `json:"id"`
	TeamID    uuid.UUID  `json:"teamId"`
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`
	Enabled   bool       `json:"enabled"`
	CreatedBy *uuid.UUID `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	Secret    string     `json:"secret"`
}

// InboundHookList is the GET answer.
type InboundHookList struct {
	Items []InboundHook `json:"items"`
}

// InboundHookCreateInput is the POST body.
type InboundHookCreateInput struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // default: generic
}

// InboundHookPatchInput is the PATCH body. An absent field is left alone.
// RotateSecret true makes a new secret (the old one stops at once) and the
// answer holds it.
type InboundHookPatchInput struct {
	Name         *string `json:"name"`
	Kind         *string `json:"kind"`
	Enabled      *bool   `json:"enabled"`
	RotateSecret *bool   `json:"rotateSecret"`
}

// InboundResult is the answer of a delivery: status "created" with the issue,
// or "ignored" (a body the mapping reads as no issue, such as a Sentry
// "resolved" action).
type InboundResult struct {
	Status     string     `json:"status"`
	IssueID    *uuid.UUID `json:"issueId,omitempty"`
	Identifier string     `json:"identifier,omitempty"`
}

// InboundAuth is the result of a good secret check: the hook's own ids.
type InboundAuth struct {
	HookID uuid.UUID
	OrgID  uuid.UUID
	TeamID uuid.UUID
	Kind   string
}

func hashInboundSecret(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

func newInboundSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("hook secret: %w", err)
	}
	return inboundSecretPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// dummyInboundHash is compared when the hook is unknown, so a missing hook and
// a wrong secret take the same path.
var dummyInboundHash = hashInboundSecret("no such hook")

// AuthenticateInboundHook checks the hook id and the secret. It reads no
// request body. Every failure is the same 401.
func (s *Service) AuthenticateInboundHook(ctx context.Context, idRef, secret string) (InboundAuth, error) {
	if secret == "" || len(secret) > maxInboundSecretBytes {
		return InboundAuth{}, errInboundAuth
	}
	sum := hashInboundSecret(secret)
	id, perr := uuid.Parse(idRef)
	if perr != nil {
		subtle.ConstantTimeCompare(sum, dummyInboundHash)
		return InboundAuth{}, errInboundAuth
	}
	row, err := s.q.GetInboundHookForReceive(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		subtle.ConstantTimeCompare(sum, dummyInboundHash)
		return InboundAuth{}, errInboundAuth
	}
	if err != nil {
		return InboundAuth{}, fmt.Errorf("hook lookup: %w", err)
	}
	if subtle.ConstantTimeCompare(sum, row.SecretHash) != 1 || !row.Enabled {
		return InboundAuth{}, errInboundAuth
	}
	return InboundAuth{HookID: row.ID, OrgID: row.OrgID, TeamID: row.TeamID, Kind: row.Kind}, nil
}

// --- admin ----------------------------------------------------------------

func inboundHookView(r dbq.InboundHook) InboundHook {
	return InboundHook{ID: r.ID, TeamID: r.TeamID, Name: r.Name, Kind: r.Kind, Enabled: r.Enabled,
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

func inboundHookWithSecret(r dbq.InboundHook, secret string) InboundHookSecret {
	return InboundHookSecret{ID: r.ID, TeamID: r.TeamID, Name: r.Name, Kind: r.Kind, Enabled: r.Enabled,
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, Secret: secret}
}

func validateInboundName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if c := utf8.RuneCountInString(n); c < 1 || c > 100 {
		return "", httpx.Invalid("name must be 1-100 characters")
	}
	return n, nil
}

func validateInboundKind(k string) error {
	if !slices.Contains(InboundHookKinds, k) {
		return httpx.Invalid("kind must be one of generic, sentry")
	}
	return nil
}

// emitInboundHook is the LAST statement of a hook write: team.updated with the
// fixed word "inboundHooks" and ids. Never a name or a secret.
func emitInboundHook(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, p *auth.Principal, t dbq.Team, hookID uuid.UUID) error {
	_, err := events.Emit(ctx, q, orgID, events.Event{
		Type: events.TeamUpdated, EntityType: "team", EntityID: t.ID, ActorID: &p.UserID,
		Payload: map[string]any{"id": t.ID, "key": t.Key, "changes": []string{"inboundHooks"}, "hookId": hookID},
	}, events.ScopeTeams(t.ID))
	return err
}

// ListInboundHooks is GET /teams/{team}/inbound-hooks.
func (s *Service) ListInboundHooks(ctx context.Context, org *auth.Org, teamRef string) (InboundHookList, error) {
	t, err := resolveTeam(ctx, s.q, org, teamRef)
	if err != nil {
		return InboundHookList{}, notFound(err, "team")
	}
	rows, err := s.q.ListInboundHooks(ctx, dbq.ListInboundHooksParams{OrgID: org.ID, TeamID: t.ID})
	if err != nil {
		return InboundHookList{}, fmt.Errorf("list hooks: %w", err)
	}
	out := InboundHookList{Items: make([]InboundHook, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, inboundHookView(r))
	}
	return out, nil
}

// CreateInboundHook is POST /teams/{team}/inbound-hooks.
func (s *Service) CreateInboundHook(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, in InboundHookCreateInput) (InboundHookSecret, error) {
	name, err := validateInboundName(in.Name)
	if err != nil {
		return InboundHookSecret{}, err
	}
	if in.Kind == "" {
		in.Kind = InboundKindGeneric
	}
	if err := validateInboundKind(in.Kind); err != nil {
		return InboundHookSecret{}, err
	}
	secret, err := newInboundSecret()
	if err != nil {
		return InboundHookSecret{}, err
	}
	var out InboundHookSecret
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		t, err := resolveTeam(ctx, q, org, teamRef)
		if err != nil {
			return notFound(err, "team")
		}
		// The team row lock serialises two creates, so the cap holds.
		if _, err := q.LockTeam(ctx, dbq.LockTeamParams{OrgID: org.ID, ID: t.ID}); err != nil {
			return notFound(err, "team")
		}
		n, err := q.CountInboundHooks(ctx, dbq.CountInboundHooksParams{OrgID: org.ID, TeamID: t.ID})
		if err != nil {
			return fmt.Errorf("count hooks: %w", err)
		}
		if n >= MaxInboundHooksPerTeam {
			return httpx.Invalid("a team has at most %d inbound hooks", MaxInboundHooksPerTeam)
		}
		row, err := q.InsertInboundHook(ctx, dbq.InsertInboundHookParams{
			OrgID: org.ID, TeamID: t.ID, Name: name, Kind: in.Kind, SecretHash: hashInboundSecret(secret), CreatedBy: &p.UserID,
		})
		if err != nil {
			return fmt.Errorf("insert hook: %w", err)
		}
		out = inboundHookWithSecret(row, secret)
		return emitInboundHook(ctx, q, org.ID, p, t, row.ID)
	})
	if err != nil {
		return InboundHookSecret{}, err
	}
	return out, nil
}

// PatchInboundHook is PATCH /teams/{team}/inbound-hooks/{hook}. It returns the
// hook, and the secret when it was rotated (rotated is true then).
func (s *Service) PatchInboundHook(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, hookID uuid.UUID, in InboundHookPatchInput) (hook InboundHook, secret InboundHookSecret, rotated bool, err error) {
	var name string
	if in.Name != nil {
		if name, err = validateInboundName(*in.Name); err != nil {
			return
		}
	}
	if in.Kind != nil {
		if err = validateInboundKind(*in.Kind); err != nil {
			return
		}
	}
	rotated = in.RotateSecret != nil && *in.RotateSecret
	var newSecret string
	if rotated {
		if newSecret, err = newInboundSecret(); err != nil {
			return
		}
	}
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		t, err := resolveTeam(ctx, q, org, teamRef)
		if err != nil {
			return notFound(err, "team")
		}
		cur, err := q.GetInboundHookForUpdate(ctx, dbq.GetInboundHookForUpdateParams{OrgID: org.ID, TeamID: t.ID, ID: hookID})
		if err != nil {
			return notFound(err, "hook")
		}
		next := cur
		if in.Name != nil {
			next.Name = name
		}
		if in.Kind != nil {
			next.Kind = *in.Kind
		}
		if in.Enabled != nil {
			next.Enabled = *in.Enabled
		}
		if rotated {
			next.SecretHash = hashInboundSecret(newSecret)
		}
		if next.Name == cur.Name && next.Kind == cur.Kind && next.Enabled == cur.Enabled && !rotated {
			hook = inboundHookView(cur)
			return nil
		}
		row, err := q.UpdateInboundHook(ctx, dbq.UpdateInboundHookParams{
			OrgID: org.ID, TeamID: t.ID, ID: hookID, Name: next.Name, Kind: next.Kind, Enabled: next.Enabled, SecretHash: next.SecretHash,
		})
		if err != nil {
			return fmt.Errorf("update hook: %w", err)
		}
		hook = inboundHookView(row)
		if rotated {
			secret = inboundHookWithSecret(row, newSecret)
		}
		return emitInboundHook(ctx, q, org.ID, p, t, row.ID)
	})
	if err != nil {
		return InboundHook{}, InboundHookSecret{}, false, err
	}
	return hook, secret, rotated, nil
}

// DeleteInboundHook is DELETE /teams/{team}/inbound-hooks/{hook}. A missing
// hook is 404 and emits nothing.
func (s *Service) DeleteInboundHook(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, hookID uuid.UUID) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		t, err := resolveTeam(ctx, q, org, teamRef)
		if err != nil {
			return notFound(err, "team")
		}
		n, err := q.DeleteInboundHook(ctx, dbq.DeleteInboundHookParams{OrgID: org.ID, TeamID: t.ID, ID: hookID})
		if err != nil {
			return fmt.Errorf("delete hook: %w", err)
		}
		if n == 0 {
			return httpx.NotFound("hook")
		}
		return emitInboundHook(ctx, q, org.ID, p, t, hookID)
	})
}

// --- receive --------------------------------------------------------------

// inboundIssue is what a body mapping returns.
type inboundIssue struct {
	title       string
	description string
	priority    int16
	labels      []string
}

// errInboundIgnored is returned by a mapping for a body that makes no issue.
var errInboundIgnored = errors.New("inbound body ignored")

func badInboundBody(format string, args ...any) error {
	return httpx.Errorf(http.StatusBadRequest, httpx.CodeBadRequest, format, args...)
}

// MapInboundBody maps a body to an issue by the hook's kind. Pure: no I/O.
func mapInboundBody(kind string, body []byte) (inboundIssue, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return inboundIssue{}, badInboundBody("the body must be a JSON object")
	}
	var in inboundIssue
	var err error
	if kind == InboundKindSentry {
		in, err = mapSentry(raw)
	} else {
		in, err = mapGeneric(raw)
	}
	if err != nil {
		return inboundIssue{}, err
	}
	// A NUL character is refused by the database (a 500 after a good secret).
	// A relay cannot be asked to clean its alert, so the server strips it.
	in.title = strings.TrimSpace(stripNUL(in.title))
	if in.title == "" {
		return inboundIssue{}, badInboundBody("title is required")
	}
	in.description = stripNUL(in.description)
	for i, l := range in.labels {
		in.labels[i] = stripNUL(l)
	}
	return in, nil
}

func stripNUL(s string) string {
	if !strings.ContainsRune(s, 0) {
		return s
	}
	return strings.ReplaceAll(s, "\x00", "")
}

func clipRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-1]) + "…"
}

func rawString(raw map[string]json.RawMessage, key string) string {
	var s string
	if v, ok := raw[key]; ok && json.Unmarshal(v, &s) == nil {
		return strings.TrimSpace(s)
	}
	return ""
}

func rawObject(raw map[string]json.RawMessage, key string) map[string]json.RawMessage {
	var o map[string]json.RawMessage
	if v, ok := raw[key]; ok && json.Unmarshal(v, &o) == nil {
		return o
	}
	return nil
}

var priorityNames = map[string]int16{"none": 0, "urgent": 1, "high": 2, "medium": 3, "low": 4}

// mapGeneric: {"title": required, "description", "priority": 0-4 or a name,
// "labels": [names]}. Other keys are ignored.
func mapGeneric(raw map[string]json.RawMessage) (inboundIssue, error) {
	out := inboundIssue{title: clipRunes(rawString(raw, "title"), 500)}
	if out.title == "" {
		return inboundIssue{}, badInboundBody("title is required")
	}
	out.description = clipRunes(rawString(raw, "description"), maxDescriptionRunes)
	if v, ok := raw["priority"]; ok {
		var n int
		var name string
		switch {
		case json.Unmarshal(v, &n) == nil:
			if n < 0 || n > 4 {
				return inboundIssue{}, badInboundBody("priority must be 0 to 4, or none, urgent, high, medium, low")
			}
			out.priority = int16(n)
		case json.Unmarshal(v, &name) == nil:
			p, ok := priorityNames[strings.ToLower(strings.TrimSpace(name))]
			if !ok {
				return inboundIssue{}, badInboundBody("priority must be 0 to 4, or none, urgent, high, medium, low")
			}
			out.priority = p
		case string(v) == "null":
		default:
			return inboundIssue{}, badInboundBody("priority must be 0 to 4, or none, urgent, high, medium, low")
		}
	}
	if v, ok := raw["labels"]; ok && string(v) != "null" {
		var l []string
		if err := json.Unmarshal(v, &l); err != nil {
			return inboundIssue{}, badInboundBody("labels must be a list of names")
		}
		if len(l) > maxInboundLabels {
			l = l[:maxInboundLabels]
		}
		out.labels = l
	}
	return out, nil
}

// safeLink is s when it is an absolute http(s) URL, else "". The link goes
// into the description as text and is never fetched.
func safeLink(s string) string {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(s) > 2000 {
		return ""
	}
	return u.String()
}

var sentryPriority = map[string]int16{"fatal": 1, "error": 2, "warning": 3, "info": 4, "debug": 4}

// mapSentry reads the three Sentry shapes: an issue alert
// ({"action":"triggered","data":{"event":{...},"triggered_rule":"..."}}), an
// issue webhook ({"action":"created","data":{"issue":{...}}}) and the legacy
// webhook ({"message","culprit","level","url"}). Only the body is read.
// The level maps to the priority (fatal urgent, error high, warning medium,
// info and debug low). An action that is not a new alert (resolved, assigned,
// archived, and so on) makes no issue.
func mapSentry(raw map[string]json.RawMessage) (inboundIssue, error) {
	if a := strings.ToLower(rawString(raw, "action")); a != "" && a != "triggered" && a != "created" {
		return inboundIssue{}, errInboundIgnored
	}
	data := rawObject(raw, "data")
	var item map[string]json.RawMessage
	rule := ""
	if data != nil {
		if item = rawObject(data, "event"); item == nil {
			item = rawObject(data, "issue")
		}
		rule = rawString(data, "triggered_rule")
	}
	if item == nil {
		item = raw // the legacy shape
	}
	title := rawString(item, "title")
	if title == "" {
		title = rawString(item, "message")
	}
	if title == "" {
		return inboundIssue{}, badInboundBody("not a usable Sentry alert: no title")
	}
	level := strings.ToLower(rawString(item, "level"))
	link := safeLink(rawString(item, "web_url"))
	for _, k := range []string{"permalink", "url"} {
		if link == "" {
			link = safeLink(rawString(item, k))
		}
	}
	var b strings.Builder
	b.WriteString("Created from a Sentry alert.\n")
	if level != "" {
		fmt.Fprintf(&b, "\n- Level: %s", clipRunes(level, 20))
	}
	if c := rawString(item, "culprit"); c != "" {
		fmt.Fprintf(&b, "\n- Culprit: %s", clipRunes(c, 500))
	}
	if rule != "" {
		fmt.Fprintf(&b, "\n- Alert rule: %s", clipRunes(rule, 200))
	}
	if link != "" {
		fmt.Fprintf(&b, "\n- Link: %s", link)
	}
	return inboundIssue{title: clipRunes(title, 500), description: b.String(), priority: sentryPriority[level]}, nil
}

// ReceiveInbound maps the body and makes the issue. The caller has checked the
// secret (AuthenticateInboundHook) and bounded the body. A body that makes no
// issue is status "ignored".
func (s *Service) ReceiveInbound(ctx context.Context, a InboundAuth, body []byte) (InboundResult, error) {
	in, err := mapInboundBody(a.Kind, body)
	if errors.Is(err, errInboundIgnored) {
		return InboundResult{Status: "ignored"}, nil
	}
	if err != nil {
		return InboundResult{}, err
	}
	var res InboundResult
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		team, err := q.GetTeamByIDSystem(ctx, dbq.GetTeamByIDSystemParams{OrgID: a.OrgID, ID: a.TeamID})
		if err != nil {
			return errInboundAuth // the team is gone: the hook is too, in effect
		}
		// The team's default state; when it is missing or archived, the first
		// active backlog state (decisions-T109 #10).
		var state dbq.WorkflowState
		found := false
		if team.DefaultStateID != nil {
			state, err = q.GetStateByIDSystem(ctx, dbq.GetStateByIDSystemParams{OrgID: a.OrgID, ID: *team.DefaultStateID})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("default state: %w", err)
			}
			// A Triage default on a team with Triage off is unusable too (LAUN-416):
			// the sender must not get a 400 it would retry.
			found = err == nil && state.ArchivedAt == nil && state.TeamID == team.ID &&
				!(state.Type == "triage" && !team.TriageEnabled)
		}
		if !found {
			state, err = q.FirstStateOfType(ctx, dbq.FirstStateOfTypeParams{OrgID: a.OrgID, TeamID: team.ID, Type: "backlog"})
			if errors.Is(err, pgx.ErrNoRows) {
				return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "the team has no active default or backlog state")
			}
			if err != nil {
				return fmt.Errorf("backlog state: %w", err)
			}
		}
		labelIDs, err := lenientLabels(ctx, q, a.OrgID, team.ID, in.labels)
		if err != nil {
			return err
		}
		labelRefs := make([]string, len(labelIDs))
		for i, id := range labelIDs {
			labelRefs[i] = id.String()
		}
		// The shared create path (LAUN-416, decisions-T109 #16): numbering,
		// rank, triage rules, duty fill, the Triage-off refusal and the
		// event. The org is the hook's own, seeing only the hook's team.
		org := &auth.Org{ID: a.OrgID, Role: "member", Access: auth.TeamAccess{IDs: []uuid.UUID{team.ID}}}
		cin := CreateIssueInput{Team: team.ID.String(), State: state.ID.String(),
			Description: in.description, Labels: labelRefs, inbound: &inboundOrigin{hookID: a.HookID}}
		if in.priority != 0 { // a priority the sender did not set stays open to a triage rule
			p := int(in.priority)
			cin.Priority = &p
		}
		id, _, pe, err := s.createIssueTx(ctx, tx, org, &auth.Principal{}, cin, in.title, in.priority, nil, rankPlan{})
		if err != nil {
			// The team was deleted before the number was taken: the single 401 of #2,
			// never a 400 that echoes the team id.
			var he *httpx.Error
			if errors.As(err, &he) && he.Status == http.StatusBadRequest {
				if _, terr := q.GetTeamByIDSystem(ctx, dbq.GetTeamByIDSystemParams{OrgID: a.OrgID, ID: a.TeamID}); errors.Is(terr, pgx.ErrNoRows) {
					return errInboundAuth
				}
			}
			return err
		}
		pl, _ := pe.ev.Payload.(map[string]any)
		ident, _ := pl["identifier"].(string)
		res = InboundResult{Status: "created", IssueID: &id, Identifier: ident}
		return pe.emit(ctx, q, a.OrgID)
	})
	if err != nil {
		return InboundResult{}, err
	}
	return res, nil
}

// lenientLabels resolves label NAMES of the team (or the org) to ids. A name
// that matches nothing is skipped: a sender cannot make labels and a stale
// name must not lose the alert. The team's label beats an org label of the
// same name (decisions-T21-team-labels #4).
func lenientLabels(ctx context.Context, q *dbq.Queries, orgID, teamID uuid.UUID, names []string) ([]uuid.UUID, error) {
	if len(names) == 0 {
		return nil, nil
	}
	lower := make([]string, 0, len(names))
	for _, n := range names {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			lower = append(lower, n)
		}
	}
	found, err := q.FindLabels(ctx, dbq.FindLabelsParams{OrgID: orgID, TeamID: &teamID, Ids: []uuid.UUID{}, Names: lower})
	if err != nil {
		return nil, fmt.Errorf("find labels: %w", err)
	}
	byName := map[string]dbq.Label{}
	for _, l := range found {
		k := strings.ToLower(l.Name)
		if cur, ok := byName[k]; !ok || (l.TeamID != nil && cur.TeamID == nil) {
			byName[k] = l
		}
	}
	var out []uuid.UUID
	seen := map[uuid.UUID]bool{}
	for _, n := range lower {
		if l, ok := byName[n]; ok && !seen[l.ID] {
			seen[l.ID] = true
			out = append(out, l.ID)
		}
	}
	return out, nil
}
