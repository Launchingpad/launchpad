package notify

import (
	"context"
	"errors"
	"fmt"
	"time"
	_ "time/tzdata" // zone names must validate and load on a slim image too

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/dbq"
	"devops/internal/httpx"
)

// Email digest and quiet hours (LAUN-295, docs/internal/decisions-T97-email-digest-quiet-hours.md).
// Everything in this file is pure: the clock is an argument, nothing reads the
// database, so a table of zones, DST days and midnight windows tests it.

// The delivery modes of the email channel (T97 #1).
const (
	DeliveryImmediate = "immediate"
	DeliveryHourly    = "hourly"
	DeliveryDaily     = "daily"
)

// Schedule is when one person wants mail: the delivery mode, the digest hour,
// the zone those are read in, and a quiet window (T97 #1 to #4).
type Schedule struct {
	Delivery   string
	DigestHour int    // 0 to 23; read for daily only
	Zone       string // an IANA name; empty only for immediate mode with no quiet window
	QuietStart int    // minutes after local midnight; -1: no quiet window
	QuietEnd   int
	QuietDays  uint8 // bit 0 = Sunday ... bit 6 = Saturday: the day the window STARTS on
	// The second window (LAUN-379, T129 #1): the same shape, its own days.
	// Quiet2Start -1: none. It is only ever set when the first window is.
	Quiet2Start int
	Quiet2End   int
	Quiet2Days  uint8

	// loc caches the loaded zone (Prepared); locBad says the zone did not load.
	loc    *time.Location
	locBad bool
}

// Prepared returns the schedule with its zone loaded once, so a pass that
// decides many rows of one person calls time.LoadLocation once (T97 #7).
func (sc Schedule) Prepared() Schedule {
	if sc.Zone == "" || sc.loc != nil || sc.locBad {
		return sc
	}
	if loc, err := time.LoadLocation(sc.Zone); err == nil {
		sc.loc = loc
	} else {
		sc.locBad = true
	}
	return sc
}

// BadZone reports that the stored zone did not load (a broken install; it
// validated when it was saved). Decide then sends now. The sender counts it.
func (sc Schedule) BadZone() bool { return sc.Prepared().locBad }

// DefaultSchedule is a person with no row: immediate mail, no quiet window.
var DefaultSchedule = Schedule{Delivery: DeliveryImmediate, QuietStart: -1, QuietEnd: -1, QuietDays: 127, Quiet2Start: -1, Quiet2End: -1, Quiet2Days: 127}

// scheduleFromRow reads the schedule columns of a stored row.
func scheduleFromRow(r dbq.NotificationUserSetting) Schedule {
	sc := Schedule{Delivery: r.Delivery, QuietStart: -1, QuietEnd: -1, QuietDays: uint8(r.QuietDays),
		Quiet2Start: -1, Quiet2End: -1, Quiet2Days: uint8(r.Quiet2Days)}
	if r.DigestHour != nil {
		sc.DigestHour = int(*r.DigestHour)
	}
	if r.TimeZone != nil {
		sc.Zone = *r.TimeZone
	}
	if r.QuietStart != nil && r.QuietEnd != nil {
		sc.QuietStart, sc.QuietEnd = int(*r.QuietStart), int(*r.QuietEnd)
	}
	if r.Quiet2Start != nil && r.Quiet2End != nil {
		sc.Quiet2Start, sc.Quiet2End = int(*r.Quiet2Start), int(*r.Quiet2End)
	}
	return sc
}

// Action is what the sender does with one pending row now.
type Action int

// The three answers of Decide.
const (
	// SendNow: ordinary immediate mail (T13 #22 grouping applies).
	SendNow Action = iota
	// SendDigest: the row goes out in the person's digest mail.
	SendDigest
	// Hold: keep the row until Decision.Until.
	Hold
)

// Decision is the answer of Schedule.Decide.
type Decision struct {
	Action Action
	Until  time.Time // set for Hold
}

// location loads the zone. A zone that does not load (it validated when it was
// saved, so only a broken install) is "no zone": the caller sends now rather
// than hold mail forever.
func (sc Schedule) location() *time.Location {
	return sc.Prepared().loc
}

// Decide says what to do with a pending row at now (T97 #7 to #10). createdAt
// is the row's creation time; held says an earlier pass already held it (so in
// immediate mode it now goes out in a digest, not as a single mail, T97 #10);
// digestable says the digest renders this kind of row. A kind it does not
// render (no issue, no project: a later ticket's kind) is held by quiet hours
// like any row, and otherwise always takes the single-mail path (T97 #26).
//
//   - In a quiet window every row is held until the window ends.
//   - In hourly or daily mode a row made before the latest slot goes out in a
//     digest, a newer one is held until the next slot.
//   - In immediate mode a row that was held goes out in a digest.
func (sc Schedule) Decide(now, createdAt time.Time, held, digestable bool) Decision {
	sc = sc.Prepared()
	loc := sc.loc
	if loc == nil { // no zone to read (a broken one): fail open
		if held && digestable {
			return Decision{Action: SendDigest}
		}
		return Decision{Action: SendNow}
	}
	if end, ok := sc.QuietEnds(now, loc); ok {
		return Decision{Action: Hold, Until: end}
	}
	if !digestable {
		return Decision{Action: SendNow}
	}
	switch sc.Delivery {
	case DeliveryHourly, DeliveryDaily:
		latest, next := sc.slots(now, loc)
		if createdAt.Before(latest) {
			return Decision{Action: SendDigest}
		}
		return Decision{Action: Hold, Until: next}
	}
	if held {
		return Decision{Action: SendDigest}
	}
	return Decision{Action: SendNow}
}

// InQuiet reports whether now is inside the person's quiet window and when it
// ends. It is the check of the push and personal webhook senders.
func (sc Schedule) InQuiet(now time.Time) (time.Time, bool) {
	loc := sc.location()
	if loc == nil {
		return time.Time{}, false
	}
	return sc.QuietEnds(now, loc)
}

// QuietEnds reports whether now is inside a quiet window in loc and when the
// quiet time ends. A window belongs to the weekday it starts on; an end that is
// not after the start is on the next day. The window of yesterday is checked
// as well as today's, so a window that crosses midnight holds after midnight.
// With two windows (T129 #2), an end that falls inside the other window (or
// touches it) is not the end: the answer is the end of the whole run, so the
// held row is not woken just to be held again.
func (sc Schedule) QuietEnds(now time.Time, loc *time.Location) (time.Time, bool) {
	end, ok := sc.windowEnd(now, loc)
	if !ok {
		return time.Time{}, false
	}
	// Chain: at most one hop per window is useful; the loop is bounded.
	for i := 0; i < 4; i++ {
		next, more := sc.windowEnd(end, loc)
		if !more || !next.After(end) {
			break
		}
		end = next
	}
	return end, true
}

// windowEnd reports whether now is inside the first or the second window and
// the later end of the windows that hold it.
func (sc Schedule) windowEnd(now time.Time, loc *time.Location) (time.Time, bool) {
	var best time.Time
	found := false
	for _, w := range [2][3]int{{sc.QuietStart, sc.QuietEnd, int(sc.QuietDays)}, {sc.Quiet2Start, sc.Quiet2End, int(sc.Quiet2Days)}} {
		if end, ok := quietWindowEnd(now, loc, w[0], w[1], uint8(w[2])); ok && (!found || end.After(best)) {
			best, found = end, true
		}
	}
	return best, found
}

// quietWindowEnd is the end of one window when now is inside it.
func quietWindowEnd(now time.Time, loc *time.Location, qs, qe int, days uint8) (time.Time, bool) {
	if qs < 0 || qe < 0 || qs == qe {
		return time.Time{}, false
	}
	local := now.In(loc)
	for back := 1; back >= 0; back-- {
		day := time.Date(local.Year(), local.Month(), local.Day()-back, 12, 0, 0, 0, loc)
		if days&(1<<uint(day.Weekday())) == 0 {
			continue
		}
		y, m, d := day.Date()
		start := time.Date(y, m, d, qs/60, qs%60, 0, 0, loc)
		endDay := d
		if qe <= qs {
			endDay++
		}
		end := time.Date(y, m, endDay, qe/60, qe%60, 0, 0, loc)
		if !now.Before(start) && now.Before(end) {
			return end, true
		}
	}
	return time.Time{}, false
}

// slots returns the latest digest slot at or before now and the next one after
// it. Hourly: the start of each local hour (computed from the zone's offset,
// so a half-hour zone and a DST change both work). Daily: DigestHour:00 on the
// local calendar day; time.Date resolves a skipped or repeated hour.
func (sc Schedule) slots(now time.Time, loc *time.Location) (latest, next time.Time) {
	if sc.Delivery == DeliveryHourly {
		_, off := now.In(loc).Zone()
		u := now.Unix() + int64(off)
		floor := u - ((u%3600)+3600)%3600
		latest = time.Unix(floor-int64(off), 0).UTC()
		return latest, latest.Add(time.Hour)
	}
	local := now.In(loc)
	y, m, d := local.Date()
	today := time.Date(y, m, d, sc.DigestHour, 0, 0, 0, loc)
	if today.After(now) {
		return time.Date(y, m, d-1, sc.DigestHour, 0, 0, 0, loc), today
	}
	return today, time.Date(y, m, d+1, sc.DigestHour, 0, 0, 0, loc)
}

// --- the wire form and its checks -------------------------------------------

// QuietHours is the wire form of a quiet window: "HH:MM" start and end and the
// weekdays (0 = Sunday ... 6 = Saturday) it starts on.
type QuietHours struct {
	Start string `json:"start"`
	End   string `json:"end"`
	Days  []int  `json:"days"`
}

func clockString(min int) string { return fmt.Sprintf("%02d:%02d", min/60, min%60) }

// ParseQuiet checks a wire window and returns its stored form.
func ParseQuiet(q QuietHours) (start, end int, days uint8, err error) {
	h1, m1, ok1 := splitClock(q.Start)
	h2, m2, ok2 := splitClock(q.End)
	if !ok1 || !ok2 {
		return 0, 0, 0, httpx.Invalid("quietHours.start and quietHours.end must be HH:MM (00:00 to 23:59)")
	}
	start, end = h1*60+m1, h2*60+m2
	if start == end {
		return 0, 0, 0, httpx.Invalid("quietHours.start and quietHours.end must differ")
	}
	if len(q.Days) == 0 || len(q.Days) > 7 {
		return 0, 0, 0, httpx.Invalid("quietHours.days must list 1 to 7 weekdays (0 = Sunday to 6 = Saturday)")
	}
	for _, d := range q.Days {
		if d < 0 || d > 6 {
			return 0, 0, 0, httpx.Invalid("quietHours.days must list weekdays 0 (Sunday) to 6 (Saturday)")
		}
		days |= 1 << uint(d)
	}
	return start, end, days, nil
}

func splitClock(s string) (h, m int, ok bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, 0, false
	}
	for _, i := range []int{0, 1, 3, 4} {
		if s[i] < '0' || s[i] > '9' {
			return 0, 0, false
		}
	}
	h, m = int(s[0]-'0')*10+int(s[1]-'0'), int(s[3]-'0')*10+int(s[4]-'0')
	return h, m, h <= 23 && m <= 59
}

// QuietOf is the wire form of a schedule's window; nil when there is none.
func (sc Schedule) QuietOf() *QuietHours { return quietWire(sc.QuietStart, sc.QuietEnd, sc.QuietDays) }

// Quiet2Of is the wire form of the second window; nil when there is none.
func (sc Schedule) Quiet2Of() *QuietHours {
	return quietWire(sc.Quiet2Start, sc.Quiet2End, sc.Quiet2Days)
}

func quietWire(start, end int, mask uint8) *QuietHours {
	if start < 0 {
		return nil
	}
	days := []int{}
	for d := 0; d < 7; d++ {
		if mask&(1<<uint(d)) != 0 {
			days = append(days, d)
		}
	}
	return &QuietHours{Start: clockString(start), End: clockString(end), Days: days}
}

// Validate checks a whole schedule as the database CHECKs do, plus the zone
// name (T97 #2, #3).
func (sc Schedule) Validate() error {
	switch sc.Delivery {
	case DeliveryImmediate, DeliveryHourly, DeliveryDaily:
	default:
		return httpx.Invalid("delivery must be immediate, hourly or daily")
	}
	if sc.DigestHour < 0 || sc.DigestHour > 23 {
		return httpx.Invalid("digestHour must be 0 to 23")
	}
	if sc.Quiet2Start >= 0 && sc.Quiet2End >= 0 && sc.Quiet2Start != sc.Quiet2End && sc.QuietStart < 0 {
		return httpx.Invalid("quietHours2 needs quietHours (the first window)")
	}
	needZone := sc.Delivery != DeliveryImmediate || sc.QuietStart >= 0
	if sc.Zone == "" {
		if needZone {
			return httpx.Invalid("timeZone is required for a digest or quiet hours (an IANA name such as Europe/London)")
		}
		return nil
	}
	if len(sc.Zone) > 64 {
		return httpx.Invalid("timeZone is not a time zone name")
	}
	if sc.Zone == "Local" {
		return httpx.Invalid("timeZone must be an IANA name such as Europe/London")
	}
	if _, err := time.LoadLocation(sc.Zone); err != nil {
		return httpx.Invalid("timeZone is not a time zone name")
	}
	return nil
}

// loadSchedule reads one person's schedule as it is now; no row is the default.
func loadSchedule(ctx context.Context, q *dbq.Queries, org, user uuid.UUID) (Schedule, error) {
	row, err := q.GetNotificationUserSettings(ctx, dbq.GetNotificationUserSettingsParams{OrgID: org, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultSchedule, nil
	}
	if err != nil {
		return DefaultSchedule, fmt.Errorf("read notification schedule: %w", err)
	}
	return withPreferredZone(ctx, q, user, scheduleFromRow(row))
}

// withPreferredZone gives a schedule with no stored zone the person's own time
// zone preference (T115), unless that is "auto" (the browser's zone, which the
// server never knows) or absent: then the schedule keeps no zone. A stored zone
// always wins (LAUN-402).
func withPreferredZone(ctx context.Context, q *dbq.Queries, user uuid.UUID, sc Schedule) (Schedule, error) {
	if sc.Zone != "" {
		return sc, nil
	}
	z, err := q.GetPreferredTimeZone(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return sc, nil
	}
	if err != nil {
		return sc, fmt.Errorf("read time zone preference: %w", err)
	}
	if z != "auto" {
		sc.Zone = z
	}
	return sc, nil
}
