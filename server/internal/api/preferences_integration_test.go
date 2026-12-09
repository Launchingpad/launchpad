package api

import (
	"context"
	"strings"
	"testing"

	"devops/internal/notify"
)

// The caller's display preferences (LAUN-235, docs/internal/decisions-T42-themes.md).

const prefPath = "/api/v1/me/preferences"

func (e *env) prefs(token string) notify.Preferences {
	e.t.Helper()
	var p notify.Preferences
	e.must(200, e.do("GET", prefPath, token, nil)).json(e.t, &p)
	return p
}

func TestPreferences_StoreAndDefault(t *testing.T) {
	e := newEnv(t)
	if p := e.prefs(e.chen); p.Theme != "linear" {
		t.Fatalf("default = %+v", p)
	}
	for _, th := range []string{"paper", "terminal", "linear", "terminal"} {
		var p notify.Preferences
		e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{"theme": th})).json(t, &p)
		if p.Theme != th {
			t.Fatalf("put %s answered %+v", th, p)
		}
		if g := e.prefs(e.chen); g.Theme != th {
			t.Fatalf("get after %s = %+v", th, g)
		}
	}
	// A repeat is a no-op.
	e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{"theme": "terminal"}))
	if n := e.countRows(`SELECT count(*) FROM user_preferences`); n != 1 {
		t.Fatalf("rows %d", n)
	}
	// Own row only: another person still has the default.
	pat := e.newHuman("pat", "pat@example.com", "member")
	patTok, _ := e.newToken(pat.ID, tokenOpts{pin: &e.orgID})
	if p := e.prefs(patTok); p.Theme != "linear" {
		t.Fatalf("other person sees %+v", p)
	}
	// No event.
	if n := e.countRows(`SELECT count(*) FROM events WHERE type LIKE '%pref%' OR type LIKE '%theme%'`); n != 0 {
		t.Fatalf("events %d", n)
	}
}

func TestPreferences_Validation(t *testing.T) {
	e := newEnv(t)
	for _, body := range []any{
		map[string]any{"theme": "studio"},
		map[string]any{"theme": "Linear"},
		map[string]any{"theme": ""},
		map[string]any{"theme": nil},
		map[string]any{},
	} {
		r := e.do("PUT", prefPath, e.chen, body)
		if r.status != 400 || r.errCode(t) != "validation_failed" {
			t.Fatalf("%v: %d %s", body, r.status, r.body)
		}
	}
	// A body of the wrong shape is refused by the decoder.
	for _, body := range []any{map[string]any{"theme": 3}, map[string]any{"theme": "paper", "extra": true}} {
		r := e.do("PUT", prefPath, e.chen, body)
		if r.status != 400 || r.errCode(t) != "bad_request" {
			t.Fatalf("%v: %d %s", body, r.status, r.body)
		}
	}
	if p := e.prefs(e.chen); p.Theme != "linear" {
		t.Fatalf("a refused write was stored: %+v", p)
	}
	if n := e.countRows(`SELECT count(*) FROM user_preferences`); n != 0 {
		t.Fatalf("rows %d", n)
	}
	// The CHECK is the backstop.
	chen := e.user("chen")
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO user_preferences (user_id, theme) VALUES ($1, 'studio')`, chen.ID); err == nil {
		t.Fatal("CHECK let studio in")
	}
}

func TestPreferences_AgentsAndScopes(t *testing.T) {
	e := newEnv(t)
	for _, m := range []string{"GET", "PUT"} {
		r := e.do(m, prefPath, e.claude, map[string]any{"theme": "paper"})
		if r.status != 403 || r.errCode(t) != "forbidden" || !strings.Contains(string(r.body), "display preferences are not available to agent users") {
			t.Fatalf("agent %s: %d %s", m, r.status, r.body)
		}
	}
	if n := e.countRows(`SELECT count(*) FROM user_preferences`); n != 0 {
		t.Fatalf("agent stored a row: %d", n)
	}
	chen := e.user("chen")
	ro, _ := e.newToken(chen.ID, tokenOpts{pin: &e.orgID, scopes: []string{"read"}})
	e.must(200, e.do("GET", prefPath, ro, nil))
	if r := e.do("PUT", prefPath, ro, map[string]any{"theme": "paper"}); r.status != 403 || r.errCode(t) != "insufficient_scope" {
		t.Fatalf("read token: %d %s", r.status, r.body)
	}
	e.must(401, e.do("GET", prefPath, "", nil))
	e.must(401, e.do("PUT", prefPath, "", map[string]any{"theme": "paper"}))
}

// The theme is per person and install-wide: the same value through a token of
// either org, and a person in another org never sees or changes it.
func TestPreferences_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "member")
	acmeTok, _ := e.newToken(chen.ID, tokenOpts{pin: &acmeID})
	e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{"theme": "paper"}))
	if p := e.prefs(acmeTok); p.Theme != "paper" {
		t.Fatalf("acme token sees %+v", p)
	}
	// Another person.
	sam := e.newHuman("sam", "sam@example.com", "member")
	samTok, _ := e.newToken(sam.ID, tokenOpts{pin: &e.orgID})
	e.must(200, e.do("PUT", prefPath, samTok, map[string]any{"theme": "terminal"}))
	if p := e.prefs(e.chen); p.Theme != "paper" {
		t.Fatalf("another person changed chen's theme: %+v", p)
	}
	if p := e.prefs(samTok); p.Theme != "terminal" {
		t.Fatalf("sam = %+v", p)
	}
}

// "What's new" seen mark (LAUN-213, decisions-T52-whats-new.md): stored on the same row, a partial PUT,
// own row only, no event.
func TestPreferences_WhatsNewSeen(t *testing.T) {
	e := newEnv(t)
	if p := e.prefs(e.chen); p.WhatsNewSeen != nil {
		t.Fatalf("default = %+v", p)
	}
	var p notify.Preferences
	e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{"theme": "paper"})).json(t, &p)
	e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{"whatsNewSeen": "2026-11-18-whats-new"})).json(t, &p)
	if p.Theme != "paper" || p.WhatsNewSeen == nil || *p.WhatsNewSeen != "2026-11-18-whats-new" {
		t.Fatalf("put answered %+v", p)
	}
	// A theme write leaves the mark alone.
	e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{"theme": "terminal"}))
	if g := e.prefs(e.chen); g.Theme != "terminal" || g.WhatsNewSeen == nil || *g.WhatsNewSeen != "2026-11-18-whats-new" {
		t.Fatalf("get = %+v", g)
	}
	// Both in one body.
	e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{"theme": "linear", "whatsNewSeen": "v2"})).json(t, &p)
	if p.Theme != "linear" || *p.WhatsNewSeen != "v2" {
		t.Fatalf("both = %+v", p)
	}
	for _, bad := range []string{"", "Upper", "has space", "-lead", strings.Repeat("a", 65)} {
		r := e.do("PUT", prefPath, e.chen, map[string]any{"whatsNewSeen": bad})
		if r.status != 400 || r.errCode(t) != "validation_failed" {
			t.Fatalf("%q: %d %s", bad, r.status, r.body)
		}
	}
	// Another person does not see it; an agent is refused.
	pat := e.newHuman("pat", "pat@example.com", "member")
	patTok, _ := e.newToken(pat.ID, tokenOpts{pin: &e.orgID})
	if g := e.prefs(patTok); g.WhatsNewSeen != nil {
		t.Fatalf("other person sees %+v", g)
	}
	if r := e.do("PUT", prefPath, e.claude, map[string]any{"whatsNewSeen": "v3"}); r.status != 403 {
		t.Fatalf("agent: %d %s", r.status, r.body)
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE type LIKE '%pref%' OR type LIKE '%whats%'`); n != 0 {
		t.Fatalf("events %d", n)
	}
}

// LAUN-297 (docs/internal/decisions-T65-account-preferences.md): the account preferences share the row.

func TestPreferences_AccountDefaultsAndPartialWrites(t *testing.T) {
	e := newEnv(t)
	d := e.prefs(e.chen)
	if d.HomeView != "issues" || d.FirstDayOfWeek != 0 || d.NameDisplay != "full" || d.SubmitKey != "mod-enter" ||
		d.AutoAssignNew || d.AutoAssignStart || d.FontSize != "default" || d.UnderlineLinks || d.PointerCursor ||
		d.ConvertEmoticons || d.Density != "default" || d.DateFormat != "iso" || d.TimeFormat != "auto" || d.TimeZone != "auto" {
		t.Fatalf("defaults = %+v", d)
	}
	var p notify.Preferences
	e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{
		"homeView": "team:ORB", "firstDayOfWeek": 1, "nameDisplay": "username", "submitKey": "enter",
		"autoAssignNew": true, "autoAssignStart": true, "fontSize": "large", "underlineLinks": true, "pointerCursor": true,
		"convertEmoticons": true, "density": "compact", "dateFormat": "dmy", "timeFormat": "24h", "timeZone": "Europe/London",
	})).json(t, &p)
	want := notify.Preferences{Theme: "linear", HomeView: "team:ORB", FirstDayOfWeek: 1, NameDisplay: "username", SubmitKey: "enter",
		AutoAssignNew: true, AutoAssignStart: true, FontSize: "large", UnderlineLinks: true, PointerCursor: true,
		ConvertEmoticons: true, Density: "compact", DateFormat: "dmy", TimeFormat: "24h", TimeZone: "Europe/London"}
	if p != want {
		t.Fatalf("put answered %+v, want %+v", p, want)
	}
	// A partial write changes its own field only (a false switch counts as given).
	e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{"theme": "paper", "autoAssignNew": false})).json(t, &p)
	want.Theme, want.AutoAssignNew = "paper", false
	if p != want || e.prefs(e.chen) != want {
		t.Fatalf("partial = %+v, want %+v", p, want)
	}
	e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{"whatsNewSeen": "2026-11-18-x"}))
	if g := e.prefs(e.chen); g.Theme != "paper" || g.HomeView != "team:ORB" || g.WhatsNewSeen == nil {
		t.Fatalf("a mark write dropped a field: %+v", g)
	}
	// Own row only, and no event.
	pat := e.newHuman("pat", "pat@example.com", "member")
	patTok, _ := e.newToken(pat.ID, tokenOpts{pin: &e.orgID})
	if o := e.prefs(patTok); o.HomeView != "issues" || o.FontSize != "default" {
		t.Fatalf("other person sees %+v", o)
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE type LIKE '%pref%'`); n != 0 {
		t.Fatalf("events %d", n)
	}
}

func TestPreferences_AccountValidation(t *testing.T) {
	e := newEnv(t)
	for _, body := range []map[string]any{
		{"homeView": "team:orb"}, {"homeView": "team:"}, {"homeView": "settings"}, {"homeView": ""}, {"homeView": "team:ABCDEFGHIJK"},
		{"firstDayOfWeek": 2}, {"firstDayOfWeek": -1}, {"firstDayOfWeek": 7},
		{"nameDisplay": "nick"}, {"submitKey": "shift-enter"}, {"fontSize": "huge"},
		{"density": "tiny"}, {"dateFormat": "us"}, {"dateFormat": ""}, {"timeFormat": "13h"}, {"timeZone": "Mars/Olympus"}, {"timeZone": "Local"},
		{"timeZone": "../etc/passwd"}, {"timeZone": ""}, {"timeZone": "europe/london"},
	} {
		r := e.do("PUT", prefPath, e.chen, body)
		if r.status != 400 || r.errCode(t) != "validation_failed" {
			t.Fatalf("%v: %d %s", body, r.status, r.body)
		}
	}
	for _, body := range []map[string]any{{"firstDayOfWeek": "1"}, {"autoAssignNew": "yes"}, {"fontSize": 3}, {"dateFormat": 1}} {
		r := e.do("PUT", prefPath, e.chen, body)
		if r.status != 400 || r.errCode(t) != "bad_request" {
			t.Fatalf("%v: %d %s", body, r.status, r.body)
		}
	}
	if n := e.countRows(`SELECT count(*) FROM user_preferences`); n != 0 {
		t.Fatalf("a refused write stored a row: %d", n)
	}
	// The CHECKs are the backstop.
	chen := e.user("chen")
	for _, col := range []string{"home_view = 'x'", "first_day_of_week = 3", "name_display = 'x'", "submit_key = 'x'", "font_size = 'x'",
		"density = 'x'", "date_format = 'x'", "time_format = 'x'", "time_zone = '../x'"} {
		if _, err := e.pool.Exec(context.Background(), `INSERT INTO user_preferences (user_id) VALUES ($1)`, chen.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(context.Background(), `UPDATE user_preferences SET `+col+` WHERE user_id = $1`, chen.ID); err == nil {
			t.Fatalf("CHECK let %s in", col)
		}
		e.exec(`DELETE FROM user_preferences`)
	}
}

func TestPreferences_AccountAgentsRefused(t *testing.T) {
	e := newEnv(t)
	for _, m := range []string{"GET", "PUT"} {
		r := e.do(m, prefPath, e.claude, map[string]any{"homeView": "inbox"})
		if r.status != 403 || r.errCode(t) != "forbidden" {
			t.Fatalf("agent %s: %d %s", m, r.status, r.body)
		}
	}
}

// The inbox display options (LAUN-362, decisions-T133): stored on the same row, replaced as a whole, validated,
// own row only (a person in another org or with another account never sees them), no event, agents 403.
func TestPreferences_InboxPrefs(t *testing.T) {
	e := newEnv(t)
	if p := e.prefs(e.chen); p.InboxPrefs != nil {
		t.Fatalf("default = %+v", p)
	}
	good := map[string]any{"scope": "priority", "priorityKinds": []string{"assigned", "comment"}, "unreadFirst": true, "groupBy": "day", "badge": "dot"}
	var p notify.Preferences
	e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{"inboxPrefs": good})).json(t, &p)
	if p.Theme != "linear" || p.InboxPrefs == nil || *p.InboxPrefs.Scope != "priority" || *p.InboxPrefs.GroupBy != "day" || !*p.InboxPrefs.UnreadFirst || len(*p.InboxPrefs.PriorityKinds) != 2 {
		t.Fatalf("put = %+v", p)
	}
	// An empty kind list is a valid choice (Priority shows nothing).
	none := map[string]any{"scope": "all", "priorityKinds": []string{}, "unreadFirst": false, "groupBy": "none", "badge": "count"}
	e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{"inboxPrefs": none}))
	if g := e.prefs(e.chen); g.InboxPrefs == nil || len(*g.InboxPrefs.PriorityKinds) != 0 || *g.InboxPrefs.Scope != "all" {
		t.Fatalf("get = %+v", g)
	}
	// A theme PUT keeps them; an inbox PUT keeps the theme.
	e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{"theme": "paper"}))
	if g := e.prefs(e.chen); g.Theme != "paper" || g.InboxPrefs == nil {
		t.Fatalf("after theme = %+v", g)
	}
	e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{"inboxPrefs": good}))
	if g := e.prefs(e.chen); g.Theme != "paper" || *g.InboxPrefs.Badge != "dot" {
		t.Fatalf("after inbox = %+v", g)
	}
	// Refused: a missing field, an unknown value, a repeated or unknown kind.
	bad := func(mut func(m map[string]any)) map[string]any {
		m := map[string]any{}
		for k, v := range good {
			m[k] = v
		}
		mut(m)
		return m
	}
	for _, in := range []map[string]any{
		bad(func(m map[string]any) { delete(m, "badge") }),
		bad(func(m map[string]any) { m["scope"] = "everything" }),
		bad(func(m map[string]any) { m["groupBy"] = "team" }),
		bad(func(m map[string]any) { m["badge"] = "" }),
		bad(func(m map[string]any) { m["priorityKinds"] = []string{"assigned", "assigned"} }),
		bad(func(m map[string]any) { m["priorityKinds"] = []string{"review_request"} }),
		bad(func(m map[string]any) { m["priorityKinds"] = nil }),
	} {
		r := e.do("PUT", prefPath, e.chen, map[string]any{"inboxPrefs": in})
		if r.status != 400 || r.errCode(t) != "validation_failed" {
			t.Fatalf("%v: %d %s", in, r.status, r.body)
		}
	}
	r := e.do("PUT", prefPath, e.chen, map[string]any{"inboxPrefs": bad(func(m map[string]any) { m["extra"] = 1 })})
	if r.status != 400 || r.errCode(t) != "bad_request" {
		t.Fatalf("unknown field: %d %s", r.status, r.body)
	}
	// The CHECK is the backstop: an array, or a very large object.
	chen := e.user("chen")
	if _, err := e.pool.Exec(context.Background(), `UPDATE user_preferences SET inbox_prefs = '[]'::jsonb WHERE user_id = $1`, chen.ID); err == nil {
		t.Fatal("CHECK let an array in")
	}
	// A stored value that no longer validates reads as none.
	if _, err := e.pool.Exec(context.Background(), `UPDATE user_preferences SET inbox_prefs = '{"scope":"x"}'::jsonb WHERE user_id = $1`, chen.ID); err != nil {
		t.Fatal(err)
	}
	if g := e.prefs(e.chen); g.InboxPrefs != nil {
		t.Fatalf("a bad stored value was served: %+v", g)
	}
	// Own row only, in any org; agents are refused; no event.
	sam := e.newHuman("sam", "sam@example.com", "member")
	samTok, _ := e.newToken(sam.ID, tokenOpts{pin: &e.orgID})
	if g := e.prefs(samTok); g.InboxPrefs != nil {
		t.Fatalf("another person sees %+v", g)
	}
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "member")
	acmeTok, _ := e.newToken(chen.ID, tokenOpts{pin: &acmeID})
	e.must(200, e.do("PUT", prefPath, e.chen, map[string]any{"inboxPrefs": good}))
	if g := e.prefs(acmeTok); g.InboxPrefs == nil || *g.InboxPrefs.Scope != "priority" {
		t.Fatalf("acme token sees %+v", g)
	}
	if r := e.do("PUT", prefPath, e.claude, map[string]any{"inboxPrefs": good}); r.status != 403 {
		t.Fatalf("agent: %d %s", r.status, r.body)
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE type LIKE '%pref%' OR type LIKE '%inbox%'`); n != 0 {
		t.Fatalf("events %d", n)
	}
}
