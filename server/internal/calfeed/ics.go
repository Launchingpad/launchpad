// Package calfeed makes the cycle calendar feed (LAUN-269,
// docs/internal/decisions-T77-cycle-calendar-feed.md): the .ics text of a
// member's cycles and the secret URL token that lets a calendar app fetch it.
package calfeed

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Cycle is one cycle in the feed. It holds no issue, no person and no
// description: only what a fixed event needs.
type Cycle struct {
	ID       uuid.UUID
	Number   int
	Name     string // "" when the cycle has no name
	StartsAt time.Time
	EndsAt   time.Time
	Updated  time.Time
	TeamKey  string
	Timezone string // the team's cycle time zone; an unknown one is UTC
	OrgSlug  string
}

// foldLimit is the most octets of one content line, CRLF not counted
// (RFC 5545 section 3.1).
const foldLimit = 75

// escapeText makes a value fit a TEXT property (RFC 5545 section 3.3.11):
// control characters, which include CR and LF, become one space, so a value
// can never end its line or start another property; then backslash, semicolon
// and comma are escaped.
func escapeText(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToValidUTF8(s, "�") {
		if r < 0x20 || r == 0x7f || r == 0x85 || r == 0x2028 || r == 0x2029 {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		switch r {
		case '\\', ';', ',':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// fold writes one content line as RFC 5545 section 3.1 asks: at most 75
// octets, then CRLF plus one space and the rest. A UTF-8 sequence is never
// cut.
func fold(b *strings.Builder, line string) {
	limit := foldLimit
	for len(line) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(line[cut]) {
			cut--
		}
		b.WriteString(line[:cut])
		b.WriteString("\r\n ")
		line = line[cut:]
		limit = foldLimit - 1 // the leading space counts
	}
	b.WriteString(line)
	b.WriteString("\r\n")
}

func utcStamp(t time.Time) string { return t.UTC().Format("20060102T150405Z") }

// days returns the first day of the event and the day AFTER its last (DTEND of
// an all-day event is exclusive), in the team's time zone. A cycle ends at the
// midnight of the next one, so its end date is the exclusive end as it is; an
// end that is not a midnight counts that day too; an event is at least a day.
func days(c Cycle) (start, end time.Time) {
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		loc = time.UTC
	}
	s, e := c.StartsAt.In(loc), c.EndsAt.In(loc)
	start = time.Date(s.Year(), s.Month(), s.Day(), 0, 0, 0, 0, time.UTC)
	end = time.Date(e.Year(), e.Month(), e.Day(), 0, 0, 0, 0, time.UTC)
	if e.Hour() != 0 || e.Minute() != 0 || e.Second() != 0 || e.Nanosecond() != 0 {
		end = end.AddDate(0, 0, 1)
	}
	if !end.After(start) {
		end = start.AddDate(0, 0, 1)
	}
	return start, end
}

// Render makes the calendar text. baseURL is PUBLIC_BASE_URL without a final
// slash; with none, the events carry no URL. The output is a function of the
// cycles only (DTSTAMP is the cycle's own update time), so equal input gives
// equal bytes and a stable ETag.
func Render(cycles []Cycle, baseURL string) []byte {
	var b strings.Builder
	line := func(s string) { fold(&b, s) }
	line("BEGIN:VCALENDAR")
	line("VERSION:2.0")
	line("PRODID:-//Launchpad//Cycle calendar//EN")
	line("CALSCALE:GREGORIAN")
	line("METHOD:PUBLISH")
	line("X-WR-CALNAME:Launchpad cycles")
	line("REFRESH-INTERVAL;VALUE=DURATION:PT1H")
	line("X-PUBLISHED-TTL:PT1H")
	for _, c := range cycles {
		start, end := days(c)
		summary := fmt.Sprintf("%s cycle %d", c.TeamKey, c.Number)
		if c.Name != "" {
			summary += ": " + c.Name
		}
		line("BEGIN:VEVENT")
		line("UID:cycle-" + c.ID.String() + "@launchpad")
		line("DTSTAMP:" + utcStamp(c.Updated))
		line("LAST-MODIFIED:" + utcStamp(c.Updated))
		line("DTSTART;VALUE=DATE:" + start.Format("20060102"))
		line("DTEND;VALUE=DATE:" + end.Format("20060102"))
		line("SUMMARY:" + escapeText(summary))
		line("DESCRIPTION:" + escapeText(fmt.Sprintf("Cycle %d of team %s.", c.Number, c.TeamKey)))
		if baseURL != "" {
			line("URL:" + baseURL + "/" + c.OrgSlug + "/team/" + c.TeamKey + "/cycle/" + fmt.Sprint(c.Number))
		}
		line("TRANSP:TRANSPARENT")
		line("END:VEVENT")
	}
	line("END:VCALENDAR")
	return []byte(b.String())
}
