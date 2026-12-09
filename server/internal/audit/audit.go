// Package audit is the audit log (LAUN-321, docs/internal/decisions-T89-audit-log.md):
// a durable, admin-visible record of security and admin actions.
//
// A row holds ids and fixed words only. The table CHECKs refuse free text, and
// the insert has no argument for a caller address, a User-Agent, a name, a
// count or a secret. Record is best effort: a failed insert is logged (a fixed
// word and the action) and never fails the request. The table is append-only
// (a trigger); only Prune deletes, under its own transaction setting.
package audit

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/httpx"
)

// Actions written to audit_log (decisions-T89 #1).
const (
	LoginSucceeded       = "login.succeeded"
	SessionRevoked       = "session.revoked"
	SessionRevokedOthers = "session.revoked_others"
	TokenCreated         = "token.created"
	TokenRevoked         = "token.revoked"
	AgentCreated         = "agent.created"
	AgentDeleted         = "agent.deleted"
	AgentUpdated         = "agent.updated"
	InviteCreated        = "invite.created"
	InviteRevoked        = "invite.revoked"
	InviteAccepted       = "invite.accepted"
	SignupApproved       = "signup.approved"
	SignupRejected       = "signup.rejected"
	MemberRemoved        = "member.removed"
	MemberRoleChanged    = "member.role_changed"
	MemberLeft           = "member.left"
	UserEmailChanged     = "user.email_changed"
	RetentionChanged     = "audit.retention_changed"
	SignupsPurged        = "signup.purged"

	// Install level (org id NULL).
	PlatformAdminAdded    = "platform_admin.added"
	PlatformAdminRemoved  = "platform_admin.removed"
	PlatformSettingsSaved = "platform_settings.updated"
	MoveExportStarted     = "move.export_started"
	MoveRestored          = "move.restored"
)

// FeedTypes are the change-feed event types the org read takes from events
// (type, entity, actor and time, never the payload). The list equals the
// literal in db/queries/audit.sql and in migration 0180 (a test keeps them
// equal).
var FeedTypes = []string{
	"org.updated", "team.created", "team.updated", "team.deleted",
	"member.access_changed", "chat_service.updated", "push.updated",
	"agent_guidance.updated", "git_identity.removed",
}

// orgActions and installActions are the stored action words.
var orgActions = []string{LoginSucceeded, SessionRevoked, SessionRevokedOthers, TokenCreated, TokenRevoked,
	AgentCreated, AgentDeleted, AgentUpdated, InviteCreated, InviteRevoked, InviteAccepted, SignupApproved, SignupRejected,
	MemberRemoved, MemberRoleChanged, MemberLeft, UserEmailChanged, RetentionChanged, SignupsPurged}

var installActions = []string{PlatformAdminAdded, PlatformAdminRemoved, PlatformSettingsSaved, MoveExportStarted, MoveRestored}

// Org-visible and install-visible action words, for the action filter.
func orgFilterActions() []string     { return slices.Concat(orgActions, FeedTypes) }
func installFilterActions() []string { return slices.Concat(installActions, []string{"backup."}) }

// Via words: the kind of token that acted.
const (
	ViaSession = "session"
	ViaPAT     = "pat"
	ViaNative  = "native"
	ViaSystem  = "system"
	// ViaCLI is a `server` command run on the host: no actor (decisions-T126 #2).
	ViaCLI = "cli"
)

// Subject types.
const (
	SubjectUser          = "user"
	SubjectToken         = "token"
	SubjectSession       = "session"
	SubjectInvite        = "invite"
	SubjectSignup        = "signup"
	SubjectOrg           = "org"
	SubjectBackupDest    = "backup_destination"
	DetailSelf           = "self"
	DetailOther          = "other"
	DetailWeb            = "web"
	DetailNative         = "native"
	DetailAccountDeleted = "account_deleted"
	DetailChanged        = "changed"
	// agent.updated says what changed (decisions-T47 #11).
	DetailRenamed     = "renamed"
	DetailDeactivated = "deactivated"
	DetailReactivated = "reactivated"
	// A purge says how many with a size word, never the number (decisions-T126 #4).
	DetailFew  = "few"
	DetailMany = "many"
	// ManyThreshold is the least count that is "many".
	ManyThreshold = 10
)

// Retention bounds (decisions-T89 #15).
const (
	DefaultRetentionDays = 365
	MinRetentionDays     = 30
	MaxRetentionDays     = 3650
	pruneBatch           = 5000
)

// Entry is one row to write. OrgID nil is an install-level row.
type Entry struct {
	OrgID       *uuid.UUID
	Action      string
	ActorID     *uuid.UUID
	Via         string
	SubjectType string
	SubjectID   *uuid.UUID
	Detail      string
}

// Service reads and writes the audit log.
type Service struct {
	pool *pgxpool.Pool
	q    *dbq.Queries
	log  *slog.Logger
	now  func() time.Time
}

// New makes a Service. now is the injected clock (nil: time.Now).
func New(pool *pgxpool.Pool, log *slog.Logger, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{pool: pool, q: dbq.New(pool), log: log, now: now}
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func entryParams(e Entry) dbq.InsertAuditLogParams {
	if e.Via == "" {
		e.Via = ViaSystem
	}
	return dbq.InsertAuditLogParams{OrgID: e.OrgID, Action: e.Action, ActorID: e.ActorID, Via: e.Via,
		SubjectType: nilIfEmpty(e.SubjectType), SubjectID: e.SubjectID, Detail: nilIfEmpty(e.Detail)}
}

// Write inserts one row with q, which may be a transaction's Queries: the row
// then commits or rolls back with the action (decisions-T89 #6). It returns the
// error; the caller decides.
func Write(ctx context.Context, q *dbq.Queries, e Entry) error {
	return q.InsertAuditLog(ctx, entryParams(e))
}

// WriteForUserOrgs writes e once for each org the person belongs to, with q
// (a transaction's Queries or the pool's). e.OrgID is set here.
func WriteForUserOrgs(ctx context.Context, q *dbq.Queries, userID uuid.UUID, e Entry) error {
	ids, err := q.ListUserOrgIDs(ctx, userID)
	if err != nil {
		return fmt.Errorf("list user orgs: %w", err)
	}
	for _, id := range ids {
		e.OrgID = &id
		if err := Write(ctx, q, e); err != nil {
			return err
		}
	}
	return nil
}

// ViaFromKind is the fixed via word of an api_tokens kind.
func ViaFromKind(kind string) string {
	switch kind {
	case "session":
		return ViaSession
	case "native":
		return ViaNative
	default:
		return ViaPAT
	}
}

// Record writes one row after the action has committed. It never returns an
// error: a failure is logged with the action word only (no id, no name) and the
// caller goes on. The most sensitive actions use Write inside their transaction
// instead.
func (s *Service) Record(ctx context.Context, e Entry) {
	if s == nil {
		return
	}
	if err := Write(context.WithoutCancel(ctx), s.q, e); err != nil {
		s.log.ErrorContext(ctx, "audit insert failed", "action", e.Action)
	}
}

// RecordForUserOrgs is Record for every org of the person (a login or a
// session revoke belongs to the person, not to one org).
func (s *Service) RecordForUserOrgs(ctx context.Context, userID uuid.UUID, e Entry) {
	if s == nil {
		return
	}
	if err := WriteForUserOrgs(context.WithoutCancel(ctx), s.q, userID, e); err != nil {
		s.log.ErrorContext(ctx, "audit insert failed", "action", e.Action)
	}
}

// Item is one row of the answer.
type Item struct {
	ID            string     `json:"id"`
	Action        string     `json:"action"`
	ActorID       *uuid.UUID `json:"actorId"`
	ActorUsername *string    `json:"actorUsername"`
	ActorName     *string    `json:"actorName"`
	Via           string     `json:"via"`
	SubjectType   *string    `json:"subjectType"`
	SubjectID     *uuid.UUID `json:"subjectId"`
	Detail        *string    `json:"detail"`
	At            time.Time  `json:"at"`
	key           string
}

// Filter is the query of a list.
type Filter struct {
	ActorID *uuid.UUID
	Action  string
	From    *time.Time
	To      *time.Time
	Limit   int
	Cursor  string
}

// Page is the answer of a list.
type Page struct {
	Items      []Item  `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

const defaultLimit, maxLimit = 50, 200

func (f *Filter) check(valid []string) error {
	if f.Action != "" && !slices.Contains(valid, f.Action) && !(strings.HasPrefix(f.Action, "backup.") && slices.Contains(valid, "backup.")) {
		return httpx.Invalid("action is not an audit action")
	}
	if f.Limit == 0 {
		f.Limit = defaultLimit
	}
	if f.Limit < 1 || f.Limit > maxLimit {
		return httpx.Invalid("limit must be 1 to %d", maxLimit)
	}
	if f.From != nil && f.To != nil && !f.To.After(*f.From) {
		return httpx.Invalid("to must be after from")
	}
	return nil
}

// cursor is "<unix micro>.<key>" in base64url: opaque to the caller.
func encodeCursor(it Item) string {
	return base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d|%s", it.At.UnixMicro(), it.key)))
}

var cursorKeyRe = regexp.MustCompile(`^(?:[ab][0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|e[0-9]{20})$`)

// Cursor times are microseconds between the years 2000 and 9000.
const (
	minCursorMicro = 946684800 * 1_000_000
	maxCursorMicro = 221_000_000_000 * 1_000_000
)

var errCursor = httpx.Invalid("cursor is not valid")

// decodeCursor parses strictly: "<microseconds>|<key>" and nothing else (no
// sign, no trailing text, no NUL), a time in range and a key of a known shape.
func decodeCursor(c string) (*time.Time, *string, error) {
	if c == "" {
		return nil, nil, nil
	}
	if len(c) > 200 {
		return nil, nil, errCursor
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(c)
	if err != nil {
		return nil, nil, errCursor
	}
	at, key, ok := strings.Cut(string(b), "|")
	if !ok || !cursorKeyRe.MatchString(key) || at == "" || len(at) > 17 || (len(at) > 1 && at[0] == '0') {
		return nil, nil, errCursor
	}
	for _, r := range at {
		if r < '0' || r > '9' {
			return nil, nil, errCursor
		}
	}
	us, err := strconv.ParseInt(at, 10, 64)
	if err != nil || us < minCursorMicro || us > maxCursorMicro {
		return nil, nil, errCursor
	}
	t := time.UnixMicro(us).UTC()
	return &t, &key, nil
}

// Settings is the retention setting of an org. RetentionDays is the value the
// read and the prune use now. A lowered value waits LowerDelay: PendingDays and
// PendingEffectiveAt say what it will be and when (both null when none).
type Settings struct {
	RetentionDays      int        `json:"retentionDays"`
	PendingDays        *int       `json:"pendingDays"`
	PendingEffectiveAt *time.Time `json:"pendingEffectiveAt"`
}

// LowerDelay is how long a LOWERED retention waits before it takes effect
// (decisions-T89 #15): a stolen admin session cannot shorten the log and have
// the job delete the evidence in the same hour.
const LowerDelay = 7 * 24 * time.Hour

// settingsOf reads the row as of now: a pending value whose time has come is
// the effective one.
func settingsOf(days int32, pending *int32, at *time.Time, now time.Time) Settings {
	st := Settings{RetentionDays: int(days)}
	if pending == nil || at == nil {
		return st
	}
	if !at.After(now) {
		st.RetentionDays = int(*pending)
		return st
	}
	d := int(*pending)
	st.PendingDays, st.PendingEffectiveAt = &d, at
	return st
}

// Settings returns the org's setting as of now.
func (s *Service) Settings(ctx context.Context, orgID uuid.UUID) (Settings, error) {
	r, err := s.q.GetAuditRetention(ctx, orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Settings{RetentionDays: DefaultRetentionDays}, nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("read audit retention: %w", err)
	}
	return settingsOf(r.RetentionDays, r.PendingDays, r.PendingEffectiveAt, s.now()), nil
}

// Retention returns the days in force now.
func (s *Service) Retention(ctx context.Context, orgID uuid.UUID) (int, error) {
	st, err := s.Settings(ctx, orgID)
	return st.RetentionDays, err
}

// bucket names a retention as a fixed word: the least of a few steps that is
// not below it (never the number itself).
func bucket(days int) string {
	for _, b := range []int{30, 90, 180, 365, 730} {
		if days <= b {
			return fmt.Sprintf("d%d", b)
		}
	}
	return "d3650"
}

// SetRetention sets the org's retention in one transaction with its audit row.
// A value above the one in force applies at once; a lower one is pending for
// LowerDelay (the old value stays in force until then); an equal one clears a
// pending change. The row's detail holds fixed buckets: raised_d365_to_d730,
// lowered_d365_to_d30. Nothing changes when the value is already in force and
// nothing is pending.
func (s *Service) SetRetention(ctx context.Context, orgID, actor uuid.UUID, via string, days int) (Settings, error) {
	if days < MinRetentionDays || days > MaxRetentionDays {
		return Settings{}, httpx.Invalid("retentionDays must be %d to %d", MinRetentionDays, MaxRetentionDays)
	}
	now := s.now()
	var out Settings
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur := Settings{RetentionDays: DefaultRetentionDays}
		hadPending := false
		if r, err := q.LockAuditRetention(ctx, orgID); err == nil {
			cur = settingsOf(r.RetentionDays, r.PendingDays, r.PendingEffectiveAt, now)
			hadPending = r.PendingDays != nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("lock audit retention: %w", err)
		}
		inForce := cur.RetentionDays
		var verb string
		up := dbq.UpsertAuditRetentionParams{OrgID: orgID, UpdatedAt: now}
		switch {
		case days == inForce:
			if !hadPending && cur.PendingDays == nil {
				out = cur
				return nil
			}
			up.RetentionDays = int32(inForce)
			verb = "kept"
		case days > inForce:
			up.RetentionDays = int32(days)
			verb = "raised"
		default:
			up.RetentionDays = int32(inForce)
			pd, at := int32(days), now.Add(LowerDelay)
			up.PendingDays, up.PendingEffectiveAt = &pd, &at
			verb = "lowered"
		}
		if err := q.UpsertAuditRetention(ctx, up); err != nil {
			return fmt.Errorf("write audit retention: %w", err)
		}
		out = settingsOf(up.RetentionDays, up.PendingDays, up.PendingEffectiveAt, now)
		return Write(ctx, q, Entry{OrgID: &orgID, Action: RetentionChanged, ActorID: &actor, Via: via, SubjectType: SubjectOrg,
			SubjectID: &orgID, Detail: fmt.Sprintf("%s_%s_to_%s", verb, bucket(inForce), bucket(days))})
	})
	return out, err
}

// ListOrg reads one org's log for an org admin (the caller checked the role).
func (s *Service) ListOrg(ctx context.Context, orgID uuid.UUID, f Filter) (Page, error) {
	if err := f.check(orgFilterActions()); err != nil {
		return Page{}, err
	}
	days, err := s.Retention(ctx, orgID)
	if err != nil {
		return Page{}, err
	}
	cutoff := s.now().AddDate(0, 0, -days)
	curAt, curKey, err := decodeCursor(f.Cursor)
	if err != nil {
		return Page{}, err
	}
	act := nilIfEmpty(f.Action)
	lim := int32(f.Limit + 1)
	rows, err := s.q.ListAuditRows(ctx, dbq.ListAuditRowsParams{OrgID: &orgID, Cutoff: cutoff, ActorID: f.ActorID, Action: act,
		FromAt: f.From, ToAt: f.To, CursorAt: curAt, CursorKey: curKey, RowLimit: lim})
	if err != nil {
		return Page{}, fmt.Errorf("list audit rows: %w", err)
	}
	items := make([]Item, 0, len(rows))
	for _, r := range rows {
		items = append(items, Item{ID: "a" + r.ID.String(), Action: r.Action, ActorID: r.ActorID, ActorUsername: r.ActorUsername,
			ActorName: r.ActorName, Via: r.Via, SubjectType: r.SubjectType, SubjectID: r.SubjectID, Detail: r.Detail,
			At: r.CreatedAt, key: "a" + r.ID.String()})
	}
	feed, err := s.q.ListAuditFeedRows(ctx, dbq.ListAuditFeedRowsParams{OrgID: orgID, Cutoff: cutoff, ActorID: f.ActorID, Action: act,
		FromAt: f.From, ToAt: f.To, CursorAt: curAt, CursorKey: curKey, RowLimit: lim})
	if err != nil {
		return Page{}, fmt.Errorf("list audit feed rows: %w", err)
	}
	for _, r := range feed {
		et, eid := r.EntityType, r.EntityID
		id := fmt.Sprintf("e%020d", r.Seq)
		items = append(items, Item{ID: id, Action: r.Action, ActorID: r.ActorID, ActorUsername: r.ActorUsername,
			ActorName: r.ActorName, Via: "feed", SubjectType: &et, SubjectID: &eid, At: r.CreatedAt, key: id})
	}
	return finish(items, f.Limit), nil
}

// ExportMax is the most rows one CSV export holds (decisions-T126 #5).
const ExportMax = 10000

// ExportOrg reads up to ExportMax rows of one org's log, newest first, with the
// same filters as ListOrg (the cursor and limit of f are ignored). truncated is
// true when more rows matched.
func (s *Service) ExportOrg(ctx context.Context, orgID uuid.UUID, f Filter) ([]Item, bool, error) {
	f.Cursor, f.Limit = "", maxLimit
	return collectExport(ExportMax, func(cursor string) (Page, error) {
		f.Cursor = cursor
		return s.ListOrg(ctx, orgID, f)
	})
}

// collectExport pages through list until it ends or more than max rows are in
// hand. A short last page can carry the total past max (max need not be a
// multiple of the page size), so the cap is checked after every page, also the
// last one: more than max rows is truncated, exactly max is not.
func collectExport(max int, list func(cursor string) (Page, error)) ([]Item, bool, error) {
	var items []Item
	cursor := ""
	for {
		p, err := list(cursor)
		if err != nil {
			return nil, false, err
		}
		items = append(items, p.Items...)
		if len(items) > max {
			return items[:max], true, nil
		}
		if p.NextCursor == nil {
			return items, false, nil
		}
		if len(items) == max {
			// A cursor means at least one more row matched.
			return items, true, nil
		}
		cursor = *p.NextCursor
	}
}

// ListPlatform reads the install-level log for a platform admin.
func (s *Service) ListPlatform(ctx context.Context, f Filter) (Page, error) {
	if err := f.check(installFilterActions()); err != nil {
		return Page{}, err
	}
	cutoff := s.now().AddDate(0, 0, -DefaultRetentionDays)
	curAt, curKey, err := decodeCursor(f.Cursor)
	if err != nil {
		return Page{}, err
	}
	act := nilIfEmpty(f.Action)
	lim := int32(f.Limit + 1)
	rows, err := s.q.ListPlatformAuditRows(ctx, dbq.ListPlatformAuditRowsParams{Cutoff: cutoff, ActorID: f.ActorID, Action: act,
		FromAt: f.From, ToAt: f.To, CursorAt: curAt, CursorKey: curKey, RowLimit: lim})
	if err != nil {
		return Page{}, fmt.Errorf("list platform audit rows: %w", err)
	}
	items := make([]Item, 0, len(rows))
	for _, r := range rows {
		items = append(items, Item{ID: "a" + r.ID.String(), Action: r.Action, ActorID: r.ActorID, ActorUsername: r.ActorUsername,
			ActorName: r.ActorName, Via: r.Via, SubjectType: r.SubjectType, SubjectID: r.SubjectID, Detail: r.Detail,
			At: r.CreatedAt, key: "a" + r.ID.String()})
	}
	bk, err := s.q.ListBackupAuditRows(ctx, dbq.ListBackupAuditRowsParams{Cutoff: cutoff, ActorID: f.ActorID, Action: act,
		FromAt: f.From, ToAt: f.To, CursorAt: curAt, CursorKey: curKey, RowLimit: lim})
	if err != nil {
		return Page{}, fmt.Errorf("list backup audit rows: %w", err)
	}
	for _, r := range bk {
		st := SubjectBackupDest
		id := "b" + r.ID.String()
		items = append(items, Item{ID: id, Action: r.Action, ActorID: r.ActorID, ActorUsername: r.ActorUsername,
			ActorName: r.ActorName, Via: ViaSystem, SubjectType: &st, SubjectID: r.DestinationID, At: r.CreatedAt, key: id})
	}
	return finish(items, f.Limit), nil
}

// finish sorts newest first by (time, key), cuts to limit and sets the cursor.
func finish(items []Item, limit int) Page {
	slices.SortFunc(items, func(a, b Item) int {
		if c := b.At.Compare(a.At); c != 0 {
			return c
		}
		return strings.Compare(b.key, a.key)
	})
	p := Page{Items: items}
	if len(items) > limit {
		p.Items = items[:limit]
		c := encodeCursor(items[limit-1])
		p.NextCursor = &c
	}
	if p.Items == nil {
		p.Items = []Item{}
	}
	return p
}

// Prune deletes the rows older than each org's retention in force at now (a
// pending lowered value counts only after its time) and the install rows older
// than the default, in batches. It returns the count.
func (s *Service) Prune(ctx context.Context, now time.Time) (int64, error) {
	orgs, err := s.q.ListAuditPruneOrgs(ctx, &now)
	if err != nil {
		return 0, fmt.Errorf("list audit prune orgs: %w", err)
	}
	var total int64
	one := func(del func(q *dbq.Queries, cutoff time.Time) (int64, error), days int) error {
		cutoff := now.AddDate(0, 0, -days)
		for {
			var n int64
			err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
				q := s.q.WithTx(tx)
				if err := q.SetAuditPruneFlag(ctx); err != nil {
					return err
				}
				var e error
				n, e = del(q, cutoff)
				return e
			})
			if err != nil {
				return fmt.Errorf("prune audit log: %w", err)
			}
			total += n
			if n < pruneBatch {
				return nil
			}
		}
	}
	for _, o := range orgs {
		id := o.OrgID
		err := one(func(q *dbq.Queries, cutoff time.Time) (int64, error) {
			return q.PruneAuditLog(ctx, dbq.PruneAuditLogParams{OrgID: &id, Cutoff: cutoff})
		}, int(o.RetentionDays))
		if err != nil {
			return total, err
		}
	}
	err = one(func(q *dbq.Queries, cutoff time.Time) (int64, error) {
		return q.PruneAuditLogInstall(ctx, cutoff)
	}, DefaultRetentionDays)
	return total, err
}

// RunPrune prunes once now and then every interval until ctx ends.
func RunPrune(ctx context.Context, s *Service, clock func() time.Time, interval time.Duration) {
	once := func() {
		n, err := s.Prune(ctx, clock())
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.log.ErrorContext(ctx, "audit prune failed", "err", err)
		} else if n > 0 {
			s.log.InfoContext(ctx, "audit prune", "deleted", n)
		}
	}
	once()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			once()
		}
	}
}
