package notify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
	"devops/internal/login"
	"devops/internal/platform"
)

// WebhookTestPerMinute is how many test deliveries one org may send a minute.
const WebhookTestPerMinute = 6

// webhookTestKeys bounds the limiter table.
const webhookTestKeys = 10000

// WebhookAdmin is the admin API of the org's outbound webhooks (LAUN-312,
// decisions-T90): list, create, change, rotate the secret, remove, the
// delivery log and a signed test ping. The URL and the secrets are
// write-only; the secret is shown once, in the create and rotate answers.
type WebhookAdmin struct {
	pool      *pgxpool.Pool
	q         *dbq.Queries
	keys      *platform.WebhookKeyring // nil: no SETTINGS_ENCRYPTION_KEY
	poster    *WebhookPoster
	log       *slog.Logger
	now       func() time.Time
	testLimit *login.KeyLimit
}

// NewWebhookAdmin returns the service. keys may be nil (the key is not set): a
// webhook can then be neither created nor opened.
func NewWebhookAdmin(pool *pgxpool.Pool, log *slog.Logger, keys *platform.WebhookKeyring, poster *WebhookPoster) *WebhookAdmin {
	return &WebhookAdmin{pool: pool, q: dbq.New(pool), keys: keys, poster: poster, log: log, now: time.Now,
		testLimit: login.NewKeyLimit(WebhookTestPerMinute, time.Minute, webhookTestKeys, nil)}
}

// SetClock sets the clock (tests).
func (s *WebhookAdmin) SetClock(now func() time.Time) { s.now = now }

// WebhookView is one webhook in a response. It never holds the URL (the host
// alone), a secret or a hash.
type WebhookView struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	TeamID    uuid.UUID `json:"teamId"`
	Host      string    `json:"host"`
	Resources []string  `json:"resources"`
	// EventTypes narrows Resources: empty is every event of the resources.
	EventTypes []string   `json:"eventTypes"`
	Enabled    bool       `json:"enabled"`
	LastOkAt   *time.Time `json:"lastOkAt"`
	// AutoDisabledAt is set when the sender switched the webhook off after
	// WebhookAutoDisableAfter dead deliveries in a row (T124 #5); a later change
	// of the enabled switch clears it.
	AutoDisabledAt *time.Time `json:"autoDisabledAt"`
	// LastStatus is the HTTP status of the last delivery, null when none came.
	LastStatus *int32  `json:"lastStatus"`
	LastError  *string `json:"lastError"`
	// SecretUnreadable: the stored URL or secret does not open with this server's key.
	SecretUnreadable bool `json:"secretUnreadable"`
	// PreviousSecretUntil: while set and in the future, deliveries are also
	// signed with the previous secret (a rotation overlap).
	PreviousSecretUntil *time.Time `json:"previousSecretUntil"`
	CreatedAt           time.Time  `json:"createdAt"`
	UpdatedAt           time.Time  `json:"updatedAt"`
	// RateCappedCount is how many deliveries the hourly cap dropped in the last
	// 24 hours. A count only.
	RateCappedCount int64 `json:"rateCappedCount"`
}

// WebhookCreated is the 201 of a create and the 200 of a rotation: the view
// and the signing secret, ONCE.
type WebhookCreated struct {
	WebhookView
	Secret string `json:"secret"`
}

// WebhookList is the GET list body.
type WebhookList struct {
	// Available: this server can store a webhook (SETTINGS_ENCRYPTION_KEY is set).
	Available bool          `json:"available"`
	Limit     int           `json:"limit"`
	Items     []WebhookView `json:"items"`
}

// WebhookCreateInput is the POST body. Resources absent or null is all of them.
type WebhookCreateInput struct {
	Name      string    `json:"name"`
	TeamID    uuid.UUID `json:"teamId"`
	URL       string    `json:"url"`
	Resources []string  `json:"resources"`
	// EventTypes absent or null is all (no narrowing).
	EventTypes []string `json:"eventTypes"`
	Enabled    *bool    `json:"enabled"`
}

// WebhookPatchInput is the PATCH body. An absent field keeps its value;
// Resources is the whole list when present; URL replaces the stored URL.
type WebhookPatchInput struct {
	Name      *string    `json:"name"`
	TeamID    *uuid.UUID `json:"teamId"`
	URL       *string    `json:"url"`
	Resources []string   `json:"resources"`
	// EventTypes is the whole list when present; [] removes the narrowing.
	EventTypes []string `json:"eventTypes"`
	Enabled    *bool    `json:"enabled"`
}

// WebhookDeliveryView is one delivery of the log: no body, no header, no URL.
type WebhookDeliveryView struct {
	ID            uuid.UUID  `json:"id"`
	EventSeq      int64      `json:"eventSeq"`
	EventType     string     `json:"eventType"`
	State         string     `json:"state"`
	SkipReason    *string    `json:"skipReason"`
	Attempts      int32      `json:"attempts"`
	NextAttemptAt time.Time  `json:"nextAttemptAt"`
	LastStatus    *int32     `json:"lastStatus"`
	LastError     *string    `json:"lastError"`
	CreatedAt     time.Time  `json:"createdAt"`
	SentAt        *time.Time `json:"sentAt"`
	// RedeliveredAt is when an admin queued this delivery again (T124 #1).
	RedeliveredAt *time.Time `json:"redeliveredAt"`
}

// WebhookDeliveryList is the GET deliveries body. NextCursor is set when more
// rows follow; pass it back as `cursor` (T124 #4).
type WebhookDeliveryList struct {
	Items      []WebhookDeliveryView `json:"items"`
	NextCursor *string               `json:"nextCursor"`
}

// WebhookDeliveryDefaultLimit and WebhookDeliveryMaxLimit bound the log read.
const (
	WebhookDeliveryDefaultLimit = 50
	WebhookDeliveryMaxLimit     = 100
)

// webhookScope is the additional data the blobs of a webhook are sealed under.
func webhookScope(org, id uuid.UUID) string { return "owh." + org.String() + "." + id.String() }

func openWebhookURL(keys *platform.WebhookKeyring, row dbq.OutboundWebhook) (string, error) {
	if keys == nil || row.SealScope != webhookScope(row.OrgID, row.ID) {
		return "", platform.ErrUnreadable
	}
	b, err := keys.OpenFor(platform.WebhookColURL, row.SealScope, row.UrlEnc)
	return string(b), err
}

// openWebhookSecrets returns the active signing secrets, the current first.
// The previous one is added while its overlap lasts and it opens.
func openWebhookSecrets(keys *platform.WebhookKeyring, row dbq.OutboundWebhook, now time.Time) ([]string, error) {
	if keys == nil || row.SealScope != webhookScope(row.OrgID, row.ID) {
		return nil, platform.ErrUnreadable
	}
	cur, err := keys.OpenFor(platform.WebhookColSecret, row.SealScope, row.SecretEnc)
	if err != nil {
		return nil, err
	}
	out := []string{string(cur)}
	if row.SecretPrevEnc != nil && row.SecretPrevUntil != nil && row.SecretPrevUntil.After(now) {
		if prev, err := keys.OpenFor(platform.WebhookColSecretPrev, row.SealScope, row.SecretPrevEnc); err == nil {
			out = append(out, string(prev))
		}
	}
	return out, nil
}

func (s *WebhookAdmin) view(row dbq.OutboundWebhook) WebhookView {
	v := WebhookView{ID: row.ID, Name: row.Name, TeamID: row.TeamID, Host: row.Host, Resources: append([]string{}, row.Resources...),
		EventTypes: append([]string{}, row.EventTypes...), AutoDisabledAt: row.AutoDisabledAt, Enabled: row.Enabled, LastOkAt: row.LastOkAt, LastStatus: row.LastStatus, LastError: row.LastError,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
	if row.SecretPrevUntil != nil && row.SecretPrevUntil.After(s.now()) {
		t := *row.SecretPrevUntil
		v.PreviousSecretUntil = &t
	}
	if _, err := openWebhookURL(s.keys, row); err != nil {
		v.SecretUnreadable = true
	} else if _, err := openWebhookSecrets(s.keys, row, s.now()); err != nil {
		v.SecretUnreadable = true
	}
	return v
}

func (s *WebhookAdmin) withCap(ctx context.Context, v WebhookView, org uuid.UUID) (WebhookView, error) {
	n, err := s.q.CountOutboundRateCapped(ctx, dbq.CountOutboundRateCappedParams{OrgID: org, WebhookID: v.ID, Since: s.now().Add(-24 * time.Hour)})
	if err != nil {
		return v, fmt.Errorf("webhook rate cap count: %w", err)
	}
	v.RateCappedCount = n
	return v, nil
}

var errWebhookNotFound = httpx.NotFound("webhook")

func (s *WebhookAdmin) noKey() error {
	return httpx.Errorf(http.StatusConflict, httpx.CodeEncryptionUnavailable,
		"this server has no SETTINGS_ENCRYPTION_KEY, so it cannot store a webhook")
}

// List is GET /webhooks.
func (s *WebhookAdmin) List(ctx context.Context, org uuid.UUID) (WebhookList, error) {
	rows, err := s.q.ListOutboundWebhooks(ctx, org)
	if err != nil {
		return WebhookList{}, fmt.Errorf("webhooks: %w", err)
	}
	out := WebhookList{Available: s.keys != nil, Limit: WebhookMaxPerOrg, Items: []WebhookView{}}
	for _, r := range rows {
		v, err := s.withCap(ctx, s.view(r), org)
		if err != nil {
			return WebhookList{}, err
		}
		out.Items = append(out.Items, v)
	}
	return out, nil
}

// Get is GET /webhooks/{id}. Another org's webhook is not found.
func (s *WebhookAdmin) Get(ctx context.Context, org, id uuid.UUID) (WebhookView, error) {
	row, err := s.q.GetOutboundWebhook(ctx, dbq.GetOutboundWebhookParams{OrgID: org, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return WebhookView{}, errWebhookNotFound
	}
	if err != nil {
		return WebhookView{}, fmt.Errorf("webhook: %w", err)
	}
	return s.withCap(ctx, s.view(row), org)
}

// parseWebhookResources checks the list: known types, no duplicates, stored in
// the canonical order. nil is all of them (a create).
func parseWebhookResources(in []string) ([]string, error) {
	if in == nil {
		return slices.Clone(WebhookResources), nil
	}
	seen := map[string]bool{}
	for _, e := range in {
		if !slices.Contains(WebhookResources, e) {
			return nil, httpx.Invalid("resources: unknown resource type")
		}
		seen[e] = true
	}
	out := []string{}
	for _, e := range WebhookResources {
		if seen[e] {
			out = append(out, e)
		}
	}
	return out, nil
}

// parseWebhookEventTypes checks the list: known event types, no duplicates,
// stored in the canonical order. nil is none (no narrowing). A type of a
// resource that is not ticked is refused: it could never be delivered.
func parseWebhookEventTypes(in, resources []string) ([]string, error) {
	seen := map[string]bool{}
	for _, e := range in {
		if !slices.Contains(WebhookEventTypes, e) {
			return nil, httpx.Invalid("eventTypes: unknown event type")
		}
		if !slices.Contains(resources, WebhookResourceOf(e)) {
			return nil, httpx.Invalid("eventTypes: the resource of %s is not selected", e)
		}
		seen[e] = true
	}
	out := []string{}
	for _, e := range WebhookEventTypes {
		if seen[e] {
			out = append(out, e)
		}
	}
	return out, nil
}

func webhookNameTaken() error {
	return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "a webhook with this name exists")
}

// Create is POST /webhooks. The answer holds the signing secret, once.
func (s *WebhookAdmin) Create(ctx context.Context, org uuid.UUID, p *auth.Principal, in WebhookCreateInput) (WebhookCreated, error) {
	name, err := parseChatName(in.Name) // the chat name rule: 1 to 40 characters, no control characters
	if err != nil {
		return WebhookCreated{}, err
	}
	res, err := parseWebhookResources(in.Resources)
	if err != nil {
		return WebhookCreated{}, err
	}
	evTypes, err := parseWebhookEventTypes(in.EventTypes, res)
	if err != nil {
		return WebhookCreated{}, err
	}
	u, err := ParseCustomWebhook(in.URL)
	if err != nil {
		return WebhookCreated{}, httpx.Invalid("url: %s", err.Error())
	}
	if s.keys == nil {
		return WebhookCreated{}, s.noKey()
	}
	id, err := uuid.NewV7()
	if err != nil {
		return WebhookCreated{}, fmt.Errorf("webhook id: %w", err)
	}
	secret, err := NewWebhookSecret()
	if err != nil {
		return WebhookCreated{}, fmt.Errorf("webhook secret: %w", err)
	}
	scope := webhookScope(org, id)
	urlEnc := s.keys.SealFor(platform.WebhookColURL, scope, []byte(in.URL))
	secretEnc := s.keys.SealFor(platform.WebhookColSecret, scope, []byte(secret))
	enabled := in.Enabled == nil || *in.Enabled
	var row dbq.OutboundWebhook
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockOrgForWebhook(ctx, org); err != nil {
			return fmt.Errorf("lock org: %w", err)
		}
		if err := checkTeam(ctx, q, org, in.TeamID); err != nil {
			return err
		}
		n, err := q.CountOutboundWebhooks(ctx, org)
		if err != nil {
			return fmt.Errorf("count webhooks: %w", err)
		}
		if n >= WebhookMaxPerOrg {
			return httpx.Errorf(http.StatusConflict, httpx.CodeIntegrationLimit,
				"an org may have at most %d webhooks", WebhookMaxPerOrg)
		}
		row, err = q.InsertOutboundWebhook(ctx, dbq.InsertOutboundWebhookParams{ID: id, OrgID: org, TeamID: in.TeamID, Name: name,
			Host: ChatHost(u), UrlEnc: urlEnc, SecretEnc: secretEnc, SealScope: scope, Resources: res, EventTypes: evTypes, Enabled: enabled, UpdatedBy: &p.UserID})
		if database.IsPgCode(err, database.CodeUniqueViolation) {
			return webhookNameTaken()
		}
		if database.IsPgCode(err, database.CodeForeignKeyViolation) { // backstop: the team went away
			return httpx.Invalid("teamId: unknown team")
		}
		if err != nil {
			return fmt.Errorf("insert webhook: %w", err)
		}
		return emitWebhook(ctx, q, org, p, "created", row)
	})
	if err != nil {
		return WebhookCreated{}, err
	}
	return WebhookCreated{WebhookView: s.view(row), Secret: secret}, nil
}

// Patch is PATCH /webhooks/{id}.
func (s *WebhookAdmin) Patch(ctx context.Context, org, id uuid.UUID, p *auth.Principal, in WebhookPatchInput) (WebhookView, error) {
	arg := dbq.UpdateOutboundWebhookParams{OrgID: org, ID: id, Enabled: in.Enabled, UpdatedBy: &p.UserID}
	if in.Name != nil {
		n, err := parseChatName(*in.Name)
		if err != nil {
			return WebhookView{}, err
		}
		arg.Name = &n
	}
	if in.Resources != nil {
		res, err := parseWebhookResources(in.Resources)
		if err != nil {
			return WebhookView{}, err
		}
		arg.Resources = res
	}
	if in.URL != nil && s.keys == nil {
		return WebhookView{}, s.noKey()
	}
	var row dbq.OutboundWebhook
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.GetOutboundWebhookForUpdate(ctx, dbq.GetOutboundWebhookForUpdateParams{OrgID: org, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return errWebhookNotFound
		}
		if err != nil {
			return fmt.Errorf("webhook: %w", err)
		}
		// The event types are checked against the resources that will be in
		// force. Narrowed types of a resource that is switched off must be
		// sent again: dropping them silently would widen the webhook (T124 #3).
		effRes := cur.Resources
		if in.Resources != nil {
			effRes = arg.Resources
		}
		switch {
		case in.EventTypes != nil:
			et, err := parseWebhookEventTypes(in.EventTypes, effRes)
			if err != nil {
				return err
			}
			arg.EventTypes = et
		case in.Resources != nil && len(cur.EventTypes) > 0:
			if _, err := parseWebhookEventTypes(cur.EventTypes, effRes); err != nil {
				return httpx.Invalid("eventTypes: send them again with resources; one is of a resource you removed")
			}
		}
		teamMoved := in.TeamID != nil && *in.TeamID != cur.TeamID
		if teamMoved {
			// Only a CHANGE is checked for archived: a webhook may keep its team.
			if err := checkTeam(ctx, q, org, *in.TeamID); err != nil {
				return err
			}
			arg.TeamID = in.TeamID
		}
		if in.URL != nil {
			u, err := ParseCustomWebhook(*in.URL)
			if err != nil {
				return httpx.Invalid("url: %s", err.Error())
			}
			arg.Host = ptr(ChatHost(u))
			arg.UrlEnc = s.keys.SealFor(platform.WebhookColURL, cur.SealScope, []byte(*in.URL))
		}
		row, err = q.UpdateOutboundWebhook(ctx, arg)
		if database.IsPgCode(err, database.CodeUniqueViolation) {
			return webhookNameTaken()
		}
		if database.IsPgCode(err, database.CodeForeignKeyViolation) {
			return httpx.Invalid("teamId: unknown team")
		}
		if err != nil {
			return fmt.Errorf("update webhook: %w", err)
		}
		// A switch-off by this PATCH, a new team or a new URL drops the waiting
		// deliveries (T90 #20). A webhook that was already off keeps them: the
		// auto-disable leaves them for the admin who switches it on (T124 #5),
		// so a rename of an auto-disabled webhook must not delete them.
		if (cur.Enabled && !row.Enabled) || teamMoved || in.URL != nil {
			if _, err := q.DeleteOpenOutboundDeliveries(ctx, dbq.DeleteOpenOutboundDeliveriesParams{OrgID: org, WebhookID: id}); err != nil {
				return fmt.Errorf("delete open deliveries: %w", err)
			}
		}
		return emitWebhook(ctx, q, org, p, "updated", row)
	})
	if err != nil {
		return WebhookView{}, err
	}
	return s.withCap(ctx, s.view(row), org)
}

// RotateSecret is POST /webhooks/{id}/rotate-secret: a new secret, the old one
// kept for WebhookSecretOverlap. The answer holds the new secret, once.
func (s *WebhookAdmin) RotateSecret(ctx context.Context, org, id uuid.UUID, p *auth.Principal) (WebhookCreated, error) {
	if s.keys == nil {
		return WebhookCreated{}, s.noKey()
	}
	secret, err := NewWebhookSecret()
	if err != nil {
		return WebhookCreated{}, fmt.Errorf("webhook secret: %w", err)
	}
	var row dbq.OutboundWebhook
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.GetOutboundWebhookForUpdate(ctx, dbq.GetOutboundWebhookForUpdateParams{OrgID: org, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return errWebhookNotFound
		}
		if err != nil {
			return fmt.Errorf("webhook: %w", err)
		}
		if cur.SealScope != webhookScope(org, id) {
			return httpx.Errorf(http.StatusConflict, httpx.CodeConflict,
				"the stored webhook cannot be opened with this server's key; enter it again")
		}
		arg := dbq.RotateOutboundWebhookSecretParams{OrgID: org, ID: id, UpdatedBy: &p.UserID,
			SecretEnc: s.keys.SealFor(platform.WebhookColSecret, cur.SealScope, []byte(secret))}
		// The secret rotated away from is the previous one; if it does not open
		// (another key) there is nothing to keep.
		if old, err := s.keys.OpenFor(platform.WebhookColSecret, cur.SealScope, cur.SecretEnc); err == nil {
			until := s.now().Add(WebhookSecretOverlap)
			arg.PrevEnc = s.keys.SealFor(platform.WebhookColSecretPrev, cur.SealScope, old)
			arg.PrevUntil = &until
		}
		if row, err = q.RotateOutboundWebhookSecret(ctx, arg); err != nil {
			return fmt.Errorf("rotate webhook secret: %w", err)
		}
		return emitWebhook(ctx, q, org, p, "rotated", row)
	})
	if err != nil {
		return WebhookCreated{}, err
	}
	return WebhookCreated{WebhookView: s.view(row), Secret: secret}, nil
}

// Delete is DELETE /webhooks/{id}: the webhook and its log go. A missing
// webhook is not an error and emits nothing.
func (s *WebhookAdmin) Delete(ctx context.Context, org, id uuid.UUID, p *auth.Principal) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.GetOutboundWebhookForUpdate(ctx, dbq.GetOutboundWebhookForUpdateParams{OrgID: org, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("webhook: %w", err)
		}
		if _, err := q.DeleteOutboundWebhook(ctx, dbq.DeleteOutboundWebhookParams{OrgID: org, ID: id}); err != nil {
			return fmt.Errorf("delete webhook: %w", err)
		}
		return emitWebhook(ctx, q, org, p, "deleted", cur)
	})
}

// Deliveries is GET /webhooks/{id}/deliveries: the log, newest first.
func (s *WebhookAdmin) Deliveries(ctx context.Context, org, id uuid.UUID, q WebhookDeliveryQuery) (WebhookDeliveryList, error) {
	if _, err := s.q.GetOutboundWebhook(ctx, dbq.GetOutboundWebhookParams{OrgID: org, ID: id}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return WebhookDeliveryList{}, errWebhookNotFound
		}
		return WebhookDeliveryList{}, fmt.Errorf("webhook: %w", err)
	}
	limit := q.Limit
	if limit <= 0 {
		limit = WebhookDeliveryDefaultLimit
	}
	limit = min(limit, WebhookDeliveryMaxLimit)
	arg := dbq.ListOutboundDeliveriesParams{OrgID: org, WebhookID: id, MaxRows: int32(limit + 1)}
	if q.State != "" {
		if !slices.Contains(webhookDeliveryStates, q.State) {
			return WebhookDeliveryList{}, httpx.Invalid("state must be one of %s", strings.Join(webhookDeliveryStates, ", "))
		}
		arg.State = &q.State
	}
	if q.Cursor != "" {
		at, bid, err := decodeDeliveryCursor(q.Cursor)
		if err != nil {
			return WebhookDeliveryList{}, httpx.Invalid("cursor is not valid")
		}
		arg.BeforeAt, arg.BeforeID = &at, &bid
	}
	rows, err := s.q.ListOutboundDeliveries(ctx, arg)
	if err != nil {
		return WebhookDeliveryList{}, fmt.Errorf("deliveries: %w", err)
	}
	out := WebhookDeliveryList{Items: make([]WebhookDeliveryView, 0, len(rows))}
	if len(rows) > limit { // one more than asked: there is a next page
		rows = rows[:limit]
		last := rows[limit-1]
		c := encodeDeliveryCursor(last.CreatedAt, last.ID)
		out.NextCursor = &c
	}
	for _, r := range rows {
		out.Items = append(out.Items, WebhookDeliveryView{ID: r.ID, EventSeq: r.EventSeq, EventType: r.EventType, State: r.State,
			SkipReason: r.SkipReason, Attempts: r.Attempts, NextAttemptAt: r.NextAttemptAt, LastStatus: r.LastStatus,
			LastError: r.LastError, CreatedAt: r.CreatedAt, SentAt: r.SentAt, RedeliveredAt: r.RedeliveredAt})
	}
	return out, nil
}

// WebhookDeliveryQuery is the read of the log: a page size, a state filter and
// the cursor of the page before (T124 #4).
type WebhookDeliveryQuery struct {
	Limit  int
	State  string
	Cursor string
}

var webhookDeliveryStates = []string{"pending", "sending", "sent", "skipped", "dead"}

// The cursor is the sort key of the last row: its creation time in
// microseconds (Postgres precision) and its id. It holds no secret.
func encodeDeliveryCursor(at time.Time, id uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(at.UnixMicro(), 10) + "." + id.String()))
}

func decodeDeliveryCursor(c string) (time.Time, uuid.UUID, error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	us, ids, ok := strings.Cut(string(raw), ".")
	if !ok {
		return time.Time{}, uuid.Nil, errors.New("cursor")
	}
	n, err := strconv.ParseInt(us, 10, 64)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	id, err := uuid.Parse(ids)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	return time.UnixMicro(n).UTC(), id, nil
}

// Redeliver is POST /webhooks/{id}/deliveries/{delivery}/redeliver: a dead or
// skipped delivery waits again with the same id; the sender sends it with its
// usual send-time checks (T124 #1). A delivery in another state is 409; so is
// a webhook that is switched off (it would only be skipped again).
func (s *WebhookAdmin) Redeliver(ctx context.Context, org, id, delivery uuid.UUID, p *auth.Principal) (WebhookDeliveryView, error) {
	var out WebhookDeliveryView
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		hook, err := q.GetOutboundWebhookForUpdate(ctx, dbq.GetOutboundWebhookForUpdateParams{OrgID: org, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return errWebhookNotFound
		}
		if err != nil {
			return fmt.Errorf("webhook: %w", err)
		}
		cur, err := q.GetOutboundDelivery(ctx, dbq.GetOutboundDeliveryParams{OrgID: org, WebhookID: id, ID: delivery})
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("delivery")
		}
		if err != nil {
			return fmt.Errorf("delivery: %w", err)
		}
		if cur.State != "dead" && cur.State != "skipped" {
			return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "only a dead or skipped delivery can be sent again")
		}
		if !hook.Enabled {
			return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "the webhook is switched off; switch it on first")
		}
		now := s.now()
		r, err := q.RedeliverOutboundDelivery(ctx, dbq.RedeliverOutboundDeliveryParams{OrgID: org, WebhookID: id, ID: delivery, Now: now})
		if errors.Is(err, pgx.ErrNoRows) { // changed between the two reads
			return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "only a dead or skipped delivery can be sent again")
		}
		if err != nil {
			return fmt.Errorf("redeliver: %w", err)
		}
		out = WebhookDeliveryView{ID: r.ID, EventSeq: r.EventSeq, EventType: r.EventType, State: r.State,
			SkipReason: r.SkipReason, Attempts: r.Attempts, NextAttemptAt: r.NextAttemptAt, LastStatus: r.LastStatus,
			LastError: r.LastError, CreatedAt: r.CreatedAt, SentAt: r.SentAt, RedeliveredAt: r.RedeliveredAt}
		return emitWebhook(ctx, q, org, p, "redelivered", hook)
	})
	return out, err
}

// actorOf is the principal's user id, or nil for the system (the sender).
func actorOf(p *auth.Principal) *uuid.UUID {
	if p == nil {
		return nil
	}
	return &p.UserID
}

// emitWebhook is the LAST statement of a write. The payload holds ids, a
// boolean and the resource types: no name, no URL, no host, no secret.
func emitWebhook(ctx context.Context, q *dbq.Queries, org uuid.UUID, p *auth.Principal, action string, row dbq.OutboundWebhook) error {
	_, err := events.Emit(ctx, q, org, events.Event{Type: events.WebhookUpdated, EntityType: "org", EntityID: org,
		ActorID: actorOf(p), Payload: map[string]any{"action": action, "webhookId": row.ID, "teamId": row.TeamID,
			"enabled": row.Enabled, "resources": append([]string{}, row.Resources...),
			"eventTypes": append([]string{}, row.EventTypes...)}},
		events.ScopeAdmin())
	return err
}

// Test is POST /webhooks/{id}/test: one signed "ping" delivered at once, not
// queued. A failure is 502 chat_send_failed with the fixed word.
func (s *WebhookAdmin) Test(ctx context.Context, org, id uuid.UUID) (ChatTestResult, error) {
	// The webhook first: a probe of an unknown id uses no token.
	row, err := s.q.GetOutboundWebhook(ctx, dbq.GetOutboundWebhookParams{OrgID: org, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return ChatTestResult{}, errWebhookNotFound
	}
	if err != nil {
		return ChatTestResult{}, fmt.Errorf("webhook: %w", err)
	}
	if err := s.testLimit.Take(org.String()); err != nil {
		return ChatTestResult{}, err
	}
	rawURL, err := openWebhookURL(s.keys, row)
	var secrets []string
	if err == nil {
		secrets, err = openWebhookSecrets(s.keys, row, s.now())
	}
	if err != nil {
		s.record(ctx, org, id, nil, ChatUnreadable)
		return ChatTestResult{}, httpx.Errorf(http.StatusConflict, httpx.CodeConflict,
			"the stored webhook cannot be opened with this server's key; enter it again")
	}
	now := s.now()
	delivery := uuid.New()
	body, err := json.Marshal(WebhookEnvelope{ID: delivery, Type: "ping", CreatedAt: now.UTC(), OrgID: org, TeamID: row.TeamID,
		Entity: WebhookEntity{Type: "webhook", ID: id}, Data: map[string]any{}})
	if err != nil {
		return ChatTestResult{}, fmt.Errorf("ping body: %w", err)
	}
	status, perr := s.poster.Post(ctx, rawURL, secrets, "ping", delivery, body, now)
	if perr != nil {
		word := ChatUnreachable
		var ce *ChatError
		if errors.As(perr, &ce) {
			word = ce.Word
		}
		s.record(ctx, org, id, &status, word)
		// The word and the status only: no URL, no reply.
		s.log.WarnContext(ctx, "webhook test delivery failed", "org_id", org, "webhook_id", id, "reason", word, "status", status)
		return ChatTestResult{}, httpx.Errorf(http.StatusBadGateway, httpx.CodeChatSendFailed, "the test delivery was not sent: %s", word)
	}
	s.record(ctx, org, id, &status, "")
	return ChatTestResult{OK: true}, nil
}

func (s *WebhookAdmin) record(ctx context.Context, org, id uuid.UUID, status *int, word string) {
	rctx, cancel := recordCtx(ctx)
	defer cancel()
	if err := recordWebhookResult(rctx, s.q, org, id, s.now(), status, word); err != nil {
		s.log.WarnContext(ctx, "webhook result not stored", "org_id", org, "webhook_id", id)
	}
}

// recordWebhookResult stores the outcome of a delivery on the webhook row:
// word "" is success. status is the HTTP status, nil or 0 for none.
func recordWebhookResult(ctx context.Context, q *dbq.Queries, org, id uuid.UUID, at time.Time, status *int, word string) error {
	arg := dbq.SetOutboundWebhookResultParams{OrgID: org, ID: id, Ok: word == "", At: at}
	if status != nil && *status > 0 {
		v := int32(*status)
		arg.LastStatus = &v
	}
	if word != "" {
		arg.LastError = &word
	}
	_, err := q.SetOutboundWebhookResult(ctx, arg)
	return err
}
