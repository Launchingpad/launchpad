package tracker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
)

// Pulse (LAUN-296, decisions-T87): a feed of project updates computed from
// project_updates, a per-person settings row, and the weekday job whose event
// the notify consumer turns into a summary.

// Pulse tabs and cadences.
const (
	PulseTabForMe   = "for_me"
	PulseTabPopular = "popular"
	PulseTabRecent  = "recent"

	PulseNever    = "never"
	PulseWeekdays = "weekdays"
	PulseMondays  = "mondays"

	pulseSidebarAlways = "always"
	pulseDefaultHour   = 8 // the default hour; the org column pulse_due_hour sets it (LAUN-367)
	pulsePopularDays   = 30
	pulseUnseenDays    = 7
)

var (
	pulseCadences = []string{PulseNever, PulseWeekdays, PulseMondays}
	pulseSidebars = []string{pulseSidebarAlways, "badge", "never"}
)

// PulseProject is the project an item belongs to; PulseInitiative the
// initiative (LAUN-367, decisions-T140).
type PulseProject struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// PulseInitiative is the initiative an initiative update belongs to.
type PulseInitiative struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Pulse item kinds.
const (
	PulseKindProject    = "project"
	PulseKindInitiative = "initiative"
)

// PulseItem is one project update or initiative update in the feed. A project
// update has ProjectID and Project; an initiative update has InitiativeID and
// Initiative and no reactions.
type PulseItem struct {
	ID           uuid.UUID        `json:"id"`
	Kind         string           `json:"kind"`
	ProjectID    *uuid.UUID       `json:"projectId,omitempty"`
	Project      *PulseProject    `json:"project,omitempty"`
	InitiativeID *uuid.UUID       `json:"initiativeId,omitempty"`
	Initiative   *PulseInitiative `json:"initiative,omitempty"`
	Author       *UserRef         `json:"author"`
	Health       string           `json:"health"`
	Body         string           `json:"body"`
	CreatedAt    time.Time        `json:"createdAt"`
	Reactions    []ReactionGroup  `json:"reactions"`
}

// PulseFilter is a parsed GET /pulse query.
type PulseFilter struct {
	listQuery
	Tab string
}

// ParsePulseFilter validates the query string (tab, limit, cursor).
func ParsePulseFilter(v url.Values) (PulseFilter, error) {
	if v.Has("includeArchived") {
		return PulseFilter{}, httpx.Invalid("unknown query parameter %q", "includeArchived")
	}
	tab := v.Get("tab")
	if tab == "" {
		tab = PulseTabForMe
	}
	if !slices.Contains([]string{PulseTabForMe, PulseTabPopular, PulseTabRecent}, tab) {
		return PulseFilter{}, httpx.Invalid("tab must be one of for_me, popular, recent")
	}
	lq, err := parseListQuery(v, "pulse_"+tab, "tab")
	return PulseFilter{listQuery: lq, Tab: tab}, err
}

// ListPulse returns one keyset page of the feed. Only updates of projects the
// caller sees (T20 #36) and of initiatives the caller sees (T99 #12); an
// archived project or initiative has no updates here. Initiative updates have
// no reactions, so the popular tab holds project updates only.
func (s *Service) ListPulse(ctx context.Context, org *auth.Org, p *auth.Principal, f PulseFilter) (httpx.Page[PulseItem], error) {
	args := []any{org.ID}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	// Both branches select the same columns: kind, id, project id and name,
	// initiative id and name, health, body, time, author, rank.
	pWhere := "pu.org_id = $1 AND p.archived_at IS NULL AND " + projectScope(org, "p", arg)
	pJoin, rank, iOwner := "", "0::bigint", ""
	iWhere := ""
	withInitiatives := true
	switch f.Tab {
	case PulseTabForMe:
		me := arg(p.UserID)
		pWhere += " AND (p.lead_id = " + me + ` OR EXISTS (/* scope: project */ SELECT 1 FROM project_follows pf
			WHERE pf.org_id = p.org_id AND pf.project_id = p.id AND pf.user_id = ` + me + `)
			OR EXISTS (/* scope: project */ SELECT 1 FROM project_members pm
			WHERE pm.org_id = p.org_id AND pm.project_id = p.id AND pm.user_id = ` + me + "))"
		iOwner = " AND i.owner_id = " + me
	case PulseTabPopular:
		// Only reactions made in the window count, and only updates made in it.
		since := arg(s.now().AddDate(0, 0, -pulsePopularDays))
		pJoin = ` JOIN (/* scope: project */ SELECT project_update_id, count(*) AS n FROM reactions
			WHERE org_id = $1 AND project_update_id IS NOT NULL AND created_at >= ` + since + ` GROUP BY project_update_id) rc ON rc.project_update_id = pu.id`
		pWhere += " AND pu.created_at >= " + since
		rank = "rc.n"
		withInitiatives = false
	}
	branch := "SELECT 'project'::text AS kind, pu.id, pu.project_id, p.name AS project_name, NULL::uuid AS initiative_id, NULL::text AS initiative_name, " +
		"pu.health, pu.body, pu.created_at, pu.author_id, " + rank + ` AS n /* scope: project */
		FROM project_updates pu JOIN projects p ON p.org_id = pu.org_id AND p.id = pu.project_id` + pJoin + " WHERE " + pWhere
	if withInitiatives {
		// Its scope arguments are added only when the branch is used (an unused parameter has no type).
		iWhere = "iu.org_id = $1 AND i.archived_at IS NULL AND " + initiativeScope(org, "i", arg) + iOwner
		branch += ` UNION ALL SELECT 'initiative'::text, iu.id, NULL::uuid, NULL::text, iu.initiative_id, i.name,
			iu.health, iu.body, iu.created_at, iu.author_id, 0::bigint /* scope: team */
			FROM initiative_updates iu JOIN initiatives i ON i.org_id = iu.org_id AND i.id = iu.initiative_id WHERE ` + iWhere
	}
	order := "x.created_at DESC, x.id DESC"
	if f.Tab == PulseTabPopular {
		order = "x.n DESC, x.created_at DESC, x.id DESC"
	}
	where := "TRUE"
	if f.Cursor != nil {
		if f.Tab == PulseTabPopular {
			if f.Cursor.Rank == nil {
				return httpx.Page[PulseItem]{}, httpx.Invalid("malformed cursor")
			}
			where = "(x.n, x.created_at, x.id) < (" + arg(int64(*f.Cursor.Rank)) + ", " + arg(f.Cursor.At) + ", " + arg(f.Cursor.ID) + ")"
		} else {
			where = "(x.created_at, x.id) < (" + arg(f.Cursor.At) + ", " + arg(f.Cursor.ID) + ")"
		}
	}
	q := "SELECT x.kind, x.id, x.project_id, x.project_name, x.initiative_id, x.initiative_name, x.health, x.body, x.created_at, u.id, u.username, u.name, x.n " +
		"/* scope: project */ FROM (" + branch + ") x LEFT JOIN users u ON u.id = x.author_id WHERE " + where +
		" ORDER BY " + order + " LIMIT " + arg(f.Limit+1)
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return httpx.Page[PulseItem]{}, fmt.Errorf("list pulse: %w", err)
	}
	type row struct {
		item  PulseItem
		count int64
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var it PulseItem
		var uid, pid, iid *uuid.UUID
		var un, nm, pname, iname *string
		var n int64
		if err := r.Scan(&it.Kind, &it.ID, &pid, &pname, &iid, &iname, &it.Health, &it.Body, &it.CreatedAt, &uid, &un, &nm, &n); err != nil {
			return row{}, err
		}
		if pid != nil && pname != nil {
			it.ProjectID = pid
			it.Project = &PulseProject{ID: *pid, Name: *pname}
		}
		if iid != nil && iname != nil {
			it.InitiativeID = iid
			it.Initiative = &PulseInitiative{ID: *iid, Name: *iname}
		}
		it.Author = userRef(uid, un, nm)
		it.Reactions = []ReactionGroup{}
		return row{it, n}, nil
	})
	if err != nil {
		return httpx.Page[PulseItem]{}, fmt.Errorf("scan pulse: %w", err)
	}
	page := httpx.Page[PulseItem]{Items: []PulseItem{}}
	more := len(items) > f.Limit
	if more {
		items = items[:f.Limit]
	}
	var ids []uuid.UUID
	for _, it := range items {
		page.Items = append(page.Items, it.item)
		if it.item.Kind == PulseKindProject {
			ids = append(ids, it.item.ID)
		}
	}
	set, err := loadReactions(ctx, s.q, org.ID, nil, nil, ids)
	if err != nil {
		return httpx.Page[PulseItem]{}, err
	}
	for i := range page.Items {
		if page.Items[i].Kind == PulseKindProject {
			page.Items[i].Reactions = set.forUpdate(page.Items[i].ID)
		}
	}
	if more {
		last := items[len(items)-1]
		c := cursor{OrderBy: "pulse_" + f.Tab, At: last.item.CreatedAt, ID: last.item.ID}
		if f.Tab == PulseTabPopular {
			r := float64(last.count)
			c.Rank = &r
		}
		enc := encodeCursor(c)
		page.NextCursor = &enc
	}
	return page, nil
}

// PulseSettings is the caller's own Pulse settings with the org default and
// the unseen count (the sidebar badge).
type PulseSettings struct {
	// Cadence is the caller's own choice; null follows the org default.
	Cadence          *string `json:"cadence"`
	EffectiveCadence string  `json:"effectiveCadence"`
	OrgDefault       string  `json:"orgDefault"`
	// DueHour is the org's summary hour, 0 to 23 wall clock in the org time zone (LAUN-367).
	DueHour int    `json:"dueHour"`
	Sidebar string `json:"sidebar"`
	Unseen  int    `json:"unseen"`
}

// PutPulseSettingsInput is the PUT /me/pulse body: a field left out keeps its
// value; cadence null follows the org default.
type PutPulseSettingsInput struct {
	Cadence httpx.Opt[string] `json:"cadence"`
	Sidebar httpx.Opt[string] `json:"sidebar"`
}

// GetPulseSettings reads the caller's settings.
func (s *Service) GetPulseSettings(ctx context.Context, org *auth.Org, p *auth.Principal) (PulseSettings, error) {
	orgSet, err := s.q.GetPulseOrgSettings(ctx, org.ID)
	if err != nil {
		return PulseSettings{}, fmt.Errorf("pulse default: %w", err)
	}
	def := orgSet.PulseDefaultCadence
	out := PulseSettings{OrgDefault: def, EffectiveCadence: def, DueHour: int(orgSet.PulseDueHour), Sidebar: pulseSidebarAlways}
	var seen *time.Time
	pref, err := s.q.GetPulsePreferences(ctx, dbq.GetPulsePreferencesParams{OrgID: org.ID, UserID: p.UserID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return PulseSettings{}, fmt.Errorf("pulse preferences: %w", err)
	default:
		out.Cadence, out.Sidebar, seen = pref.Cadence, pref.Sidebar, pref.SeenAt
		if pref.Cadence != nil {
			out.EffectiveCadence = *pref.Cadence
		}
	}
	// No mark yet: the last week, so a new member does not see all history.
	since := s.now().AddDate(0, 0, -pulseUnseenDays)
	if seen != nil {
		since = *seen
	}
	all, ids := org.Access.Args()
	n, err := s.q.CountPulseUnseen(ctx, dbq.CountPulseUnseenParams{OrgID: org.ID, Since: since, UserID: p.UserID, AllTeams: all, TeamIds: ids})
	if err != nil {
		return PulseSettings{}, fmt.Errorf("pulse unseen: %w", err)
	}
	ni, err := s.q.CountPulseUnseenInitiatives(ctx, dbq.CountPulseUnseenInitiativesParams{OrgID: org.ID, Since: since, UserID: p.UserID, AllTeams: all, TeamIds: ids})
	if err != nil {
		return PulseSettings{}, fmt.Errorf("pulse unseen initiatives: %w", err)
	}
	out.Unseen = int(n + ni)
	return out, nil
}

// PutPulseSettings changes the caller's cadence and sidebar choice. A private
// per-user row: no event (decisions-T87 #6).
func (s *Service) PutPulseSettings(ctx context.Context, org *auth.Org, p *auth.Principal, in PutPulseSettingsInput) (PulseSettings, error) {
	if !in.Cadence.Set && !in.Sidebar.Set {
		return PulseSettings{}, httpx.Invalid("send at least one of cadence, sidebar")
	}
	if in.Cadence.Set && !in.Cadence.Null && !slices.Contains(pulseCadences, in.Cadence.V) {
		return PulseSettings{}, httpx.Invalid("cadence must be one of never, weekdays, mondays, or null")
	}
	if in.Sidebar.Set && (in.Sidebar.Null || !slices.Contains(pulseSidebars, in.Sidebar.V)) {
		return PulseSettings{}, httpx.Invalid("sidebar must be one of always, badge, never")
	}
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cadence, sidebar := (*string)(nil), pulseSidebarAlways
		cur, err := q.GetPulsePreferences(ctx, dbq.GetPulsePreferencesParams{OrgID: org.ID, UserID: p.UserID})
		if err == nil {
			cadence, sidebar = cur.Cadence, cur.Sidebar
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if in.Cadence.Set {
			cadence = nil
			if !in.Cadence.Null {
				v := in.Cadence.V
				cadence = &v
			}
		}
		if in.Sidebar.Set {
			sidebar = in.Sidebar.V
		}
		return q.UpsertPulsePreferences(ctx, dbq.UpsertPulsePreferencesParams{OrgID: org.ID, UserID: p.UserID, Cadence: cadence, Sidebar: sidebar})
	})
	if err != nil {
		return PulseSettings{}, err
	}
	return s.GetPulseSettings(ctx, org, p)
}

// MarkPulseSeen sets the caller's seen mark to now (the badge goes to 0).
func (s *Service) MarkPulseSeen(ctx context.Context, org *auth.Org, p *auth.Principal) error {
	now := s.now()
	return s.q.MarkPulseSeen(ctx, dbq.MarkPulseSeenParams{OrgID: org.ID, UserID: p.UserID, SeenAt: &now})
}

// PutPulseDefaultInput is the PUT /pulse/default body: a field left out keeps
// its value; at least one is required.
type PutPulseDefaultInput struct {
	Cadence *string `json:"cadence"`
	DueHour *int    `json:"dueHour"`
}

// SetPulseDefault is PUT /pulse/default: the org default cadence and the
// summary hour (admin scope). org.updated names the fields only; a change to
// the same values writes and emits nothing.
func (s *Service) SetPulseDefault(ctx context.Context, org *auth.Org, p *auth.Principal, in PutPulseDefaultInput) (PulseSettings, error) {
	if in.Cadence == nil && in.DueHour == nil {
		return PulseSettings{}, httpx.Invalid("send at least one of cadence, dueHour")
	}
	if in.Cadence != nil && !slices.Contains(pulseCadences, *in.Cadence) {
		return PulseSettings{}, httpx.Invalid("cadence must be one of never, weekdays, mondays")
	}
	if in.DueHour != nil && (*in.DueHour < 0 || *in.DueHour > 23) {
		return PulseSettings{}, httpx.Invalid("dueHour must be a whole hour from 0 to 23")
	}
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.LockOrg(ctx, org.ID)
		if err != nil {
			return notFound(err, "org")
		}
		changes := []string{}
		if in.Cadence != nil && cur.PulseDefaultCadence != *in.Cadence {
			if err := q.SetPulseDefaultCadence(ctx, dbq.SetPulseDefaultCadenceParams{ID: org.ID, PulseDefaultCadence: *in.Cadence}); err != nil {
				return err
			}
			changes = append(changes, "pulseCadence")
		}
		if in.DueHour != nil && int(cur.PulseDueHour) != *in.DueHour {
			if err := q.SetPulseDueHour(ctx, dbq.SetPulseDueHourParams{ID: org.ID, PulseDueHour: int16(*in.DueHour)}); err != nil {
				return err
			}
			changes = append(changes, "pulseDueHour")
		}
		if len(changes) == 0 {
			return nil
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.OrgUpdated, EntityType: "org", EntityID: org.ID,
			ActorID: &p.UserID, Payload: map[string]any{"id": org.ID, "slug": org.Slug, "changes": changes}}, events.ScopeOrg())
		return err
	})
	if err != nil {
		return PulseSettings{}, err
	}
	return s.GetPulseSettings(ctx, org, p)
}

// ---------- the job ----------

// PulseRun is the result of one run of the job.
type PulseRun struct {
	Orgs    int // orgs looked at
	Emitted int // pulse.due events emitted
}

// pulseDue is one due time and the windows it closes.
type pulseDue struct {
	At          time.Time
	DailySince  time.Time
	WeeklySince *time.Time // Monday only
}

func pulseWeekday(t time.Time) bool {
	return t.Weekday() != time.Saturday && t.Weekday() != time.Sunday
}

// pulseDueAtOrBefore is the latest weekday at hour:00 in loc that is not after now,
// with the previous weekday 08:00 (the daily window) and, on a Monday, the
// Monday a week earlier (the weekly window). A missing or repeated local hour
// gets the one instant time.Date picks.
func pulseDueAtOrBefore(loc *time.Location, now time.Time, hour int) pulseDue {
	local := now.In(loc)
	y, m, d := local.Date()
	at := func(back int) time.Time { return time.Date(y, m, d-back, hour, 0, 0, 0, loc) }
	back := 0
	for ; back < 8; back++ {
		if c := at(back); pulseWeekday(c) && !c.After(now) {
			break
		}
	}
	out := pulseDue{At: at(back)}
	prev := back + 1
	for !pulseWeekday(at(prev)) {
		prev++
	}
	out.DailySince = at(prev)
	if out.At.Weekday() == time.Monday {
		w := time.Date(out.At.Year(), out.At.Month(), out.At.Day()-7, hour, 0, 0, 0, loc)
		out.WeeklySince = &w
	}
	return out
}

// RunPulseJob runs the job once now (the boot run), then every interval until
// ctx ends. A failed run is logged; the next run repeats the work.
func RunPulseJob(ctx context.Context, run func(context.Context, time.Time) (PulseRun, error),
	clock func() time.Time, interval time.Duration, log *slog.Logger) {
	once := func() {
		r, err := run(ctx, clock())
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.ErrorContext(ctx, "pulse job failed", "err", err)
		}
		if r.Emitted > 0 {
			log.InfoContext(ctx, "pulse job", "orgs", r.Orgs, "emitted", r.Emitted)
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

// RunPulse is one run of the job at the instant now. Each org is its own
// transaction under the org row lock; the due time is stored in the same
// transaction as the event, so a restart, a second instance or a repeated run
// emits once per due time. The first run for an org only stores the due time.
func (s *Service) RunPulse(ctx context.Context, now time.Time) (PulseRun, error) {
	ids, err := s.q.ListOrgIDs(ctx)
	if err != nil {
		return PulseRun{}, fmt.Errorf("list orgs: %w", err)
	}
	var run PulseRun
	var errs []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return run, ctx.Err()
		}
		emitted, err := s.pulseOrg(ctx, id, now)
		if err != nil {
			errs = append(errs, fmt.Errorf("org %s: %w", id, err))
			continue
		}
		run.Orgs++
		if emitted {
			run.Emitted++
		}
	}
	return run, errors.Join(errs...)
}

func (s *Service) pulseOrg(ctx context.Context, orgID uuid.UUID, now time.Time) (emitted bool, err error) {
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		emitted = false // a retried closure never double counts
		q := s.q.WithTx(tx)
		o, err := q.LockOrg(ctx, orgID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		loc, err := time.LoadLocation(o.TimeZone)
		if err != nil {
			return fmt.Errorf("org time zone %q: %w", o.TimeZone, err)
		}
		due := pulseDueAtOrBefore(loc, now, int(o.PulseDueHour))
		if o.PulseLastDueAt != nil && !o.PulseLastDueAt.Before(due.At) {
			return nil // this due time was already handled
		}
		first := o.PulseLastDueAt == nil
		if err := q.SetPulseLastDue(ctx, dbq.SetPulseLastDueParams{ID: orgID, PulseLastDueAt: &due.At}); err != nil {
			return err
		}
		if first {
			return nil // never for the past
		}
		emitted = true
		payload := map[string]any{"dueAt": due.At.UTC().Format(time.RFC3339), "dailySince": due.DailySince.UTC().Format(time.RFC3339)}
		if due.WeeklySince != nil {
			payload["weeklySince"] = due.WeeklySince.UTC().Format(time.RFC3339)
		}
		// Times only. Last statement of the transaction.
		_, err = events.Emit(ctx, q, orgID, events.Event{Type: events.PulseDue, EntityType: "org", EntityID: orgID, Payload: payload}, events.ScopeOrg())
		return err
	})
	return emitted, err
}
