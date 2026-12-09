package audit

import (
	"encoding/base64"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The feed types are written in three places: FeedTypes, db/queries/audit.sql
// and migration 0180 (the index). They must be the same list.
func TestFeedTypesMatchSQLAndIndex(t *testing.T) {
	re := regexp.MustCompile(`'([a-z_]+\.[a-z_]+)'`)
	for _, f := range []struct{ file, from, to string }{
		{"../../db/queries/audit.sql", "-- name: ListAuditFeedRows", "-- name: ListPlatformAuditRows"},
		{"../../db/migrations/0180_audit_log.up.sql", "CREATE INDEX events_audit_idx", ";"},
	} {
		b, err := os.ReadFile(f.file)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		s = s[strings.Index(s, f.from):]
		start := strings.Index(s, "IN (")
		s = s[start : start+strings.Index(s[start:], ")")]
		var got []string
		for _, m := range re.FindAllStringSubmatch(s, -1) {
			got = append(got, m[1])
		}
		if !slices.Equal(got, FeedTypes) {
			t.Errorf("%s: types %v, want %v", f.file, got, FeedTypes)
		}
	}
}

func TestFilterCheck(t *testing.T) {
	for _, tt := range []struct {
		f  Filter
		ok bool
	}{
		{Filter{}, true},
		{Filter{Action: TokenCreated}, true},
		{Filter{Action: "team.updated"}, true},
		{Filter{Action: "nope"}, false},
		{Filter{Action: PlatformAdminAdded}, false}, // install-level word on the org log
		{Filter{Limit: 201}, false},
		{Filter{Limit: -1}, false},
	} {
		f := tt.f
		if err := f.check(orgFilterActions()); (err == nil) != tt.ok {
			t.Errorf("%+v: err %v", tt.f, err)
		}
	}
	f := Filter{Action: "backup.destination_added"}
	if err := f.check(installFilterActions()); err != nil {
		t.Errorf("a backup action: %v", err)
	}
}

func TestCursorRoundTrip(t *testing.T) {
	it := Item{At: time.Date(2026, 11, 19, 1, 2, 3, 456789000, time.UTC), key: "a" + uuid.NewString()}
	at, key, err := decodeCursor(encodeCursor(it))
	if err != nil || !at.Equal(it.At) || *key != it.key {
		t.Fatalf("%v %v %v", at, key, err)
	}
	for _, bad := range []string{"%%%", "e30", "MXxh"[:2]} {
		if _, _, err := decodeCursor(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestFinishOrdersAndCuts(t *testing.T) {
	t0 := time.Now()
	items := []Item{{key: "a1", At: t0}, {key: "e2", At: t0}, {key: "a3", At: t0.Add(time.Second)}}
	p := finish(items, 2)
	if len(p.Items) != 2 || p.Items[0].key != "a3" || p.Items[1].key != "e2" || p.NextCursor == nil {
		t.Fatalf("%+v", p)
	}
	if p := finish(nil, 5); p.Items == nil || p.NextCursor != nil {
		t.Fatalf("empty page %+v", p)
	}
}

func TestCursorStrict(t *testing.T) {
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	key := "a" + uuid.NewString()
	good := enc("1800000000000000|" + key)
	if _, _, err := decodeCursor(good); err != nil {
		t.Fatalf("good cursor: %v", err)
	}
	for name, c := range map[string]string{
		"trailing text": enc("1800000000000000|" + key + "x"),
		"nul":           enc("1800000000000000|" + key + "\x00"),
		"no key":        enc("1800000000000000|"),
		"sign":          enc("+1800000000000000|" + key),
		"leading zero":  enc("01800000000000000|" + key),
		"year 1970":     enc("1000|" + key),
		"year 9999+":    enc("999999999999999999|" + key),
		"space":         enc("1800000000000000 |" + key),
		"bad key":       enc("1800000000000000|zz"),
		"seq key short": enc("1800000000000000|e123"),
		"padded base64": good + "=",
		"huge":          strings.Repeat("A", 300),
	} {
		if _, _, err := decodeCursor(c); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, _, err := decodeCursor(enc("1800000000000000|e" + strings.Repeat("0", 20))); err != nil {
		t.Errorf("a feed key: %v", err)
	}
}

func TestBucket(t *testing.T) {
	for in, want := range map[int]string{30: "d30", 31: "d90", 90: "d90", 91: "d180", 365: "d365", 366: "d730", 731: "d3650", 3650: "d3650"} {
		if got := bucket(in); got != want {
			t.Errorf("bucket(%d) = %s, want %s", in, got, want)
		}
	}
}

func TestSettingsOf(t *testing.T) {
	now := time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC)
	p, soon, past := int32(30), now.Add(time.Hour), now.Add(-time.Hour)
	if st := settingsOf(365, nil, nil, now); st.RetentionDays != 365 || st.PendingDays != nil {
		t.Fatalf("%+v", st)
	}
	if st := settingsOf(365, &p, &soon, now); st.RetentionDays != 365 || st.PendingDays == nil || *st.PendingDays != 30 {
		t.Fatalf("%+v", st)
	}
	if st := settingsOf(365, &p, &past, now); st.RetentionDays != 30 || st.PendingDays != nil {
		t.Fatalf("%+v", st)
	}
	if st := settingsOf(365, &p, &now, now); st.RetentionDays != 30 { // at the time: in force
		t.Fatalf("%+v", st)
	}
}

// collectExport: a total under, exactly at and just over the cap, with a page
// size that does not divide the cap (a short last page must not slip past it).
func TestCollectExportCap(t *testing.T) {
	const max, page = 250, 200
	for _, tc := range []struct {
		total     int
		wantRows  int
		wantTrunc bool
	}{{249, 249, false}, {250, 250, false}, {251, 250, true}, {400, 250, true}, {0, 0, false}} {
		list := func(cursor string) (Page, error) {
			from := 0
			if cursor != "" {
				from, _ = strconv.Atoi(cursor)
			}
			end := min(from+page, tc.total)
			p := Page{Items: make([]Item, end-from)}
			if end < tc.total {
				c := strconv.Itoa(end)
				p.NextCursor = &c
			}
			return p, nil
		}
		items, trunc, err := collectExport(max, list)
		if err != nil || len(items) != tc.wantRows || trunc != tc.wantTrunc {
			t.Errorf("total %d: rows %d truncated %v err %v, want %d %v", tc.total, len(items), trunc, err, tc.wantRows, tc.wantTrunc)
		}
	}
}
