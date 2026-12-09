package api

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net"

	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-324 (decisions-T56-export.md): the org data export.

type exportDoc struct {
	Org        string           `json:"org"`
	ExportedAt string           `json:"exportedAt"`
	Issues     []map[string]any `json:"issues"`
	Comments   []map[string]any `json:"comments"`
	Projects   []map[string]any `json:"projects"`
	Cycles     []map[string]any `json:"cycles"`
}

func (f *teamFixture) exportJSON(t *testing.T, token, query string) (exportDoc, resp) {
	t.Helper()
	res := f.e.do("GET", f.orgPath("/export"+query), token, nil)
	if res.status != http.StatusOK {
		t.Fatalf("export%s: %d %s", query, res.status, res.body)
	}
	var d exportDoc
	res.json(t, &d)
	return d, res
}

func exportCol(rows []map[string]any, key string) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r[key].(string))
	}
	return out
}

func readZip(t *testing.T, body []byte) map[string][][]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("zip: %v", err)
	}
	out := map[string][][]string{}
	for _, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			t.Fatal(err)
		}
		recs, err := csv.NewReader(rc).ReadAll()
		_ = rc.Close()
		if err != nil {
			t.Fatalf("%s: %v", zf.Name, err)
		}
		out[zf.Name] = recs
	}
	return out
}

func TestExport_AdminSeesEverything(t *testing.T) {
	f := newTeamFixture(t)
	d, res := f.exportJSON(t, f.e.chen, "")
	if d.Org != "orbit" || d.ExportedAt == "" {
		t.Fatalf("head: %+v", d)
	}
	for _, h := range []string{"hidden issue", "orb child", "visible issue"} {
		if !strings.Contains(string(res.body), h) {
			t.Errorf("the admin export lacks %q", h)
		}
	}
	for _, want := range []string{"hidden comment", "Hidden plan"} {
		if !strings.Contains(string(res.body), want) {
			t.Errorf("the admin export lacks %q", want)
		}
	}
	if len(d.Cycles) != 1 || len(d.Projects) < 1 {
		t.Fatalf("cycles %d projects %d", len(d.Cycles), len(d.Projects))
	}
	// The child names its hidden parent, project and milestone to an admin.
	for _, is := range d.Issues {
		if is["title"] == "orb child" && (is["parent"] != f.hidden["issue"] || is["project"] != "Hidden plan" || is["milestone"] != "Hidden step") {
			t.Errorf("the admin sees the child's references: %v", is)
		}
	}
	h := res.header
	if got := h.Get("Content-Disposition"); !strings.HasPrefix(got, `attachment; filename="launchpad-export-orbit-`) || !strings.HasSuffix(got, `.json"`) {
		t.Errorf("Content-Disposition = %q", got)
	}
	if h.Get("Content-Type") != "application/json" || h.Get("Cache-Control") != "no-store" {
		t.Errorf("headers: %v", h)
	}
}

func TestExport_RestrictedMemberSeesOnlyTheirTeams(t *testing.T) {
	f := newTeamFixture(t)
	d, res := f.exportJSON(t, f.restricted, "")
	for _, m := range f.marks {
		if bytes.Contains(res.body, []byte(m)) {
			t.Errorf("the restricted export holds %q of the hidden team", m)
		}
	}
	titles := exportCol(d.Issues, "title")
	if !containsAll(titles, "visible issue", "orb child") {
		t.Fatalf("titles: %v", titles)
	}
	for _, is := range d.Issues {
		if is["title"] == "orb child" {
			if is["parent"] != nil || is["project"] != nil || is["milestone"] != nil {
				t.Errorf("a hidden parent, project or milestone is named: %v", is)
			}
		}
		if is["team"] != "ORB" {
			t.Errorf("issue of another team: %v", is)
		}
	}
	for _, c := range d.Cycles {
		if c["team"] != "ORB" {
			t.Errorf("cycle of another team: %v", c)
		}
	}
	// Hidden = absent: the all-teams member reads what the restricted one does not.
	m, _ := f.exportJSON(t, f.member, "")
	if len(m.Issues) <= len(d.Issues) || len(m.Cycles) <= len(d.Cycles) || len(m.Comments) <= len(d.Comments) {
		t.Errorf("the all-teams member does not see more: issues %d/%d cycles %d/%d comments %d/%d",
			len(m.Issues), len(d.Issues), len(m.Cycles), len(d.Cycles), len(m.Comments), len(d.Comments))
	}
}

func containsAll(have []string, want ...string) bool {
	for _, w := range want {
		found := false
		for _, h := range have {
			found = found || h == w
		}
		if !found {
			return false
		}
	}
	return true
}

func TestExport_TeamFilter(t *testing.T) {
	f := newTeamFixture(t)
	d, _ := f.exportJSON(t, f.e.chen, "?team=HID")
	if !containsAll(exportCol(d.Issues, "identifier"), f.hidden["issue"]) || len(d.Comments) < 1 || len(d.Cycles) < 1 {
		t.Fatalf("team=HID: %d issues, %d comments, %d cycles", len(d.Issues), len(d.Comments), len(d.Cycles))
	}
	for _, p := range d.Projects {
		if ts, _ := p["teams"].([]any); !slices.Contains(ts, any("HID")) {
			t.Errorf("a project without the team: %v", p)
		}
	}
	for _, is := range d.Issues {
		if is["team"] != "HID" {
			t.Errorf("issue of another team: %v", is)
		}
	}
	// An id works as the key does.
	byID, _ := f.exportJSON(t, f.e.chen, "?team="+f.hidID.String())
	if len(byID.Issues) != len(d.Issues) {
		t.Errorf("team by id: %d issues", len(byID.Issues))
	}
	// A hidden team and a made-up one answer alike (400); the restricted member's own team works.
	for _, ref := range []string{"HID", "ZZZ"} {
		res := f.e.do("GET", f.orgPath("/export?team="+ref), f.restricted, nil)
		if res.status != http.StatusBadRequest || res.errCode(t) != "validation_failed" {
			t.Errorf("team=%s as restricted: %d %s", ref, res.status, res.body)
		}
	}
	own, _ := f.exportJSON(t, f.restricted, "?team=ORB")
	if len(own.Issues) == 0 {
		t.Error("the restricted member's own team is empty")
	}
}

func TestExport_Refusals(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	// An agent token: 403 forbidden, however scoped.
	if res := e.do("GET", f.orgPath("/export"), e.claude, nil); res.status != http.StatusForbidden || res.errCode(t) != "forbidden" {
		t.Errorf("agent: %d %s", res.status, res.body)
	}
	// Another org's admin: 404 not_found. No token: 401.
	if res := e.do("GET", f.orgPath("/export"), f.outsider, nil); res.status != http.StatusNotFound || res.errCode(t) != "not_found" {
		t.Errorf("cross-org: %d %s", res.status, res.body)
	}
	if res := e.do("GET", f.orgPath("/export"), "", nil); res.status != http.StatusUnauthorized {
		t.Errorf("no token: %d", res.status)
	}
	for _, q := range []string{"?format=xml", "?bogus=1", "?format=csv&limit=5"} {
		if res := e.do("GET", f.orgPath("/export"+q), e.chen, nil); res.status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", q, res.status, res.body)
		}
	}
	// A read: no event, and no state change.
	before := f.eventSeq()
	f.exportJSON(t, e.chen, "")
	res := e.do("GET", f.orgPath("/export?format=csv"), e.chen, nil)
	if res.status != 200 || f.eventSeq() != before {
		t.Errorf("an export emitted events or failed: %d", res.status)
	}
}

// TestExport_NoPeopleDataOrSecrets: no email, and exactly the documented keys.
func TestExport_NoEmailsOrExtraFields(t *testing.T) {
	f := newTeamFixture(t)
	rows, err := f.e.pool.Query(context.Background(), `SELECT email FROM users WHERE email IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	var emails []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		emails = append(emails, s)
	}
	rows.Close()
	if len(emails) == 0 {
		t.Fatal("the fixture has no email to look for")
	}
	jsonRes := f.e.do("GET", f.orgPath("/export"), f.e.chen, nil)
	csvRes := f.e.do("GET", f.orgPath("/export?format=csv"), f.e.chen, nil)
	files := readZip(t, csvRes.body)
	var all strings.Builder
	all.Write(jsonRes.body)
	for _, recs := range files {
		for _, r := range recs {
			all.WriteString(strings.Join(r, ","))
		}
	}
	for _, em := range emails {
		if strings.Contains(all.String(), em) {
			t.Errorf("the export holds the email %q", em)
		}
	}
	// The exact column sets: a new column must be a decision (decisions-T56).
	want := map[string]string{
		"issues":   "id,identifier,team,title,description,state,stateType,priority,estimate,assignee,delegate,creator,parent,project,milestone,cycle,dueDate,labels,createdAt,updatedAt,startedAt,completedAt,canceledAt,archivedAt",
		"comments": "id,issue,parentId,author,body,createdAt,updatedAt,editedAt",
		"projects": "id,name,description,content,state,status,lead,startDate,targetDate,teams,emoji,createdAt,updatedAt,startedAt,completedAt,canceledAt,archivedAt",
		"cycles":   "id,team,number,name,description,startsAt,endsAt,completedAt,createdAt,updatedAt,archivedAt",
	}
	if len(files) != 4 {
		t.Fatalf("the zip holds %d files", len(files))
	}
	for name, cols := range want {
		recs := files[name+".csv"]
		if len(recs) == 0 || strings.Join(recs[0], ",") != cols {
			t.Errorf("%s.csv header = %v", name, recs)
		}
	}
	var d map[string][]map[string]any
	if err := json.Unmarshal(jsonRes.body, &d); err == nil {
		for name, cols := range want {
			if len(d[name]) == 0 {
				continue
			}
			var keys []string
			for k := range d[name][0] {
				keys = append(keys, k)
			}
			if len(keys) != len(strings.Split(cols, ",")) {
				t.Errorf("%s has %d JSON keys, want %d", name, len(keys), len(strings.Split(cols, ",")))
			}
		}
	}
}

func TestExport_CSVFormulaInjection(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	titles := []string{`=HYPERLINK("http://x.example","a")`, "+1+1", "-2+3", "@SUM(A1)", "\t=1", "\r=1", "|cmd", "safe, with comma and \"quote\""}
	for _, ti := range titles {
		e.createIssue(e.chen, map[string]any{"title": ti, "description": "=cmd|' /C calc'!A0"})
	}
	is := e.createIssue(e.chen, map[string]any{"title": "host"})
	e.must(201, e.do("POST", O+"/issues/"+is.Identifier+"/comments", e.chen, map[string]any{"body": "=1+1"}))
	files := readZip(t, e.must(200, e.do("GET", f.orgPath("/export?format=csv"), e.chen, nil)).body)
	titleCol, descCol, bodyCol := -1, -1, -1
	for i, c := range files["issues.csv"][0] {
		switch c {
		case "title":
			titleCol = i
		case "description":
			descCol = i
		}
	}
	for i, c := range files["comments.csv"][0] {
		if c == "body" {
			bodyCol = i
		}
	}
	got := map[string]bool{}
	for _, r := range files["issues.csv"][1:] {
		got[r[titleCol]] = true
		if strings.ContainsAny(r[descCol][:min(1, len(r[descCol]))], "=+-@\t\r") {
			t.Errorf("a description starts with a formula character: %q", r[descCol])
		}
	}
	for _, ti := range titles[:7] {
		// The server trims a title, so a tab or CR in front is gone before the export.
		if !got["'"+strings.TrimSpace(ti)] {
			t.Errorf("title %q is not neutralised", ti)
		}
	}
	if !got[titles[7]] {
		t.Errorf("a plain title was changed")
	}
	found := false
	for _, r := range files["comments.csv"][1:] {
		found = found || r[bodyCol] == "'=1+1"
	}
	if !found {
		t.Error("the comment body is not neutralised")
	}
	// JSON keeps the text as it is.
	_, res := f.exportJSON(t, e.chen, "")
	if !bytes.Contains(res.body, []byte(`"=1+1"`)) {
		t.Error("the JSON export changed a text")
	}
}

func TestExport_StreamsInPages(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	is := e.createIssue(e.chen, map[string]any{"title": "many comments"})
	_, err := e.pool.Exec(context.Background(), `INSERT INTO comments (org_id, issue_id, author_id, body)
		SELECT i.org_id, i.id, i.creator_id, 'bulk ' || g FROM issues i, generate_series(1, 1203) g WHERE i.org_id = $1 AND i.title = 'many comments'`, e.orgID)
	if err != nil {
		t.Fatal(err)
	}
	_ = is
	var want int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM comments WHERE org_id = $1 AND issue_id IS NOT NULL`, e.orgID).Scan(&want); err != nil {
		t.Fatal(err)
	}
	d, _ := f.exportJSON(t, e.chen, "")
	if len(d.Comments) != want {
		t.Fatalf("comments %d, want %d", len(d.Comments), want)
	}
	seen, last := map[string]bool{}, ""
	for _, c := range d.Comments {
		id := c["id"].(string)
		if seen[id] || id <= last {
			t.Fatalf("a comment id repeats or is out of order at %s", id)
		}
		seen[id], last = true, id
	}
	files := readZip(t, f.e.do("GET", f.orgPath("/export?format=csv"), e.chen, nil).body)
	if len(files["comments.csv"]) != want+1 {
		t.Fatalf("csv rows %d, want %d", len(files["comments.csv"]), want+1)
	}
}

func TestExport_RowCap(t *testing.T) {
	f := newTeamFixture(t)
	for i := 0; i < 12; i++ {
		f.e.createIssue(f.e.chen, map[string]any{"title": "cap filler"})
	}
	most := func(d exportDoc) int {
		return max(len(d.Issues), len(d.Comments), len(d.Projects), len(d.Cycles))
	}
	all, _ := f.exportJSON(t, f.e.chen, "")
	hid, _ := f.exportJSON(t, f.e.chen, "?team=HID")
	if most(all) <= most(hid) {
		t.Fatalf("the fixture cannot show the cap: org %d, team HID %d", most(all), most(hid))
	}
	old := tracker.ExportMaxRows
	tracker.ExportMaxRows = most(hid)
	t.Cleanup(func() { tracker.ExportMaxRows = old })
	res := f.e.do("GET", f.orgPath("/export"), f.e.chen, nil)
	if res.status != http.StatusRequestEntityTooLarge || res.errCode(t) != "payload_too_large" {
		t.Fatalf("over the cap: %d %s", res.status, res.body)
	}
	if res.header.Get("Content-Disposition") != "" {
		t.Error("a refused export names a file")
	}
	// A team that fits the cap still exports, and the cap is the whole rule: at it, not over.
	if res := f.e.do("GET", f.orgPath("/export?team=HID"), f.e.chen, nil); res.status != http.StatusOK {
		t.Fatalf("team=HID at the cap: %d %s", res.status, res.body)
	}
}

func chenID(t *testing.T, f *teamFixture) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := f.e.pool.QueryRow(context.Background(), `SELECT id FROM users WHERE username = 'chen'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// newExportFixture is the team fixture with a handle on the server.
func newExportFixture(t *testing.T, tune func(*Server)) (*teamFixture, *Server) {
	t.Helper()
	var srv *Server
	f := newTeamFixtureWith(t, envOpts{configure: func(_ *env, s *Server) {
		srv = s
		if tune != nil {
			tune(s)
		}
	}})
	return f, srv
}

func waitSlotsFree(t *testing.T, s *Server) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if s.exports.inUse() == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("an export slot is still held: %d", s.exports.inUse())
}

func TestExport_ConcurrencyLimits(t *testing.T) {
	f, s := newExportFixture(t, nil)
	chen := chenID(t, f)
	// One for each user: a second export of the same user is 429 while the first runs.
	rel, ok := s.exports.acquire(chen)
	if !ok {
		t.Fatal("the first slot was refused")
	}
	res := f.e.do("GET", f.orgPath("/export"), f.e.chen, nil)
	if res.status != http.StatusTooManyRequests || res.errCode(t) != "rate_limited" || res.header.Get("Retry-After") == "" {
		t.Fatalf("second export of one user: %d %s %v", res.status, res.body, res.header)
	}
	if res := f.e.do("GET", f.orgPath("/export"), f.member, nil); res.status != http.StatusOK {
		t.Fatalf("another user: %d %s", res.status, res.body)
	}
	rel()
	rel() // safe to call twice
	if res := f.e.do("GET", f.orgPath("/export"), f.e.chen, nil); res.status != http.StatusOK {
		t.Fatalf("after the release: %d %s", res.status, res.body)
	}
	// A finished export frees its slot.
	waitSlotsFree(t, s)

	// The server limit: with two slots, a third user is refused.
	s.exports.max = 2
	r1, _ := s.exports.acquire(uuid.New())
	r2, _ := s.exports.acquire(uuid.New())
	if res := f.e.do("GET", f.orgPath("/export"), f.e.chen, nil); res.status != http.StatusTooManyRequests {
		t.Fatalf("server limit: %d %s", res.status, res.body)
	}
	r1()
	if res := f.e.do("GET", f.orgPath("/export"), f.e.chen, nil); res.status != http.StatusOK {
		t.Fatalf("after one slot is free: %d %s", res.status, res.body)
	}
	r2()
	waitSlotsFree(t, s)
}

// TestExport_StalledReaderIsCutOff: a client that stops reading is cut off by
// the rolling write deadline, the connection fails (never a clean short file),
// and the slot is free again.
func TestExport_StalledReaderIsCutOff(t *testing.T) {
	f, s := newExportFixture(t, func(s *Server) { s.ExportWriteTimeout = 300 * time.Millisecond })
	if _, err := f.e.pool.Exec(context.Background(), `INSERT INTO comments (org_id, issue_id, author_id, body)
		SELECT i.org_id, i.id, i.creator_id, repeat('x', 2000) || g FROM issues i, generate_series(1, 15000) g
		WHERE i.org_id = $1 AND i.title = 'visible issue'`, f.e.orgID); err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", f.e.srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.(*net.TCPConn).SetReadBuffer(1024)
	req := "GET " + f.orgPath("/export") + " HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer " + f.e.chen + "\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	rd := bufio.NewReader(conn)
	hr, err := http.ReadResponse(rd, nil)
	if err != nil || hr.StatusCode != http.StatusOK {
		t.Fatalf("response: %v %v", hr, err)
	}
	if _, err := io.ReadFull(hr.Body, make([]byte, 4096)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond) // stop reading
	n, err := io.Copy(io.Discard, hr.Body)
	if err == nil {
		t.Fatalf("a cut-off export ended cleanly after %d more bytes", n)
	}
	waitSlotsFree(t, s)
}

func TestExport_FailureBeforeTheFirstByteIsACleanError(t *testing.T) {
	f, s := newExportFixture(t, func(s *Server) {
		s.exportBeforeStream = func() error { return errors.New("boom: a secret detail") }
	})
	for _, q := range []string{"", "?format=csv"} {
		res := f.e.do("GET", f.orgPath("/export"+q), f.e.chen, nil)
		if res.status != http.StatusInternalServerError || res.errCode(t) != "internal_error" {
			t.Fatalf("%s: %d %s", q, res.status, res.body)
		}
		if bytes.Contains(res.body, []byte("boom")) || res.header.Get("Content-Disposition") != "" {
			t.Errorf("%s: the answer leaks the failure or names a file: %s %v", q, res.body, res.header)
		}
	}
	waitSlotsFree(t, s)
}

func TestExport_MixedTeamProjectAndHiddenLabel(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	var pr struct {
		ID uuid.UUID `json:"id"`
	}
	e.must(201, e.do("POST", f.orgPath("/projects"), e.chen, map[string]any{"name": "Both teams", "teams": []string{"HID", "ORB"}})).json(t, &pr)
	// A visible issue that carries a label of the hidden team (the database allows it).
	testdbExec(t, f, `INSERT INTO issue_labels (org_id, issue_id, label_id)
		SELECT i.org_id, i.id, $2 FROM issues i WHERE i.org_id = $1 AND i.title = 'visible issue'`, e.orgID, f.hiddenLabel)
	// A cycle of the hidden team on a visible issue (the database does not stop it).
	testdbExec(t, f, `UPDATE issues SET cycle_id = $2 WHERE org_id = $1 AND title = 'visible issue'`, e.orgID, f.hidden["cycle"])
	// An archived issue of the hidden team.
	arch := e.createIssue(e.chen, map[string]any{"team": "HID", "title": "archived hidden issue"})
	testdbExec(t, f, `UPDATE issues SET archived_at = now() WHERE org_id = $1 AND id = $2`, e.orgID, arch.ID)

	find := func(rows []map[string]any, key, val string) map[string]any {
		for _, r := range rows {
			if r[key] == val {
				return r
			}
		}
		return nil
	}
	r, rres := f.exportJSON(t, f.restricted, "")
	p := find(r.Projects, "name", "Both teams")
	if p == nil || len(p["teams"].([]any)) != 1 || p["teams"].([]any)[0] != "ORB" {
		t.Errorf("the restricted member's mixed project: %v", p)
	}
	v := find(r.Issues, "title", "visible issue")
	if v == nil || len(v["labels"].([]any)) != 0 || v["cycle"] != nil {
		t.Errorf("the visible issue shows a hidden label or cycle: %v", v)
	}
	for _, m := range append(f.marks, "archived hidden issue") {
		if bytes.Contains(rres.body, []byte(m)) {
			t.Errorf("the restricted export holds %q", m)
		}
	}
	a, _ := f.exportJSON(t, e.chen, "")
	if p := find(a.Projects, "name", "Both teams"); p == nil || len(p["teams"].([]any)) != 2 {
		t.Errorf("the admin's mixed project: %v", p)
	}
	if v := find(a.Issues, "title", "visible issue"); v == nil || len(v["labels"].([]any)) != 1 || v["cycle"] != nil {
		t.Errorf("the admin's visible issue: %v (a cycle of another team is never named)", v)
	}
	if ar := find(a.Issues, "title", "archived hidden issue"); ar == nil || ar["archivedAt"] == nil {
		t.Errorf("the admin lacks the archived issue: %v", ar)
	}
}

func testdbExec(t *testing.T, f *teamFixture, sql string, args ...any) {
	t.Helper()
	if _, err := f.e.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// TestExport_CSVRestrictedMember: the CSV path holds nothing of a hidden team.
func TestExport_CSVRestrictedMember(t *testing.T) {
	f := newTeamFixture(t)
	res := f.e.do("GET", f.orgPath("/export?format=csv"), f.restricted, nil)
	if res.status != http.StatusOK || res.header.Get("Content-Type") != "application/zip" {
		t.Fatalf("%d %v", res.status, res.header)
	}
	files := readZip(t, res.body)
	var all strings.Builder
	for _, recs := range files {
		for _, r := range recs {
			all.WriteString(strings.Join(r, ",") + "\n")
		}
	}
	for _, m := range f.marks {
		if strings.Contains(all.String(), m) {
			t.Errorf("the restricted CSV export holds %q", m)
		}
	}
	if !strings.Contains(all.String(), "visible issue") || !strings.Contains(all.String(), "orb child") {
		t.Error("the restricted CSV export lacks the visible issues")
	}
}

// LAUN-389: the issues CSV has the delegate's username.
func TestExport_DelegateColumn(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	is := e.createIssue(e.chen, map[string]any{"title": "with delegate", "delegate": "claude"})
	files := readZip(t, e.must(200, e.do("GET", f.orgPath("/export?format=csv"), e.chen, nil)).body)
	col, idCol := -1, -1
	for i, c := range files["issues.csv"][0] {
		switch c {
		case "delegate":
			col = i
		case "identifier":
			idCol = i
		}
	}
	if col < 0 {
		t.Fatal("no delegate column")
	}
	found := false
	for _, r := range files["issues.csv"][1:] {
		if r[idCol] == is.Identifier {
			found = true
			if r[col] != "claude" {
				t.Errorf("delegate cell %q, want claude", r[col])
			}
		}
	}
	if !found {
		t.Fatal("the issue is not in the export")
	}
}
