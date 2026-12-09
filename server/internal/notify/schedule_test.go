package notify_test

import (
	"testing"
	"time"

	"devops/internal/notify"
)

// The schedule is pure (LAUN-295, T97 #7 to #10): a table of zones, DST days
// and midnight windows with the clock as an argument.

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

const allDays = 127

func quiet(zone string, start, end int, days uint8) notify.Schedule {
	return notify.Schedule{Delivery: notify.DeliveryImmediate, Zone: zone, QuietStart: start, QuietEnd: end, QuietDays: days}
}

func TestQuietWindows(t *testing.T) {
	const fri, sat = 1 << 5, 1 << 6
	for _, c := range []struct {
		name  string
		sc    notify.Schedule
		now   string
		inEnd string // "" means not quiet
	}{
		{"before the window", quiet("Europe/London", 22*60, 7*60, allDays), "2026-03-10T21:59:00Z", ""},
		{"at the start", quiet("Europe/London", 22*60, 7*60, allDays), "2026-03-10T22:00:00Z", "2026-03-11T07:00:00Z"},
		{"after midnight", quiet("Europe/London", 22*60, 7*60, allDays), "2026-03-11T02:00:00Z", "2026-03-11T07:00:00Z"},
		{"at the end", quiet("Europe/London", 22*60, 7*60, allDays), "2026-03-11T07:00:00Z", ""},
		{"same day window", quiet("Europe/London", 12*60, 13*60+30, allDays), "2026-03-10T13:00:00Z", "2026-03-10T13:30:00Z"},
		{"zone: New York is behind", quiet("America/New_York", 22*60, 7*60, allDays), "2026-03-11T03:00:00Z", "2026-03-11T11:00:00Z"}, // 23:00 EDT
		// Tue 2026-03-10: a window that starts on Friday only.
		{"day not chosen", quiet("Europe/London", 22*60, 7*60, fri), "2026-03-10T23:00:00Z", ""},
		// Friday 2026-03-13 22:00 to Saturday 07:00: Saturday 03:00 is inside, because the window starts on Friday.
		{"belongs to the start day", quiet("Europe/London", 22*60, 7*60, fri), "2026-03-14T03:00:00Z", "2026-03-14T07:00:00Z"},
		// Saturday 22:00 is not (only Friday chosen), nor is Sunday 03:00.
		{"next night is free", quiet("Europe/London", 22*60, 7*60, fri), "2026-03-15T03:00:00Z", ""},
		{"saturday only: friday night is free", quiet("Europe/London", 22*60, 7*60, sat), "2026-03-14T03:00:00Z", ""},
		// DST: Europe/London springs forward on 2026-03-29 at 01:00 UTC. The window 22:00-07:00
		// that starts on Saturday 28th ends at 07:00 BST = 06:00Z.
		{"spring forward night", quiet("Europe/London", 22*60, 7*60, allDays), "2026-03-29T03:00:00Z", "2026-03-29T06:00:00Z"},
		// Fall back on 2026-10-25 at 01:00 UTC: the night is an hour longer; the end is 07:00 GMT = 07:00Z.
		{"fall back night", quiet("Europe/London", 22*60, 7*60, allDays), "2026-10-25T01:30:00Z", "2026-10-25T07:00:00Z"},
		// A half-hour zone.
		{"Kolkata", quiet("Asia/Kolkata", 22*60, 7*60, allDays), "2026-03-10T17:00:00Z", "2026-03-11T01:30:00Z"}, // 22:30 IST
	} {
		t.Run(c.name, func(t *testing.T) {
			end, ok := c.sc.InQuiet(mustTime(t, c.now))
			if c.inEnd == "" {
				if ok {
					t.Fatalf("quiet until %v, want not quiet", end)
				}
				return
			}
			if !ok || !end.Equal(mustTime(t, c.inEnd)) {
				t.Fatalf("quiet = %v until %v, want until %s", ok, end, c.inEnd)
			}
		})
	}
	// No window, or no zone: never quiet.
	if _, ok := notify.DefaultSchedule.InQuiet(time.Now()); ok {
		t.Fatal("the default schedule is quiet")
	}
}

func TestDecide(t *testing.T) {
	hourly := notify.Schedule{Delivery: notify.DeliveryHourly, Zone: "Europe/London", QuietStart: -1, QuietEnd: -1, QuietDays: allDays}
	daily := notify.Schedule{Delivery: notify.DeliveryDaily, DigestHour: 8, Zone: "America/New_York", QuietStart: -1, QuietEnd: -1, QuietDays: allDays}
	for _, c := range []struct {
		name    string
		sc      notify.Schedule
		now, at string
		held    bool
		action  notify.Action
		until   string
	}{
		{"immediate sends now", notify.DefaultSchedule, "2026-03-10T10:20:00Z", "2026-03-10T10:19:00Z", false, notify.SendNow, ""},
		{"hourly: made after the slot waits", hourly, "2026-03-10T10:20:00Z", "2026-03-10T10:05:00Z", false, notify.Hold, "2026-03-10T11:00:00Z"},
		{"hourly: made before the slot is due", hourly, "2026-03-10T11:00:00Z", "2026-03-10T10:05:00Z", false, notify.SendDigest, ""},
		{"hourly: made at the slot waits", hourly, "2026-03-10T11:00:00Z", "2026-03-10T11:00:00Z", false, notify.Hold, "2026-03-10T12:00:00Z"},
		{"daily: 08:00 EDT is 12:00Z", daily, "2026-03-10T11:59:00Z", "2026-03-10T11:00:00Z", false, notify.Hold, "2026-03-10T12:00:00Z"},
		{"daily: due at the hour", daily, "2026-03-10T12:00:00Z", "2026-03-10T11:00:00Z", false, notify.SendDigest, ""},
		{"daily: made after the hour waits a day", daily, "2026-03-10T12:30:00Z", "2026-03-10T12:10:00Z", false, notify.Hold, "2026-03-11T12:00:00Z"},
		// DST: New York springs forward on 2026-03-08. 08:00 EST on the 7th is 13:00Z; on the 8th it is 12:00Z.
		{"daily across spring forward", daily, "2026-03-07T20:00:00Z", "2026-03-07T19:00:00Z", false, notify.Hold, "2026-03-08T12:00:00Z"},
		// Fall back 2026-11-01: 08:00 EDT on Oct 31 is 12:00Z, on Nov 1 it is 13:00Z.
		{"daily across fall back", daily, "2026-10-31T20:00:00Z", "2026-10-31T19:00:00Z", false, notify.Hold, "2026-11-01T13:00:00Z"},
		{"a held row goes out as a digest in immediate mode", notify.DefaultSchedule, "2026-03-10T10:20:00Z", "2026-03-10T09:00:00Z", true, notify.SendDigest, ""},
		{"quiet beats a slot", func() notify.Schedule { s := hourly; s.QuietStart, s.QuietEnd = 22*60, 7*60; return s }(),
			"2026-03-10T23:00:00Z", "2026-03-10T21:00:00Z", false, notify.Hold, "2026-03-11T07:00:00Z"},
		{"quiet holds a digest row too", func() notify.Schedule { s := hourly; s.QuietStart, s.QuietEnd = 22*60, 7*60; return s }(),
			"2026-03-10T23:00:00Z", "2026-03-10T21:00:00Z", true, notify.Hold, "2026-03-11T07:00:00Z"},
		{"quiet in immediate mode holds", quiet("Europe/London", 22*60, 7*60, allDays), "2026-03-10T23:00:00Z", "2026-03-10T22:59:00Z", false, notify.Hold, "2026-03-11T07:00:00Z"},
		{"a zone that does not load sends now", notify.Schedule{Delivery: notify.DeliveryDaily, Zone: "Not/AZone", QuietStart: -1, QuietEnd: -1, QuietDays: allDays},
			"2026-03-10T12:00:00Z", "2026-03-10T11:00:00Z", false, notify.SendNow, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := c.sc.Decide(mustTime(t, c.now), mustTime(t, c.at), c.held, true)
			if d.Action != c.action {
				t.Fatalf("action = %v, want %v (%+v)", d.Action, c.action, d)
			}
			if c.until != "" && !d.Until.Equal(mustTime(t, c.until)) {
				t.Fatalf("until = %v, want %s", d.Until, c.until)
			}
		})
	}
}

// A half-hour zone: the hourly digest follows the LOCAL hour.
func TestDecideHourlyHalfHourZone(t *testing.T) {
	sc := notify.Schedule{Delivery: notify.DeliveryHourly, Zone: "Asia/Kolkata", QuietStart: -1, QuietEnd: -1, QuietDays: allDays}
	// 10:20Z is 15:50 IST: the local hour started at 15:00 IST = 09:30Z; the next is 16:00 IST = 10:30Z.
	d := sc.Decide(mustTime(t, "2026-03-10T10:20:00Z"), mustTime(t, "2026-03-10T10:00:00Z"), false, true)
	if d.Action != notify.Hold || !d.Until.Equal(mustTime(t, "2026-03-10T10:30:00Z")) {
		t.Fatalf("%+v", d)
	}
}

// Hourly across the fall-back hour: each local hour is one slot, the repeated one included.
func TestDecideHourlyFallBack(t *testing.T) {
	sc := notify.Schedule{Delivery: notify.DeliveryHourly, Zone: "Europe/London", QuietStart: -1, QuietEnd: -1, QuietDays: allDays}
	// 2026-10-25 01:30Z is 01:30 GMT, the second 01:xx; its slot started at 01:00Z.
	d := sc.Decide(mustTime(t, "2026-10-25T01:30:00Z"), mustTime(t, "2026-10-25T01:10:00Z"), false, true)
	if d.Action != notify.Hold || !d.Until.Equal(mustTime(t, "2026-10-25T02:00:00Z")) {
		t.Fatalf("%+v", d)
	}
	d = sc.Decide(mustTime(t, "2026-10-25T02:00:00Z"), mustTime(t, "2026-10-25T01:10:00Z"), false, true)
	if d.Action != notify.SendDigest {
		t.Fatalf("%+v", d)
	}
}

func TestParseQuietAndValidate(t *testing.T) {
	st, en, days, err := notify.ParseQuiet(notify.QuietHours{Start: "22:00", End: "07:30", Days: []int{5, 6, 0}})
	if err != nil || st != 22*60 || en != 7*60+30 || days != 1<<5|1<<6|1 {
		t.Fatalf("%d %d %b %v", st, en, days, err)
	}
	for _, bad := range []notify.QuietHours{
		{Start: "24:00", End: "07:00", Days: []int{1}},
		{Start: "9:00", End: "07:00", Days: []int{1}},
		{Start: "22:00", End: "22:00", Days: []int{1}},
		{Start: "22:00", End: "07:00", Days: nil},
		{Start: "22:00", End: "07:00", Days: []int{7}},
		{Start: "ab:cd", End: "07:00", Days: []int{1}},
	} {
		if _, _, _, err := notify.ParseQuiet(bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	ok := notify.Schedule{Delivery: notify.DeliveryDaily, DigestHour: 8, Zone: "Europe/London", QuietStart: -1, QuietEnd: -1, QuietDays: allDays}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, sc := range map[string]notify.Schedule{
		"no zone for a digest": {Delivery: notify.DeliveryHourly, QuietStart: -1, QuietEnd: -1, QuietDays: allDays},
		"no zone for quiet":    {Delivery: notify.DeliveryImmediate, QuietStart: 60, QuietEnd: 120, QuietDays: allDays},
		"bad zone":             {Delivery: notify.DeliveryHourly, Zone: "Mars/Olympus", QuietStart: -1, QuietEnd: -1, QuietDays: allDays},
		"Local is not IANA":    {Delivery: notify.DeliveryHourly, Zone: "Local", QuietStart: -1, QuietEnd: -1, QuietDays: allDays},
		"bad mode":             {Delivery: "weekly", Zone: "Europe/London", QuietStart: -1, QuietEnd: -1, QuietDays: allDays},
		"bad hour":             {Delivery: notify.DeliveryDaily, DigestHour: 24, Zone: "Europe/London", QuietStart: -1, QuietEnd: -1, QuietDays: allDays},
	} {
		if err := sc.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := notify.DefaultSchedule.Validate(); err != nil {
		t.Fatal(err)
	}
}

// A kind the digest does not render (T97 #26): quiet hours hold it, a mode or a hold never routes it to a digest.
func TestDecideUnknownKind(t *testing.T) {
	hourly := notify.Schedule{Delivery: notify.DeliveryHourly, Zone: "Europe/London", QuietStart: -1, QuietEnd: -1, QuietDays: allDays}
	d := hourly.Decide(mustTime(t, "2026-03-10T10:20:00Z"), mustTime(t, "2026-03-10T10:05:00Z"), false, false)
	if d.Action != notify.SendNow {
		t.Fatalf("hourly mode held or digested an unknown kind: %+v", d)
	}
	d = hourly.Decide(mustTime(t, "2026-03-10T10:20:00Z"), mustTime(t, "2026-03-10T09:05:00Z"), true, false)
	if d.Action != notify.SendNow {
		t.Fatalf("a held unknown kind went to a digest: %+v", d)
	}
	q := quiet("Europe/London", 22*60, 7*60, allDays)
	d = q.Decide(mustTime(t, "2026-03-10T23:00:00Z"), mustTime(t, "2026-03-10T22:59:00Z"), false, false)
	if d.Action != notify.Hold || !d.Until.Equal(mustTime(t, "2026-03-11T07:00:00Z")) {
		t.Fatalf("quiet hours must hold an unknown kind: %+v", d)
	}
	// After the window: single-mail path, not a digest.
	d = q.Decide(mustTime(t, "2026-03-11T07:00:00Z"), mustTime(t, "2026-03-10T22:59:00Z"), true, false)
	if d.Action != notify.SendNow {
		t.Fatalf("%+v", d)
	}
}

// Digest hour 02:00 on the spring-forward day in New York (02:00 does not exist on 2026-03-08):
// the slot is a valid later instant, the digest goes out once, and the next day is normal.
func TestDecideDailyHourInASpringForwardGap(t *testing.T) {
	sc := notify.Schedule{Delivery: notify.DeliveryDaily, DigestHour: 2, Zone: "America/New_York", QuietStart: -1, QuietEnd: -1, QuietDays: allDays}
	created := mustTime(t, "2026-03-08T04:00:00Z") // 23:00 EST on the 7th
	now := mustTime(t, "2026-03-08T04:30:00Z")
	d := sc.Decide(now, created, false, true)
	if d.Action != notify.SendDigest && d.Action != notify.Hold {
		t.Fatalf("%+v", d)
	}
	if d.Action == notify.Hold {
		// The slot of the gap day lies after now and within two hours of 02:00 EST (07:00Z).
		if !d.Until.After(now) || d.Until.After(mustTime(t, "2026-03-08T09:00:00Z")) {
			t.Fatalf("slot %v", d.Until)
		}
		// At that instant the row is due, and a row made after it waits for tomorrow's 02:00 EDT (06:00Z).
		if got := sc.Decide(d.Until, created, false, true); got.Action != notify.SendDigest {
			t.Fatalf("at the slot: %+v", got)
		}
		after := sc.Decide(d.Until.Add(time.Minute), d.Until.Add(30*time.Second), false, true)
		if after.Action != notify.Hold || !after.Until.Equal(mustTime(t, "2026-03-09T06:00:00Z")) {
			t.Fatalf("after the slot: %+v", after)
		}
	}
}

// A quiet window that starts at 01:30 on the London spring-forward day (01:30 does not exist):
// it is quiet inside the night, ends at 07:00 BST, and is not quiet after it.
func TestQuietWindowStartingInASpringForwardGap(t *testing.T) {
	sc := quiet("Europe/London", 1*60+30, 7*60, allDays)
	end, ok := sc.InQuiet(mustTime(t, "2026-03-29T03:00:00Z")) // 04:00 BST
	if !ok || !end.Equal(mustTime(t, "2026-03-29T06:00:00Z")) {
		t.Fatalf("inside: %v %v", ok, end)
	}
	if _, ok := sc.InQuiet(mustTime(t, "2026-03-29T06:00:00Z")); ok {
		t.Fatal("quiet at the end")
	}
	if _, ok := sc.InQuiet(mustTime(t, "2026-03-29T12:00:00Z")); ok {
		t.Fatal("quiet at noon")
	}
}

// Two quiet windows (LAUN-379, T129 #1, #2): their own weekdays and times, and
// the end of a run of touching windows.
func TestTwoQuietWindows(t *testing.T) {
	const weekdays = 1<<1 | 1<<2 | 1<<3 | 1<<4 | 1<<5 // Mon to Fri
	const weekend = 1<<6 | 1<<0                       // Sat, Sun
	two := notify.Schedule{Delivery: notify.DeliveryImmediate, Zone: "Europe/London",
		QuietStart: 22 * 60, QuietEnd: 7 * 60, QuietDays: weekdays,
		Quiet2Start: 23 * 60, Quiet2End: 9 * 60, Quiet2Days: weekend}
	for _, c := range []struct{ name, now, end string }{
		// Tue 2026-03-10 23:00: the weekday window, to 07:00 next day.
		{"weekday night", "2026-03-10T23:00:00Z", "2026-03-11T07:00:00Z"},
		// Sat 2026-03-14 22:30 is before the weekend window (23:00) and Saturday is not a weekday start.
		{"weekend evening before its window", "2026-03-14T22:30:00Z", ""},
		{"weekend night", "2026-03-14T23:30:00Z", "2026-03-15T09:00:00Z"},
		{"sunday morning at 08:00 is quiet", "2026-03-15T08:00:00Z", "2026-03-15T09:00:00Z"},
		// Fri night starts the weekday window (to Sat 07:00); the weekend window starts Sat 23:00.
		{"friday night", "2026-03-13T23:00:00Z", "2026-03-14T07:00:00Z"},
		{"saturday 08:00 is free", "2026-03-14T08:00:00Z", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			end, ok := two.InQuiet(mustTime(t, c.now))
			if c.end == "" {
				if ok {
					t.Fatalf("quiet until %v", end)
				}
				return
			}
			if !ok || !end.Equal(mustTime(t, c.end)) {
				t.Fatalf("quiet=%v until %v, want %s", ok, end, c.end)
			}
		})
	}
	// Touching and overlapping windows: the quiet time runs to the end of the later one.
	touch := notify.Schedule{Delivery: notify.DeliveryImmediate, Zone: "Europe/London",
		QuietStart: 22 * 60, QuietEnd: 7 * 60, QuietDays: allDays,
		Quiet2Start: 7 * 60, Quiet2End: 9 * 60, Quiet2Days: allDays}
	if end, ok := touch.InQuiet(mustTime(t, "2026-03-10T23:00:00Z")); !ok || !end.Equal(mustTime(t, "2026-03-11T09:00:00Z")) {
		t.Fatalf("touching: %v %v", ok, end)
	}
	overlap := touch
	overlap.Quiet2Start, overlap.Quiet2End = 6*60, 10*60
	if end, ok := overlap.InQuiet(mustTime(t, "2026-03-10T23:00:00Z")); !ok || !end.Equal(mustTime(t, "2026-03-11T10:00:00Z")) {
		t.Fatalf("overlap: %v %v", ok, end)
	}
	// A held digest row goes to the end of the run.
	d := touch.Decide(mustTime(t, "2026-03-10T23:00:00Z"), mustTime(t, "2026-03-10T22:30:00Z"), false, true)
	if d.Action != notify.Hold || !d.Until.Equal(mustTime(t, "2026-03-11T09:00:00Z")) {
		t.Fatalf("decide %+v", d)
	}
	// The second window needs the first, and the wire form round-trips.
	bad := two
	bad.QuietStart, bad.QuietEnd = -1, -1
	if err := bad.Validate(); err == nil {
		t.Fatal("a second window without the first was accepted")
	}
	if err := two.Validate(); err != nil {
		t.Fatal(err)
	}
	if q := two.Quiet2Of(); q == nil || q.Start != "23:00" || q.End != "09:00" || len(q.Days) != 2 {
		t.Fatalf("wire %+v", q)
	}
	if notify.DefaultSchedule.Quiet2Of() != nil {
		t.Fatal("default has a second window")
	}
}
