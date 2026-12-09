// Package emailchange changes a person's login email (LAUN-298,
// docs/internal/decisions-T88-profile-email-leave.md). The change needs BOTH
// a code mailed to the NEW address (typed by the logged-in person) AND an
// approval from a link mailed to the OLD address. A free address and a taken
// address get the same answer. Codes and tokens are stored only as hashes and
// are never logged, emitted or kept in an idempotency row.
package emailchange

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"devops/internal/audit"
	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/httpx"
	"devops/internal/login"
)

// Actions of the old-address link.
const (
	ActionApprove = "approve"
	ActionCancel  = "cancel"
	// ActionShow reads the pending change (the masked new address) after the
	// token is checked; it changes nothing.
	ActionShow = "show"
)

// Statuses of the answers.
const (
	StatusApplied        = "applied"
	StatusWaitingForOld  = "waiting_for_old_address"
	StatusApproved       = "approved"
	StatusCancelled      = "cancelled"
	StatusPending        = "pending"
	tokenBytes           = 32
	outcomeApplied       = "applied"
	outcomeCancelled     = "cancelled"
	outcomeConflict      = "conflict"
	durableRequestsCap   = 3
	staleRowAge          = 24 * time.Hour
	requestsWindow       = time.Hour
	defaultCodeTTL       = time.Hour
	defaultMaxAttempts   = 5
	defaultKeyTableSize  = 10000
	defaultPerUserPerHr  = 3
	defaultPerAddrPerHr  = 3
	defaultConfirmPerHr  = 10
	defaultOldClientPerH = 20
	defaultResendPerHr   = 3
)

var tokenLen = base64.RawURLEncoding.EncodedLen(tokenBytes)

// Options tune the Service. Zero values take the defaults.
type Options struct {
	// Floor is the least time each route takes. Zero: none (tests).
	Floor time.Duration
	// Pepper is AUTH_OTP_PEPPER, the HMAC key of stored codes.
	Pepper []byte
	// PublicBaseURL is the web app's origin, the base of the old-address link.
	PublicBaseURL string
	// Mailer sends the email. Nil: the feature is off (503).
	Mailer Mailer
	// SyncMail sends each email inside the request (tests only).
	SyncMail bool

	CodeTTL     time.Duration
	MaxAttempts int

	RequestsPerMinute, RequestBurst int // POST /me/email-change, global; 30, 10
	ConfirmPerMinute, ConfirmBurst  int // POST /me/email-change/confirm, global; 60, 20
	OldPerMinute, OldBurst          int // POST /email-change/old-address, global; 30, 10
	RequestsPerUserPerHour          int // 3
	RequestsPerAddressPerHour       int // 3
	ConfirmPerUserPerHour           int // 10
	OldPerClientPerHour             int // 20
	ResendPerUserPerHour            int // 3
	KeyTableSize                    int
	Now                             func() time.Time
}

func (o *Options) defaults() {
	def := func(v *int, d int) {
		if *v <= 0 {
			*v = d
		}
	}
	if o.CodeTTL <= 0 {
		o.CodeTTL = defaultCodeTTL
	}
	def(&o.MaxAttempts, defaultMaxAttempts)
	def(&o.RequestsPerMinute, 30)
	def(&o.RequestBurst, 10)
	def(&o.ConfirmPerMinute, 60)
	def(&o.ConfirmBurst, 20)
	def(&o.OldPerMinute, 30)
	def(&o.OldBurst, 10)
	def(&o.RequestsPerUserPerHour, defaultPerUserPerHr)
	def(&o.RequestsPerAddressPerHour, defaultPerAddrPerHr)
	def(&o.ConfirmPerUserPerHour, defaultConfirmPerHr)
	def(&o.OldPerClientPerHour, defaultOldClientPerH)
	def(&o.ResendPerUserPerHour, defaultResendPerHr)
	def(&o.KeyTableSize, defaultKeyTableSize)
	if o.Now == nil {
		o.Now = time.Now
	}
}

// Service runs email changes. It is safe for concurrent use.
type Service struct {
	pool *pgxpool.Pool
	log  *slog.Logger
	opts Options
	q    *queue // nil: no mailer

	requestLimit, confirmLimit, oldLimit *login.RouteLimit
	requestUser, requestAddr             *login.KeyLimit
	confirmUser, oldClient               *login.KeyLimit
	resendUser                           *login.KeyLimit
	dummySalt                            []byte
}

// New returns a Service. Call Run on a goroutine you own to send email.
func New(pool *pgxpool.Pool, log *slog.Logger, opts Options) *Service {
	opts.defaults()
	s := &Service{
		pool: pool, log: log, opts: opts,
		requestLimit: login.NewRouteLimit(opts.RequestsPerMinute, opts.RequestBurst, opts.Now),
		confirmLimit: login.NewRouteLimit(opts.ConfirmPerMinute, opts.ConfirmBurst, opts.Now),
		oldLimit:     login.NewRouteLimit(opts.OldPerMinute, opts.OldBurst, opts.Now),
		requestUser:  login.NewKeyLimit(opts.RequestsPerUserPerHour, time.Hour, opts.KeyTableSize, opts.Now),
		requestAddr:  login.NewKeyLimit(opts.RequestsPerAddressPerHour, time.Hour, opts.KeyTableSize, opts.Now),
		confirmUser:  login.NewKeyLimit(opts.ConfirmPerUserPerHour, time.Hour, opts.KeyTableSize, opts.Now),
		oldClient:    login.NewKeyLimit(opts.OldPerClientPerHour, time.Hour, opts.KeyTableSize, opts.Now),
		resendUser:   login.NewKeyLimit(opts.ResendPerUserPerHour, time.Hour, opts.KeyTableSize, opts.Now),
		dummySalt:    login.NewSalt(),
	}
	if opts.Mailer != nil {
		s.q = newQueue(opts.Mailer, log, 64)
	}
	return s
}

// Run sends queued email until ctx ends. main owns the goroutine.
func (s *Service) Run(ctx context.Context) {
	var jobs <-chan mailJob // nil without a mailer: that case never fires
	if s.q != nil {
		jobs = s.q.jobs
	}
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	purge := func() {
		if err := s.Purge(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "email-change purge failed", "err", err)
		}
	}
	purge()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			purge()
		case j := <-jobs:
			s.q.sendOne(ctx, j)
		}
	}
}

// Purge deletes every email-change row older than a day, in any state, so no typed
// address lives on (decisions-T88 #8). Closing a row already clears the address.
func (s *Service) Purge(ctx context.Context) error {
	if _, err := dbq.New(s.pool).PurgeEmailChanges(ctx, s.opts.Now().Add(-staleRowAge)); err != nil {
		return fmt.Errorf("purge email changes: %w", err)
	}
	return nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// MaskEmail hides the local part but its first character: j***@example.com.
func MaskEmail(addr string) string {
	local, domain, ok := strings.Cut(addr, "@")
	if !ok || local == "" {
		return "***"
	}
	r := []rune(local)
	return string(r[:1]) + "***@" + domain
}

// NoticeLeft tells a member, in a fixed text, that they left an org. A full
// queue or a mail switch that is off drops it quietly (decisions-T88 #20).
func (s *Service) NoticeLeft(ctx context.Context, to, orgSlug string) {
	if !s.mailReady() || to == "" {
		return
	}
	s.send(ctx, to, leftOrgMail(orgSlug))
}

// Pad sleeps until start+Floor (or ctx ends), so every answer takes at least Floor.
func (s *Service) Pad(ctx context.Context, start time.Time) {
	d := s.opts.Floor - time.Since(start)
	if d <= 0 {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// mailReady reports whether both addresses can be proved now: a working mail
// switch and a pepper of the minimum length (the login rule, decisions-T6a #3).
func (s *Service) mailReady() bool {
	return s.opts.Mailer != nil && s.opts.Mailer.Ready() && len(s.opts.Pepper) >= login.MinPepperLen
}

func (s *Service) send(ctx context.Context, to string, j mailJob) {
	if s.q == nil || to == "" {
		return
	}
	j.to = to
	if s.opts.SyncMail {
		s.q.sendOne(ctx, j)
		return
	}
	s.q.enqueue(j)
}

// The wire errors.
var (
	errUnavailable = httpx.Errorf(http.StatusServiceUnavailable, httpx.CodeLoginUnavailable,
		"changing the login email is not available on this server (no mail transport configured)")
	// ErrInvalidCode: a wrong, expired, used, locked or unknown code or link, not told apart.
	ErrInvalidCode = httpx.Errorf(http.StatusUnauthorized, httpx.CodeInvalidCode,
		"the code or link is wrong, expired or already used; start the change again")
	errBadEmail    = httpx.Invalid("email must be a valid email address")
	errBadCode     = httpx.Invalid("code must be %d digits", login.CodeLen)
	errBadAction   = httpx.Invalid("action must be \"approve\" or \"cancel\"")
	errUnproven    = httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "log in once with an emailed code before you change the login email")
	errAgentNoMail = httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "an agent has no login email")
)

// Status is the caller's open change (no secret).
type Status struct {
	Pending             bool       `json:"pending"`
	NewEmail            string     `json:"newEmail,omitempty"`
	ExpiresAt           *time.Time `json:"expiresAt,omitempty"`
	NewAddressConfirmed bool       `json:"newAddressConfirmed,omitempty"`
	OldAddressApproved  bool       `json:"oldAddressApproved,omitempty"`
}

// CreateRequest is the body of POST /me/email-change.
type CreateRequest struct {
	Email string `json:"email"`
}

// ConfirmRequest is the body of POST /me/email-change/confirm.
type ConfirmRequest struct {
	Code string `json:"code"`
}

// ConfirmResponse is the answer of the confirm route.
type ConfirmResponse struct {
	Status string `json:"status"`
}

// DecideRequest is the body of POST /email-change/old-address.
type DecideRequest struct {
	Token  string `json:"token"`
	Action string `json:"action"`
}

// DecideResponse is the answer of the old-address route.
type DecideResponse struct {
	Status string `json:"status"`
	// NewEmailMasked is the new address with its local part masked (j***@example.com),
	// only for action show.
	NewEmailMasked string `json:"newEmailMasked,omitempty"`
}

// Status reads the caller's open change.
func (s *Service) Status(ctx context.Context, userID uuid.UUID) (Status, error) {
	row, err := dbq.New(s.pool).GetOpenEmailChange(ctx, dbq.GetOpenEmailChangeParams{UserID: userID, ExpiresAt: s.opts.Now()})
	if errors.Is(err, pgx.ErrNoRows) {
		return Status{}, nil
	}
	if err != nil {
		return Status{}, fmt.Errorf("read email change: %w", err)
	}
	exp := row.ExpiresAt
	return Status{Pending: true, NewEmail: deref(row.NewEmail), ExpiresAt: &exp,
		NewAddressConfirmed: row.NewConfirmedAt != nil, OldAddressApproved: row.OldApprovedAt != nil}, nil
}

// Request starts a change. The answer (nil) is the same for a free address, a
// taken address, the caller's own address and a durable cap (decisions-T88 #6).
func (s *Service) Request(ctx context.Context, p *auth.Principal, rawEmail string) error {
	if !s.mailReady() {
		return errUnavailable
	}
	email, err := login.NormalizeEmail(rawEmail)
	if err != nil {
		return errBadEmail
	}
	// Narrow limits first, then the shared bucket (decisions-T12 #9). The address
	// limit counts EVERY address, free or taken, so a 429 says nothing.
	if err := s.requestUser.TakeThen(p.UserID.String(), func() error {
		return s.requestAddr.TakeThen(email, s.requestLimit.Take)
	}); err != nil {
		return err
	}
	q := dbq.New(s.pool)
	u, err := q.GetUserForEmailChange(ctx, p.UserID)
	if err != nil {
		return fmt.Errorf("read user: %w", err)
	}
	if u.IsAgent || u.Email == nil {
		return errAgentNoMail
	}
	if u.EmailUnproven {
		return errUnproven
	}
	taken, err := q.EmailTakenForChange(ctx, email)
	if err != nil {
		return fmt.Errorf("check address: %w", err)
	}
	code, err := login.NewCode()
	if err != nil {
		return err
	}
	token, err := newToken()
	if err != nil {
		return err
	}
	salt := login.NewSalt()
	issued := false
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		issued = false
		q := dbq.New(tx)
		if _, err := q.LockUserForLogin(ctx, p.UserID); err != nil {
			return fmt.Errorf("lock user: %w", err)
		}
		now := s.opts.Now()
		if err := q.DeleteEmailChangesBefore(ctx, dbq.DeleteEmailChangesBeforeParams{UserID: p.UserID, CreatedAt: now.Add(-staleRowAge)}); err != nil {
			return fmt.Errorf("delete old email changes: %w", err)
		}
		n, err := q.CountEmailChangesSince(ctx, dbq.CountEmailChangesSinceParams{UserID: p.UserID, CreatedAt: now.Add(-requestsWindow)})
		if err != nil {
			return fmt.Errorf("count email changes: %w", err)
		}
		if n >= durableRequestsCap {
			return nil // the durable cap: 202 and nothing sent (decisions-T88 #10)
		}
		if err := q.CloseOpenEmailChanges(ctx, dbq.CloseOpenEmailChangesParams{UserID: p.UserID, ClosedAt: &now}); err != nil {
			return fmt.Errorf("close open email change: %w", err)
		}
		if _, err := q.InsertEmailChange(ctx, dbq.InsertEmailChangeParams{
			UserID: p.UserID, NewEmail: &email, CodeSalt: salt, CodeHash: login.HashCode(s.opts.Pepper, salt, code),
			OldTokenHash: hashToken(token), CreatedAt: now, ExpiresAt: now.Add(s.opts.CodeTTL),
		}); err != nil {
			return fmt.Errorf("insert email change: %w", err)
		}
		issued = true
		return nil
	})
	if err != nil {
		return err
	}
	if !issued {
		return nil
	}
	s.log.InfoContext(ctx, "audit: email change requested", "actor", p.Username, "via", p.TokenKind)
	s.send(ctx, *u.Email, oldAddressNoticeMail(s.opts.PublicBaseURL, token, MaskEmail(email)))
	if taken {
		// The row holds a code that nobody gets, so a taken address behaves like a
		// free one for the caller (decisions-T88 #6).
		s.send(ctx, email, takenAddressMail())
	} else {
		s.send(ctx, email, newAddressCodeMail(code))
	}
	return nil
}

// applied holds what the mails after an apply need.
type applied struct {
	oldEmail, newEmail string
}

// applyTx makes the change in the caller's transaction (the user lock is held):
// the address, the other login sessions, the open login codes and the row. A
// clash on the unique index closes the row as a conflict instead (ok false).
func (s *Service) applyTx(ctx context.Context, tx pgx.Tx, userID, changeID uuid.UUID, newEmail string, keep *uuid.UUID, now time.Time, via string) (a applied, ok bool, err error) {
	q := dbq.New(tx)
	u, err := q.GetUserForEmailChange(ctx, userID)
	if err != nil {
		return applied{}, false, fmt.Errorf("read user: %w", err)
	}
	sp, err := tx.Begin(ctx) // a savepoint: a unique violation must not abort the transaction
	if err != nil {
		return applied{}, false, fmt.Errorf("savepoint: %w", err)
	}
	n, err := dbq.New(sp).SetUserEmail(ctx, dbq.SetUserEmailParams{ID: userID, Email: &newEmail})
	if err != nil {
		_ = sp.Rollback(ctx)
		if database.IsPgCode(err, database.CodeUniqueViolation) {
			conflict := outcomeConflict
			if err := q.CloseEmailChange(ctx, dbq.CloseEmailChangeParams{ID: changeID, ClosedAt: &now, Outcome: &conflict}); err != nil {
				return applied{}, false, fmt.Errorf("close email change: %w", err)
			}
			return applied{}, false, nil
		}
		return applied{}, false, fmt.Errorf("set email: %w", err)
	}
	if err := sp.Commit(ctx); err != nil {
		return applied{}, false, fmt.Errorf("release savepoint: %w", err)
	}
	if n != 1 {
		return applied{}, false, fmt.Errorf("set email: %d rows", n)
	}
	if _, err := q.RevokeLoginSessionsExcept(ctx, dbq.RevokeLoginSessionsExceptParams{UserID: userID, Keep: keep}); err != nil {
		return applied{}, false, fmt.Errorf("revoke other sessions: %w", err)
	}
	if err := q.CloseLiveLoginCodes(ctx, dbq.CloseLiveLoginCodesParams{UserID: userID, ConsumedAt: &now}); err != nil {
		return applied{}, false, fmt.Errorf("close login codes: %w", err)
	}
	oc := outcomeApplied
	if err := q.CloseEmailChange(ctx, dbq.CloseEmailChangeParams{ID: changeID, ClosedAt: &now, Outcome: &oc}); err != nil {
		return applied{}, false, fmt.Errorf("close email change: %w", err)
	}
	// One `user.email_changed` row for each org of the person, in this
	// transaction (decisions-T126 #7): ids and the word `changed`, never an address.
	if err := audit.WriteForUserOrgs(ctx, q, userID, audit.Entry{Action: audit.UserEmailChanged, ActorID: &userID, Via: via,
		SubjectType: audit.SubjectUser, SubjectID: &userID, Detail: audit.DetailChanged}); err != nil {
		return applied{}, false, fmt.Errorf("audit: %w", err)
	}
	old := ""
	if u.Email != nil {
		old = *u.Email
	}
	return applied{oldEmail: old, newEmail: newEmail}, true, nil
}

func (s *Service) sendApplied(ctx context.Context, a applied) {
	s.send(ctx, a.oldEmail, appliedOldMail())
	s.send(ctx, a.newEmail, appliedNewMail(s.opts.PublicBaseURL))
}

// Confirm checks the code from the NEW address. When the old address already
// approved, it applies the change.
func (s *Service) Confirm(ctx context.Context, p *auth.Principal, code string) (ConfirmResponse, error) {
	if !s.mailReady() {
		return ConfirmResponse{}, errUnavailable
	}
	if !login.ValidCodeFormat(code) {
		return ConfirmResponse{}, errBadCode
	}
	if err := s.confirmUser.TakeThen(p.UserID.String(), s.confirmLimit.Take); err != nil {
		return ConfirmResponse{}, err
	}
	var (
		out ConfirmResponse
		a   applied
		ok  bool
	)
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		out, a, ok = ConfirmResponse{}, applied{}, false
		q := dbq.New(tx)
		if _, err := q.LockUserForLogin(ctx, p.UserID); err != nil {
			return fmt.Errorf("lock user: %w", err)
		}
		now := s.opts.Now()
		row, err := q.GetOpenEmailChangeForUpdate(ctx, p.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			_ = login.CodeMatches(s.opts.Pepper, s.dummySalt, make([]byte, sha256.Size), code) // same work as a real check
			return nil
		}
		if err != nil {
			return fmt.Errorf("read email change: %w", err)
		}
		if int(row.Attempts) >= s.opts.MaxAttempts || !now.Before(row.ExpiresAt) || row.NewConfirmedAt != nil {
			return nil // locked, expired or used: even the right code fails
		}
		if !login.CodeMatches(s.opts.Pepper, row.CodeSalt, row.CodeHash, code) {
			// Committed with the 401 (fn returns nil), so the count sticks.
			if _, err := q.RecordFailedEmailChangeAttempt(ctx, row.ID); err != nil {
				return fmt.Errorf("record attempt: %w", err)
			}
			return nil
		}
		if err := q.MarkEmailChangeNewConfirmed(ctx, dbq.MarkEmailChangeNewConfirmedParams{ID: row.ID, NewConfirmedAt: &now, ConfirmedSessionID: &p.TokenID}); err != nil {
			return fmt.Errorf("mark confirmed: %w", err)
		}
		if row.OldApprovedAt == nil {
			out, ok = ConfirmResponse{Status: StatusWaitingForOld}, true
			return nil
		}
		a, ok, err = s.applyTx(ctx, tx, p.UserID, row.ID, deref(row.NewEmail), &p.TokenID, now, audit.ViaFromKind(p.TokenKind))
		if err != nil {
			return err
		}
		if ok {
			out = ConfirmResponse{Status: StatusApplied}
		}
		return nil
	})
	if err != nil {
		return ConfirmResponse{}, err
	}
	if !ok {
		return ConfirmResponse{}, ErrInvalidCode
	}
	s.log.InfoContext(ctx, "audit: email change confirmed", "actor", p.Username, "via", p.TokenKind, "status", out.Status)
	if out.Status == StatusApplied {
		s.sendApplied(ctx, a)
	}
	return out, nil
}

// Resend mails a fresh old-address link for the caller's open change (decisions
// T88 #23, LAUN-368). The new token replaces the old one, so the earlier link
// stops working; the expiry does not move. The answer (nil) is the same with no
// open change, an expired or locked one, or one the old address approved: the
// caller learns only about their own state, and nothing else is told.
func (s *Service) Resend(ctx context.Context, p *auth.Principal) error {
	if !s.mailReady() {
		return errUnavailable
	}
	if err := s.resendUser.TakeThen(p.UserID.String(), s.requestLimit.Take); err != nil {
		return err
	}
	token, err := newToken()
	if err != nil {
		return err
	}
	var masked, to string
	sent := false
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		masked, to, sent = "", "", false
		q := dbq.New(tx)
		if _, err := q.LockUserForLogin(ctx, p.UserID); err != nil {
			return fmt.Errorf("lock user: %w", err)
		}
		row, err := q.GetOpenEmailChangeForUpdate(ctx, p.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read email change: %w", err)
		}
		if !s.opts.Now().Before(row.ExpiresAt) || row.OldApprovedAt != nil || int(row.Attempts) >= s.opts.MaxAttempts {
			return nil
		}
		u, err := q.GetUserForEmailChange(ctx, p.UserID)
		if err != nil {
			return fmt.Errorf("read user: %w", err)
		}
		if u.Email == nil {
			return nil
		}
		n, err := q.ReplaceEmailChangeToken(ctx, dbq.ReplaceEmailChangeTokenParams{ID: row.ID, OldTokenHash: hashToken(token)})
		if err != nil {
			return fmt.Errorf("replace token: %w", err)
		}
		if n != 1 {
			return nil
		}
		masked, to, sent = MaskEmail(deref(row.NewEmail)), *u.Email, true
		return nil
	})
	if err != nil {
		return err
	}
	if sent {
		s.log.InfoContext(ctx, "audit: email change link resent", "actor", p.Username, "via", p.TokenKind)
		s.send(ctx, to, oldAddressNoticeMail(s.opts.PublicBaseURL, token, masked))
	}
	return nil
}

// Cancel closes the caller's open change. A repeat does nothing.
func (s *Service) Cancel(ctx context.Context, p *auth.Principal) error {
	cancelled := false
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		cancelled = false
		q := dbq.New(tx)
		if _, err := q.LockUserForLogin(ctx, p.UserID); err != nil {
			return fmt.Errorf("lock user: %w", err)
		}
		row, err := q.GetOpenEmailChangeForUpdate(ctx, p.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read email change: %w", err)
		}
		now := s.opts.Now()
		oc := outcomeCancelled
		if err := q.CloseEmailChange(ctx, dbq.CloseEmailChangeParams{ID: row.ID, ClosedAt: &now, Outcome: &oc}); err != nil {
			return fmt.Errorf("close email change: %w", err)
		}
		cancelled = true
		return nil
	})
	if err != nil {
		return err
	}
	if cancelled {
		s.log.InfoContext(ctx, "audit: email change cancelled", "actor", p.Username, "via", p.TokenKind, "by", "app")
	}
	return nil
}

// Decide is the public old-address link: approve or cancel. Every failure is the
// same 401 invalid_code. clientKey is the per-client limiter key ("" when unknown).
func (s *Service) Decide(ctx context.Context, clientKey string, in DecideRequest) (DecideResponse, error) {
	if in.Action != ActionApprove && in.Action != ActionCancel && in.Action != ActionShow {
		return DecideResponse{}, errBadAction
	}
	global := s.oldLimit.Take
	limited := global
	if clientKey != "" {
		limited = func() error { return s.oldClient.TakeThen(clientKey, global) }
	}
	if err := limited(); err != nil {
		return DecideResponse{}, err
	}
	if len(in.Token) != tokenLen {
		return DecideResponse{}, ErrInvalidCode
	}
	if b, err := base64.RawURLEncoding.DecodeString(in.Token); err != nil || len(b) != tokenBytes {
		return DecideResponse{}, ErrInvalidCode
	}
	h := hashToken(in.Token)
	owner, err := dbq.New(s.pool).GetEmailChangeUserByToken(ctx, h)
	if errors.Is(err, pgx.ErrNoRows) {
		return DecideResponse{}, ErrInvalidCode
	}
	if err != nil {
		return DecideResponse{}, fmt.Errorf("find email change: %w", err)
	}
	var (
		out     DecideResponse
		a       applied
		revoked int64
		valid   bool
	)
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		out, a, revoked, valid = DecideResponse{}, applied{}, 0, false
		q := dbq.New(tx)
		// Lock order: the user, then the row (as Request and Confirm).
		if _, err := q.LockUserForLogin(ctx, owner); err != nil {
			return fmt.Errorf("lock user: %w", err)
		}
		row, err := q.GetEmailChangeByTokenForUpdate(ctx, h)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read email change: %w", err)
		}
		now := s.opts.Now()
		if row.ClosedAt != nil || !now.Before(row.ExpiresAt) || row.UserID != owner {
			return nil
		}
		valid = true
		if in.Action == ActionShow {
			out = DecideResponse{Status: StatusPending, NewEmailMasked: MaskEmail(deref(row.NewEmail))}
			return nil
		}
		if in.Action == ActionCancel {
			oc := outcomeCancelled
			if err := q.CloseEmailChange(ctx, dbq.CloseEmailChangeParams{ID: row.ID, ClosedAt: &now, Outcome: &oc}); err != nil {
				return fmt.Errorf("close email change: %w", err)
			}
			// "This was not me": a thief's session ends too (decisions-T88 #13).
			if revoked, err = q.RevokeLoginSessionsExcept(ctx, dbq.RevokeLoginSessionsExceptParams{UserID: owner}); err != nil {
				return fmt.Errorf("revoke sessions: %w", err)
			}
			out = DecideResponse{Status: StatusCancelled}
			return nil
		}
		if row.OldApprovedAt == nil {
			if err := q.MarkEmailChangeOldApproved(ctx, dbq.MarkEmailChangeOldApprovedParams{ID: row.ID, OldApprovedAt: &now}); err != nil {
				return fmt.Errorf("mark approved: %w", err)
			}
		}
		out = DecideResponse{Status: StatusApproved}
		if row.NewConfirmedAt == nil {
			return nil
		}
		var ok bool
		a, ok, err = s.applyTx(ctx, tx, owner, row.ID, deref(row.NewEmail), row.ConfirmedSessionID, now, audit.ViaSystem)
		if err != nil {
			return err
		}
		if ok {
			out = DecideResponse{Status: StatusApplied}
		}
		return nil
	})
	if err != nil {
		return DecideResponse{}, err
	}
	if !valid {
		return DecideResponse{}, ErrInvalidCode
	}
	switch out.Status {
	case StatusCancelled:
		s.log.InfoContext(ctx, "audit: email change cancelled", "by", "old_address", "sessions_revoked", revoked)
	case StatusApplied:
		s.log.InfoContext(ctx, "audit: email change applied", "by", "old_address")
		s.sendApplied(ctx, a)
	case StatusPending:
		// show: no state changed, nothing to log
	default:
		s.log.InfoContext(ctx, "audit: email change approved", "by", "old_address")
	}
	return out, nil
}

// newToken is 32 bytes from crypto/rand, base64url without padding (43
// characters, safe in a URL fragment).
func newToken() (string, error) {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// hashToken is the stored form of a token. No pepper: 256 random bits cannot be
// guessed from the hash (the setup link rule, decisions-T8 #4).
func hashToken(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}
