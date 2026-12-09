package api

import (
	"encoding/csv"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"devops/internal/audit"
	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/httpx"
	"devops/internal/login"
)

// The audit log (LAUN-321, decisions-T89). Org admins read it (admin scope; an
// agent is refused); platform admins read the install-level rows. Nothing here
// writes or deletes a row but the retention setting.

// viaOf is the fixed word for the kind of token that acted.
func viaOf(p *auth.Principal) string { return audit.ViaFromKind(p.TokenKind) }

// auditInstall writes an install-level row (no org) for the caller of r.
func (s *Server) auditInstall(r *http.Request, action, subjectType string, subjectID *uuid.UUID) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p == nil {
		return
	}
	s.Audit.Record(r.Context(), audit.Entry{Action: action, ActorID: &p.UserID, Via: viaOf(p),
		SubjectType: subjectType, SubjectID: subjectID})
}

// auditLogin writes login.succeeded once for each org of the person.
func (s *Server) auditLogin(r *http.Request, userID uuid.UUID, orgs []login.Org, native bool) {
	via, detail := audit.ViaSession, audit.DetailWeb
	if native {
		via, detail = audit.ViaNative, audit.DetailNative
	}
	for _, o := range orgs {
		id := o.ID
		s.Audit.Record(r.Context(), audit.Entry{OrgID: &id, Action: audit.LoginSucceeded, ActorID: &userID, Via: via,
			SubjectType: audit.SubjectUser, SubjectID: &userID, Detail: detail})
	}
}

// parseAuditFilter reads the query. The actor is a user id or a username: the
// username is looked up among the org's members (orgID nil: any user, for the
// install log); an unknown name is the same 400 as a bad id.
func (s *Server) parseAuditFilter(r *http.Request, orgID *uuid.UUID) (audit.Filter, error) {
	q := r.URL.Query()
	f := audit.Filter{Action: q.Get("action"), Cursor: q.Get("cursor")}
	if v := q.Get("actor"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			name := strings.ToLower(strings.TrimSpace(v))
			found := false
			if orgID != nil {
				m, e := dbq.New(s.pool).GetOrgMemberByUsername(r.Context(), dbq.GetOrgMemberByUsernameParams{OrgID: *orgID, Username: name})
				id, found = m.ID, e == nil
			} else {
				u, e := dbq.New(s.pool).GetUserByUsername(r.Context(), name)
				id, found = u.ID, e == nil
			}
			if !found {
				return f, httpx.Invalid("actor must be a user id or the username of a member")
			}
		}
		f.ActorID = &id
	}
	for _, x := range []struct {
		name string
		dst  **time.Time
	}{{"from", &f.From}, {"to", &f.To}} {
		if v := q.Get(x.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return f, httpx.Invalid("%s must be an RFC 3339 time", x.name)
			}
			*x.dst = &t
		}
	}
	if v := q.Get("limit"); v != "" {
		n, err := parseInt(v)
		if err != nil || n == 0 {
			return f, httpx.Invalid("limit must be a number from 1")
		}
		f.Limit = n
	}
	return f, nil
}

func parseInt(v string) (int, error) {
	n := 0
	if v == "" || len(v) > 6 {
		return 0, errBadNumber
	}
	for _, c := range v {
		if c < '0' || c > '9' {
			return 0, errBadNumber
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

var errBadNumber = httpx.Invalid("not a number")

// listAuditLog: GET /orgs/{org}/audit-log (admin scope, humans and admin tokens
// of humans; agents 403).
func (s *Server) listAuditLog(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	f, err := s.parseAuditFilter(r, &o.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.Audit.ListOrg(r.Context(), o.ID, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	httpx.WriteJSON(w, http.StatusOK, page)
}

// exportAuditLog: GET /orgs/{org}/audit-log/export (admin scope, humans only).
// The rows of the list as CSV, at most audit.ExportMax (decisions-T126 #5):
// the same columns as the list, ids and fixed words, and the actor's username
// (never a name, an address or a secret). A cell that starts with = + - @ gets
// a leading quote, so a spreadsheet does not read it as a formula.
func (s *Server) exportAuditLog(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	f, err := s.parseAuditFilter(r, &o.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items, truncated, err := s.Audit.ExportOrg(r.Context(), o.ID, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="audit-log.csv"`)
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	if truncated {
		h.Set("X-Audit-Truncated", "true")
	}
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"time", "action", "actor_id", "actor_username", "via", "subject_type", "subject_id", "detail"})
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return csvSafe(*p)
	}
	id := func(p *uuid.UUID) string {
		if p == nil {
			return ""
		}
		return p.String()
	}
	for _, it := range items {
		_ = cw.Write([]string{it.At.UTC().Format(time.RFC3339), it.Action, id(it.ActorID), str(it.ActorUsername), it.Via,
			str(it.SubjectType), id(it.SubjectID), str(it.Detail)})
	}
	cw.Flush()
}

// listPlatformAuditLog: GET /platform/audit-log (platform admins).
func (s *Server) listPlatformAuditLog(w http.ResponseWriter, r *http.Request) {
	f, err := s.parseAuditFilter(r, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.Audit.ListPlatform(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	httpx.WriteJSON(w, http.StatusOK, page)
}

// AuditSettings is the retention setting of an org: the days in force, and a
// lowered value that waits for its time (decisions-T89 #15).
type AuditSettings = audit.Settings

func (s *Server) getAuditSettings(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	st, err := s.Audit.Settings(r.Context(), o.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

func (s *Server) putAuditSettings(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	err := requireJSON(r)
	var in struct {
		RetentionDays *int `json:"retentionDays"`
	}
	if err == nil {
		err = httpx.DecodeJSON(w, r, &in)
	}
	if err == nil && in.RetentionDays == nil {
		err = httpx.Invalid("retentionDays is required")
	}
	var st audit.Settings
	if err == nil {
		st, err = s.Audit.SetRetention(r.Context(), o.ID, p.UserID, viaOf(p), *in.RetentionDays)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}
