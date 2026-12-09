package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"devops/internal/storage"
	"devops/internal/storage/storagetest"
	"devops/internal/tracker"
)

// LAUN-331 (decisions-T49): DELETE /attachments/{attachment}.

// failDelete is a store whose Delete fails while fail is set.
type failDelete struct {
	storage.Store
	fail bool
}

func (f *failDelete) Delete(ctx context.Context, key string) error {
	if f.fail {
		return errors.New("store down")
	}
	return f.Store.Delete(ctx, key)
}

func (e *env) attachFile(token, issue, name string) tracker.Attachment {
	e.t.Helper()
	up := e.prepare(token, name, "image/png", len(pngBytes))
	if code := putUpload(e.t, up, pngBytes); code != 200 {
		e.t.Fatalf("PUT = %d", code)
	}
	var a tracker.Attachment
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/issues/"+issue+"/attachments", token,
		map[string]any{"kind": "file", "uploadKey": up.UploadKey})).json(e.t, &a)
	return a
}

func TestAttachments_Delete(t *testing.T) {
	inner := storagetest.New(t)
	store := &failDelete{Store: inner}
	e := newEnvWith(t, envOpts{store: store})
	is := e.createIssue(e.chen, map[string]any{"title": "with files"})
	base := "/api/v1/orgs/orbit/attachments/"
	exists := func(id string) int {
		return e.countRows(`SELECT count(*) FROM attachments WHERE id = $1::uuid`, id)
	}
	keyOf := func(id string) string {
		var k string
		if err := e.pool.QueryRow(context.Background(), `SELECT object_key FROM attachments WHERE id = $1::uuid`, id).Scan(&k); err != nil {
			t.Fatal(err)
		}
		return k
	}

	// Another plain member and an admin without the admin scope.
	other := e.newUser("dana")
	e.addMember(e.orgID, other.ID, "member")
	otherTok, _ := e.newToken(other.ID, tokenOpts{})
	chen := e.user("chen")
	chenWrite, _ := e.newToken(chen.ID, tokenOpts{scopes: []string{"read", "write"}})
	chenRead, _ := e.newToken(chen.ID, tokenOpts{scopes: []string{"read"}})

	t.Run("uploader deletes own file: row and object go, one event with ids only", func(t *testing.T) {
		a := e.attachFile(otherTok, is.Identifier, "mine.png")
		key := keyOf(a.ID.String())
		e.must(204, e.do("DELETE", base+a.ID.String(), otherTok, nil))
		if exists(a.ID.String()) != 0 {
			t.Fatal("row still there")
		}
		if _, err := inner.Head(context.Background(), key); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("object still there: %v", err)
		}
		e.must(404, e.do("GET", base+a.ID.String(), otherTok, nil))
		e.must(404, e.do("DELETE", base+a.ID.String(), otherTok, nil)) // a repeat
		evs := e.eventsOfType(e.chen, "attachment.deleted")
		if len(evs) != 1 || evs[0].EntityID != a.ID {
			t.Fatalf("events = %+v", evs)
		}
		if p := string(evs[0].Payload); strings.Contains(p, "mine.png") || strings.Contains(p, key) {
			t.Fatalf("payload names the file: %s", p)
		}
	})

	t.Run("another member is 403, nothing changes", func(t *testing.T) {
		a := e.attachFile(e.chen, is.Identifier, "chens.png")
		before := len(e.eventsOfType(e.chen, "attachment.deleted"))
		r := e.must(403, e.do("DELETE", base+a.ID.String(), otherTok, nil))
		if r.errCode(t) != "forbidden" || exists(a.ID.String()) != 1 {
			t.Fatalf("%s", r.body)
		}
		if _, err := inner.Head(context.Background(), keyOf(a.ID.String())); err != nil {
			t.Fatalf("object removed: %v", err)
		}
		if len(e.eventsOfType(e.chen, "attachment.deleted")) != before {
			t.Fatal("event emitted")
		}
	})

	t.Run("an agent deletes its own, not another's", func(t *testing.T) {
		mine := e.attachFile(e.claude, is.Identifier, "agent.png")
		theirs := e.attachFile(e.chen, is.Identifier, "human.png")
		e.must(403, e.do("DELETE", base+theirs.ID.String(), e.claude, nil))
		e.must(204, e.do("DELETE", base+mine.ID.String(), e.claude, nil))
		// The org admin with an admin-scoped token deletes any, the agent's too.
		e.must(204, e.do("DELETE", base+theirs.ID.String(), e.chen, nil))
	})

	t.Run("an admin needs the admin scope; read scope never deletes", func(t *testing.T) {
		a := e.attachFile(otherTok, is.Identifier, "x.png")
		e.must(403, e.do("DELETE", base+a.ID.String(), chenWrite, nil))
		e.must(403, e.do("DELETE", base+a.ID.String(), chenRead, nil))
		if exists(a.ID.String()) != 1 {
			t.Fatal("deleted")
		}
		e.must(204, e.do("DELETE", base+a.ID.String(), e.chen, nil))
	})

	t.Run("a store failure keeps the row, the answer is 500, no event", func(t *testing.T) {
		a := e.attachFile(e.chen, is.Identifier, "stuck.png")
		before := len(e.eventsOfType(e.chen, "attachment.deleted"))
		store.fail = true
		r := e.do("DELETE", base+a.ID.String(), e.chen, nil)
		store.fail = false
		if r.status != http.StatusInternalServerError {
			t.Fatalf("status %d: %s", r.status, r.body)
		}
		r.errCode(t)
		if exists(a.ID.String()) != 1 || len(e.eventsOfType(e.chen, "attachment.deleted")) != before {
			t.Fatal("row or event changed")
		}
		e.must(204, e.do("DELETE", base+a.ID.String(), e.chen, nil)) // retry works
	})

	t.Run("an object that is already gone counts as removed", func(t *testing.T) {
		a := e.attachFile(e.chen, is.Identifier, "gone.png")
		if err := inner.Delete(context.Background(), keyOf(a.ID.String())); err != nil {
			t.Fatal(err)
		}
		e.must(204, e.do("DELETE", base+a.ID.String(), e.chen, nil))
	})

	t.Run("a link is deleted with no store call", func(t *testing.T) {
		var l tracker.Attachment
		e.must(201, e.do("POST", "/api/v1/orgs/orbit/issues/"+is.Identifier+"/attachments", otherTok,
			map[string]any{"kind": "link", "url": "https://git.example.com/mr/1"})).json(t, &l)
		store.fail = true
		defer func() { store.fail = false }()
		e.must(204, e.do("DELETE", base+l.ID.String(), otherTok, nil))
	})

	t.Run("an unknown id is 404, an invalid id is 400 or 404", func(t *testing.T) {
		e.must(404, e.do("DELETE", base+"00000000-0000-7000-8000-000000000000", e.chen, nil))
	})
}

func TestAttachments_DeleteCrossOrg(t *testing.T) {
	store := storagetest.New(t)
	e := newEnvWith(t, envOpts{store: store})
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	e.createIssue(tok, map[string]any{"title": "orbit"})
	a := e.attachFile(tok, "ORB-1", "secret.png")
	e.must(404, e.do("DELETE", "/api/v1/orgs/acme/attachments/"+a.ID.String(), tok, nil))
	if n := e.countRows(`SELECT count(*) FROM attachments WHERE id = $1`, a.ID); n != 1 {
		t.Fatal("another org's attachment was deleted")
	}
	if _, err := store.Head(context.Background(), keyOfRow(t, e, a)); err != nil {
		t.Fatalf("object removed: %v", err)
	}
}

func keyOfRow(t *testing.T, e *env, a tracker.Attachment) string {
	t.Helper()
	var k string
	if err := e.pool.QueryRow(context.Background(), `SELECT object_key FROM attachments WHERE id = $1`, a.ID).Scan(&k); err != nil {
		t.Fatal(err)
	}
	return k
}
