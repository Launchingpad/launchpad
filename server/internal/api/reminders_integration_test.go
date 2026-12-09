package api

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/notify"
)

// LAUN-293 (decisions-T86): the reminder routes, snooze through PATCH, and
// delete-read.

func TestReminders_Routes(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	is := e.createIssue(e.chen, map[string]any{"title": "x"})
	proj := e.createProject(e.chen, map[string]any{"name": "P"}).ID.String()
	doc := e.createDocument(e.chen, "D").ID.String()
	base := "/api/v1/orgs/orbit"
	at := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	body := map[string]any{"remindAt": at}

	var r1, r2, r3 notify.Reminder
	e.must(200, e.do("PUT", base+"/issues/"+is.Identifier+"/reminder", e.chen, body)).json(t, &r1)
	e.must(200, e.do("PUT", base+"/projects/"+proj+"/reminder", e.chen, body)).json(t, &r2)
	e.must(200, e.do("PUT", base+"/documents/"+doc+"/reminder", e.chen, body)).json(t, &r3)
	if r1.TargetType != "issue" || r2.TargetType != "project" || r3.TargetType != "document" || r1.TargetID != is.ID {
		t.Fatalf("%+v %+v %+v", r1, r2, r3)
	}
	// A second PUT changes the time of the same reminder.
	var again notify.Reminder
	later := time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339)
	e.must(200, e.do("PUT", base+"/issues/"+is.Identifier+"/reminder", e.chen, map[string]any{"remindAt": later})).json(t, &again)
	if again.ID != r1.ID {
		t.Fatalf("a second PUT made a new reminder: %+v", again)
	}
	var list notify.ReminderList
	e.must(200, e.do("GET", base+"/reminders", e.chen, nil)).json(t, &list)
	if len(list.Items) != 3 {
		t.Fatalf("list %+v", list)
	}
	// Bad bodies: no time, a past time, an unknown field.
	e.must(400, e.do("PUT", base+"/issues/"+is.Identifier+"/reminder", e.chen, map[string]any{}))
	e.must(400, e.do("PUT", base+"/issues/"+is.Identifier+"/reminder", e.chen, map[string]any{"remindAt": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}))
	e.must(400, e.do("PUT", base+"/issues/"+is.Identifier+"/reminder", e.chen, map[string]any{"remindAt": at, "email": true}))
	// No event is written.
	if n := e.countRows(`SELECT count(*) FROM events WHERE type LIKE 'reminder%'`); n != 0 {
		t.Fatalf("%d reminder events", n)
	}
	// Another member has their own: an empty list, 404 on chen's reminder id.
	dana := e.newHuman("dana", "dana@example.com", "member")
	dt, _ := e.newToken(dana.ID, tokenOpts{pin: &e.orgID})
	e.must(200, e.do("GET", base+"/reminders", dt, nil)).json(t, &list)
	if len(list.Items) != 0 {
		t.Fatalf("dana sees chen's reminders: %+v", list)
	}
	e.must(404, e.do("DELETE", base+"/reminders/"+r1.ID.String(), dt, nil))
	e.must(204, e.do("DELETE", base+"/reminders/"+r1.ID.String(), e.chen, nil))
	e.must(404, e.do("DELETE", base+"/reminders/"+r1.ID.String(), e.chen, nil))
	e.must(404, e.do("DELETE", base+"/reminders/not-a-uuid", e.chen, nil))
	_ = chen
}

func TestReminders_AgentsAndScopes(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	is := e.createIssue(e.chen, map[string]any{"title": "x"})
	base := "/api/v1/orgs/orbit"
	body := map[string]any{"remindAt": time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)}
	rid := uuid.NewString()
	routes := []struct {
		method, path string
		body         any
	}{
		{"GET", base + "/reminders", nil},
		{"DELETE", base + "/reminders/" + rid, nil},
		{"PUT", base + "/issues/" + is.Identifier + "/reminder", body},
		{"PUT", base + "/projects/" + rid + "/reminder", body},
		{"PUT", base + "/documents/" + rid + "/reminder", body},
		{"POST", inboxPath + "/delete-read", map[string]any{"before": time.Now()}},
	}
	for _, rt := range routes {
		if r := e.do(rt.method, rt.path, e.claude, rt.body); r.status != 403 || r.errCode(t) != "forbidden" {
			t.Fatalf("agent %s %s: %d %s", rt.method, rt.path, r.status, r.body)
		}
		if r := e.do(rt.method, rt.path, "", rt.body); r.status != 401 {
			t.Fatalf("no token %s %s: %d", rt.method, rt.path, r.status)
		}
	}
	ro, _ := e.newToken(chen.ID, tokenOpts{pin: &e.orgID, scopes: []string{"read"}})
	e.must(200, e.do("GET", base+"/reminders", ro, nil))
	for _, rt := range routes[1:] {
		if r := e.do(rt.method, rt.path, ro, rt.body); r.status != 403 || r.errCode(t) != "insufficient_scope" {
			t.Fatalf("read token %s %s: %d %s", rt.method, rt.path, r.status, r.body)
		}
	}
}

// A reminder on another org's item is 404, and a member of two orgs does not see
// one org's reminders in the other.
func TestReminders_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "member")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	orb := e.createIssue(tok, map[string]any{"title": "orbit issue"})
	var acmeIssue struct{ Identifier string }
	e.must(201, e.do("POST", "/api/v1/orgs/acme/issues", tok, map[string]any{"team": "ACM", "title": "acme issue"})).json(t, &acmeIssue)
	body := map[string]any{"remindAt": time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)}
	// The orbit issue by acme's path is 404; the acme issue by orbit's path too.
	e.must(404, e.do("PUT", "/api/v1/orgs/acme/issues/"+orb.Identifier+"/reminder", tok, body))
	e.must(404, e.do("PUT", "/api/v1/orgs/orbit/issues/"+acmeIssue.Identifier+"/reminder", tok, body))
	e.must(200, e.do("PUT", "/api/v1/orgs/acme/issues/"+acmeIssue.Identifier+"/reminder", tok, body))
	var list notify.ReminderList
	e.must(200, e.do("GET", "/api/v1/orgs/orbit/reminders", tok, nil)).json(t, &list)
	if len(list.Items) != 0 {
		t.Fatalf("orbit lists acme's reminder: %+v", list)
	}
	var acme notify.ReminderList
	e.must(200, e.do("GET", "/api/v1/orgs/acme/reminders", tok, nil)).json(t, &acme)
	if len(acme.Items) != 1 {
		t.Fatalf("acme list %+v", acme)
	}
	e.must(404, e.do("DELETE", "/api/v1/orgs/orbit/reminders/"+acme.Items[0].ID.String(), tok, nil))
	// A pinned token has no access to the other org.
	e.must(404, e.do("GET", "/api/v1/orgs/acme/reminders", e.chen, nil))
}

func TestInbox_SnoozeAndDeleteReadRoutes(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	is := e.createIssue(e.chen, map[string]any{"title": "x"})
	n := e.addNote(chen.ID, is.ID, "comment", true, time.Now().Add(-time.Hour), "")
	one := inboxPath + "/" + n.String()
	until := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)

	var it notify.InboxItem
	e.must(200, e.do("PATCH", one, e.chen, map[string]any{"snoozedUntil": until})).json(t, &it)
	if it.SnoozedUntil == nil || it.Document != nil {
		t.Fatalf("%+v", it)
	}
	if len(e.inbox(e.chen, "").Items) != 0 || e.unread(e.chen) != 0 {
		t.Fatal("a snoozed row is in the live list or the count")
	}
	if got := ids(e.inbox(e.chen, "?snoozed=true")); len(got) != 1 || got[0] != n {
		t.Fatalf("snoozed list %v", got)
	}
	e.must(400, e.do("GET", inboxPath+"?snoozed=true&archived=true", e.chen, nil))
	e.must(400, e.do("GET", inboxPath+"?snoozed=maybe", e.chen, nil))
	e.must(400, e.do("PATCH", one, e.chen, map[string]any{"snoozedUntil": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)}))
	e.must(400, e.do("PATCH", one, e.chen, map[string]any{"snoozedUntil": "tomorrow 9am"}))
	e.must(200, e.do("PATCH", one, e.chen, map[string]any{"snoozedUntil": nil})).json(t, &it)
	if it.SnoozedUntil != nil || e.unread(e.chen) != 1 {
		t.Fatalf("wake: %+v", it)
	}

	// delete-read: only a read row made at or before `before`.
	e.must(400, e.do("POST", inboxPath+"/delete-read", e.chen, map[string]any{}))
	before := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	var res notify.DeleteReadResult
	e.must(200, e.do("POST", inboxPath+"/delete-read", e.chen, map[string]any{"before": before})).json(t, &res)
	if res.Deleted != 0 {
		t.Fatalf("deleted an unread row: %+v", res)
	}
	e.must(200, e.do("PATCH", one, e.chen, map[string]any{"read": true}))
	e.must(200, e.do("POST", inboxPath+"/delete-read", e.chen, map[string]any{"before": before})).json(t, &res)
	if res.Deleted != 1 {
		t.Fatalf("%+v", res)
	}
	e.must(404, e.do("PATCH", one, e.chen, map[string]any{"read": true}))
	if n := e.countRows(`SELECT count(*) FROM events WHERE type LIKE 'notification%'`); n != 0 {
		t.Fatalf("%d events", n)
	}
}
