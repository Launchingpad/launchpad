package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// fileImport posts the multipart body of POST /import/file.
func (e *env) fileImport(token string, opts map[string]any, file string) resp {
	e.t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	ow, _ := mw.CreateFormField("options")
	_ = json.NewEncoder(ow).Encode(opts)
	fw, _ := mw.CreateFormFile("file", "issues.csv")
	_, _ = io.WriteString(fw, file)
	_ = mw.Close()
	return e.rawFileImport(token, mw.FormDataContentType(), &b)
}

func (e *env) rawFileImport(token, ctype string, body io.Reader) resp {
	e.t.Helper()
	req, err := http.NewRequest("POST", e.srv.URL+"/api/v1/orgs/orbit/import/file", body)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", ctype)
	e.authorize(req, token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{status: res.StatusCode, body: b, header: res.Header}
}

type fileImportAnswer struct {
	Mode, Team, Source, Format string
	DryRun, Committed          bool
	Idempotent                 bool
	Rows, Created, Skipped     int
	Errors, Assigned           int
	Labelled, ParentsSet       int
	LabelsCreated              int
	ParentsUnresolved          int
	ParentsDropped             int
	PriorityUnknown            int
	UnmatchedAssignees         struct {
		Count  int
		Values []string
	}
	UnmatchedStates struct {
		Count  int
		Values []string
	}
	MissingLabels struct {
		Count  int
		Values []string
	}
	RowErrors []struct {
		Line   int
		Reason string
	}
	Verify *struct {
		Expected, Found, Missing int
		OK                       bool
	}
	ColumnsUsed   []string
	AltIDsSkipped int
}

func (e *env) fcount(q string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

const fileCSV = "ID,Title,Description,Status,Assignee,Labels,Priority,Parent\n" +
	"X-1,Parent issue,,In Progress,dana@example.com,\"bug, newlabel\",High,\n" +
	"X-2,Child issue,\"=HYPERLINK(\"\"http://example.com\"\")\",Done,nobody@example.com,bug,Urgent,X-1\n" +
	"X-3,+SUM(1+1),@home,Weird Status,,,Whenever,X-9\n" +
	"X-4,,empty title row,,,,,\n"

func TestFileImport_DryRunRunRerunVerify(t *testing.T) {
	e := newEnv(t)
	e.newHuman("dana", "dana@example.com", "member")
	issues := func() int { return e.fcount(`SELECT count(*) FROM issues WHERE org_id=$1`, e.orgID) }
	users := e.fcount(`SELECT count(*) FROM users`)
	evs := e.fcount(`SELECT count(*) FROM events WHERE org_id=$1`, e.orgID)
	before := issues()
	opts := map[string]any{"team": "ORB", "mode": "dry_run", "source": "tcsv"}

	next0 := e.fcount(`SELECT next_number FROM issue_counters WHERE org_id=$1`, e.orgID)
	var a fileImportAnswer
	e.must(200, e.fileImport(e.chen, opts, fileCSV)).json(t, &a)
	if e.fcount(`SELECT next_number FROM issue_counters WHERE org_id=$1`, e.orgID) != next0 {
		t.Fatal("the dry run moved the issue counter")
	}
	if !a.DryRun || a.Committed || a.Created != 3 || a.Errors != 1 || a.Rows != 4 || !a.Idempotent {
		t.Fatalf("dry run %+v", a)
	}
	if a.Assigned != 1 || a.UnmatchedAssignees.Count != 1 || a.UnmatchedStates.Count != 1 || a.MissingLabels.Count != 1 ||
		a.ParentsSet != 1 || a.ParentsUnresolved != 1 || a.PriorityUnknown != 1 || a.Verify == nil || !a.Verify.OK {
		t.Fatalf("dry run counts %+v", a)
	}
	if len(a.RowErrors) != 1 || a.RowErrors[0].Line != 5 {
		t.Fatalf("row errors %+v", a.RowErrors)
	}
	if issues() != before || e.fcount(`SELECT count(*) FROM import_mappings WHERE source='tcsv'`) != 0 {
		t.Fatal("the dry run wrote")
	}
	next := e.fcount(`SELECT next_number FROM issue_counters WHERE org_id=$1`, e.orgID)

	opts["mode"] = "import"
	opts["createLabels"] = true
	var b fileImportAnswer
	e.must(200, e.fileImport(e.chen, opts, fileCSV)).json(t, &b)
	if !b.Committed || b.Created != a.Created || b.Assigned != a.Assigned || b.LabelsCreated != 1 || b.MissingLabels.Count != 0 {
		t.Fatalf("run %+v vs dry %+v", b, a)
	}
	if issues() != before+3 || e.fcount(`SELECT next_number FROM issue_counters WHERE org_id=$1`, e.orgID) != next+3 {
		t.Fatal("issues or counter")
	}
	if e.fcount(`SELECT count(*) FROM users`) != users || e.fcount(`SELECT count(*) FROM events WHERE org_id=$1`, e.orgID) != evs {
		t.Fatal("the import made a user or an event")
	}
	// The injection-looking cells are plain text, and nothing was assigned to nobody.
	if e.fcount(`SELECT count(*) FROM issues WHERE org_id=$1 AND title='+SUM(1+1)' AND description LIKE '@home%' AND description LIKE '%Imported from tcsv X-3'`, e.orgID) != 1 ||
		e.fcount(`SELECT count(*) FROM issues WHERE org_id=$1 AND description LIKE '=HYPERLINK("http://example.com")%' AND assignee_id IS NULL AND parent_id IS NOT NULL`, e.orgID) != 1 {
		t.Fatal("text changed or wrong links")
	}
	if e.fcount(`SELECT count(*) FROM issues i JOIN workflow_states s ON s.id=i.state_id WHERE i.org_id=$1 AND i.title='Child issue' AND s.type='completed' AND i.completed_at IS NOT NULL AND i.priority=1`, e.orgID) != 1 {
		t.Fatal("state or priority")
	}
	if e.fcount(`SELECT count(*) FROM issue_state_changes WHERE org_id=$1 AND source='import'`, e.orgID) != 3 {
		t.Fatal("state history")
	}

	// A re-run skips every row it made: no duplicate, no counter move.
	var c fileImportAnswer
	e.must(200, e.fileImport(e.chen, opts, fileCSV)).json(t, &c)
	if c.Created != 0 || c.Skipped != 3 || issues() != before+3 {
		t.Fatalf("rerun %+v", c)
	}
	// Another source name does not share the memory.
	opts["source"] = "other"
	e.must(200, e.fileImport(e.chen, opts, fileCSV)).json(t, &c)
	if c.Created != 3 || issues() != before+6 {
		t.Fatalf("other source %+v", c)
	}

	opts["mode"] = "verify"
	opts["source"] = "tcsv"
	var v fileImportAnswer
	e.must(200, e.fileImport(e.chen, opts, fileCSV)).json(t, &v)
	if v.Verify == nil || !v.Verify.OK || v.Verify.Expected != 3 || v.Created != 0 {
		t.Fatalf("verify %+v", v)
	}
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "verify", "source": "nope"}, fileCSV)).json(t, &v)
	if v.Verify.OK || v.Verify.Missing != 3 {
		t.Fatalf("verify missing %+v", v)
	}
}

func TestFileImport_MapsAndJira(t *testing.T) {
	e := newEnv(t)
	e.newHuman("jo", "jo@example.com", "member")
	csv := "Summary,Issue key,Issue id,Status,Assignee,Labels,Labels,Parent,Priority,Due date\n" +
		"One,PRJ-1,100,On Hold,Jo Smith,bug,,,Highest,15/Nov/26 12:00 AM\n" +
		"Two,PRJ-2,101,To Do,,,,100,Low,\n"
	var a fileImportAnswer
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import", "preset": "jira",
		"stateMap": map[string]string{"On Hold": "Backlog"}, "userMap": map[string]string{"Jo Smith": "jo"}}, csv)).json(t, &a)
	if a.Created != 2 || a.Assigned != 1 || a.ParentsSet != 1 || a.Source != "jira" || a.UnmatchedStates.Count != 0 {
		t.Fatalf("%+v", a)
	}
	if e.fcount(`SELECT count(*) FROM issues WHERE org_id=$1 AND due_date='2026-11-15'`, e.orgID) != 1 {
		t.Fatal("due date")
	}
	// A bad stateMap or userMap is a 400.
	for _, o := range []map[string]any{
		{"stateMap": map[string]string{"x": "No Such State"}},
		{"userMap": map[string]string{"x": "ghost"}},
		{"source": "linear"}, {"mode": "wat"}, {"preset": "xml"},
	} {
		base := map[string]any{"team": "ORB", "mode": "dry_run"}
		for k, v := range o {
			base[k] = v
		}
		if r := e.fileImport(e.chen, base, csv); r.status != 400 {
			t.Errorf("%v: %d %s", o, r.status, r.body)
		}
	}

	js := `{"issues":[{"id":"1","key":"J-1","fields":{"summary":"From json","description":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"adf text"}]}]},"status":{"name":"Done"},"labels":["bug"]}},{"id":"2","key":"J-2","fields":{"summary":"Kid","parent":{"key":"J-1"}}}]}`
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import", "preset": "jira_json"}, js)).json(t, &a)
	if a.Created != 2 || a.ParentsSet != 1 || e.fcount(`SELECT count(*) FROM issues WHERE org_id=$1 AND description LIKE 'adf text%Imported from jira J-1'`, e.orgID) != 1 {
		t.Fatalf("json %+v", a)
	}
}

func TestFileImport_RefusalsAndAuth(t *testing.T) {
	e := newEnv(t)
	orgB := e.newOrg("acme", "ACME")
	var teamB uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM teams WHERE org_id=$1`, orgB).Scan(&teamB); err != nil {
		t.Fatal(err)
	}
	opts := map[string]any{"team": "ORB", "mode": "dry_run"}
	ok := "title\nx\n"
	// Agent with the admin scope: refused. Member: refused. Anonymous: 401.
	agentAdmin, _ := e.newToken(e.user("claude").ID, tokenOpts{pin: &e.orgID})
	for name, tok := range map[string]string{"agent admin": agentAdmin, "agent": e.claude} {
		if r := e.fileImport(tok, opts, ok); r.status != 403 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if r := e.fileImport("", opts, ok); r.status != 401 {
		t.Errorf("anonymous: %d", r.status)
	}
	// Cross-org: a team of another org is a 400 in the body; the path of another org is 404.
	for _, ref := range []string{"ACME", teamB.String()} {
		if r := e.fileImport(e.chen, map[string]any{"team": ref, "mode": "dry_run"}, ok); r.status != 400 {
			t.Errorf("team %s: %d %s", ref, r.status, r.body)
		}
	}
	if r := e.do("POST", "/api/v1/orgs/acme/import/file", e.chen, nil); r.status != 404 {
		t.Errorf("other org path: %d", r.status)
	}
	// Bad uploads.
	bad := map[string]string{
		"nul":     "title\nab\x00c\n",
		"utf16":   "\xff\xfet\x00i\x00",
		"badutf":  "title\n\xff\xfe\n",
		"notitle": "a,b\n1,2\n",
		"empty":   "",
	}
	for name, body := range bad {
		r := e.fileImport(e.chen, opts, body)
		if r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
		if strings.Contains(string(r.body), "abc") {
			t.Errorf("%s: the file is quoted", name)
		}
	}
	if r := e.rawFileImport(e.chen, "application/json", strings.NewReader("{}")); r.status != 415 {
		t.Errorf("not multipart: %d", r.status)
	}
	// The file part first, no options: 400.
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	fw, _ := mw.CreateFormFile("file", "a.csv")
	_, _ = io.WriteString(fw, ok)
	_ = mw.Close()
	if r := e.rawFileImport(e.chen, mw.FormDataContentType(), &b); r.status != 400 {
		t.Errorf("order: %d", r.status)
	}
	// Too large: 413.
	big := "title,description\nx,\"" + strings.Repeat("a", 11<<20) + "\""
	if r := e.fileImport(e.chen, opts, big); r.status != 413 {
		t.Errorf("too large: %d %s", r.status, r.body)
	}
	if e.fcount(`SELECT count(*) FROM issues WHERE org_id=$1`, e.orgID) != 0 {
		t.Error("a refused upload wrote")
	}
}

func TestFileImport_NoFlood(t *testing.T) {
	e := newEnv(t)
	var b strings.Builder
	b.WriteString("id,title\n")
	for i := 0; i < 300; i++ {
		b.WriteString("n" + strings.Repeat("0", 3) + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + ",Issue\n")
	}
	var a fileImportAnswer
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import"}, b.String())).json(t, &a)
	if a.Created != 300 || a.Verify == nil || !a.Verify.OK {
		t.Fatalf("%+v", a)
	}
}

func TestFileImport_ParentCyclesAndDeletedRerun(t *testing.T) {
	e := newEnv(t)
	csv := "id,title,parent\nA,Alpha,B\nB,Beta,A\nC,Gamma,C\nD,Delta,A\n"
	opts := map[string]any{"team": "ORB", "mode": "import"}
	var a fileImportAnswer
	e.must(200, e.fileImport(e.chen, opts, csv)).json(t, &a)
	// A->B is kept, B->A closes a cycle, C->C is itself, D->A is fine.
	if a.Created != 4 || a.ParentsSet != 2 || a.ParentsDropped != 2 {
		t.Fatalf("%+v", a)
	}
	// An issue deleted after the import is made again by a re-run.
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM issues WHERE org_id=$1 AND title='Gamma'`, e.orgID); err != nil {
		t.Fatal(err)
	}
	e.must(200, e.fileImport(e.chen, opts, csv)).json(t, &a)
	if a.Created != 1 || a.Skipped != 3 {
		t.Fatalf("rerun %+v", a)
	}
	// A repeated external id inside one file is a row error.
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "dry_run", "source": "dup"}, "id,title\nZ,One\nZ,Two\n")).json(t, &a)
	if a.Created != 1 || a.Errors != 1 {
		t.Fatalf("dup %+v", a)
	}
}

func TestFileImport_HardeningAndEdges(t *testing.T) {
	e := newEnv(t)
	opts := map[string]any{"team": "ORB", "mode": "dry_run"}

	// 5,001 rows: refused, nothing written.
	var b strings.Builder
	b.WriteString("title\n")
	for i := 0; i < 5001; i++ {
		b.WriteString("x\n")
	}
	if r := e.fileImport(e.chen, opts, b.String()); r.status != 400 {
		t.Errorf("5001 rows: %d %s", r.status, r.body)
	}
	// 5,000 rows are fine.
	b.Reset()
	b.WriteString("title\n")
	for i := 0; i < 5000; i++ {
		b.WriteString("x\n")
	}
	var a fileImportAnswer
	e.must(200, e.fileImport(e.chen, opts, b.String())).json(t, &a)
	if a.Created != 5000 {
		t.Errorf("5000 rows: %+v", a)
	}
	// A 10 MiB line of commas: refused fast, without the memory of its fields.
	if r := e.fileImport(e.chen, opts, "title\n"+strings.Repeat(",", 10<<20-8)); r.status != 400 {
		t.Errorf("comma row: %d %s", r.status, r.body)
	}
	// Oversized options part.
	if r := e.rawMultipart(e.chen, map[string]string{"options": `{"team":"ORB","mode":"dry_run","x":"` + strings.Repeat("a", 70<<10) + `"}`, "file": "title\nx\n"}, nil); r.status != 400 {
		t.Errorf("options part: %d %s", r.status, r.body)
	}
	// A second file part, or a third part, is refused.
	if r := e.rawMultipart(e.chen, nil, [][2]string{{"options", `{"team":"ORB","mode":"dry_run"}`}, {"file", "title\nx\n"}, {"file", "title\ny\n"}}); r.status != 400 {
		t.Errorf("two files: %d %s", r.status, r.body)
	}
	// Content-Encoding on the request or on the part: refused, never decompressed.
	var gz bytes.Buffer
	gw := gzip.NewWriter(&gz)
	_, _ = gw.Write([]byte("title\nx\n"))
	_ = gw.Close()
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/orgs/orbit/import/file", bytes.NewReader(gz.Bytes()))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	req.Header.Set("Content-Encoding", "gzip")
	e.authorize(req, e.chen)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 415 {
		t.Errorf("request gzip: %v %v", err, res)
	}
	var mb bytes.Buffer
	mw := multipart.NewWriter(&mb)
	ow, _ := mw.CreateFormField("options")
	_, _ = io.WriteString(ow, `{"team":"ORB","mode":"dry_run"}`)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="file"; filename="a.csv"`)
	h.Set("Content-Encoding", "gzip")
	fw, _ := mw.CreatePart(h)
	_, _ = fw.Write(gz.Bytes())
	_ = mw.Close()
	if r := e.rawFileImport(e.chen, mw.FormDataContentType(), &mb); r.status != 400 {
		t.Errorf("part gzip: %d %s", r.status, r.body)
	}
	// The raw gzip bytes as the file: not text, so 400.
	if r := e.fileImport(e.chen, opts, gz.String()); r.status != 400 {
		t.Errorf("gzip as text: %d", r.status)
	}

	// A NUL escaped in Jira JSON (key, id, parent key) is stripped, never a 500.
	js := `{"issues":[{"id":"1\u0000","key":"P\u0000-1","fields":{"summary":"S\u0000x","parent":{"key":"Q\u0000"},"labels":["a\u0000b"],"status":{"name":"Do\u0000ne"},"assignee":{"emailAddress":"z\u0000@example.com"},"priority":{"name":"H\u0000igh"},"duedate":"2026-01-0\u00001"}}]}`
	opts["preset"] = "jira_json"
	e.must(200, e.fileImport(e.chen, opts, js)).json(t, &a)
	if a.Rows != 1 || a.Created != 1 {
		t.Errorf("json nul: %+v", a)
	}
	opts["mode"] = "import"
	e.must(200, e.fileImport(e.chen, opts, js)).json(t, &a)
	if e.fcount(`SELECT count(*) FROM import_mappings WHERE source='jira' AND source_id = 'P-1'`) != 1 {
		t.Error("the stripped key was not stored")
	}
	delete(opts, "preset")
	opts["mode"] = "dry_run"

	// An alternate id that equals another row's key is skipped and counted.
	csv := "Summary,Issue key,Issue id,Parent\nA,PRJ-1,200,\nB,200,300,PRJ-1\nC,PRJ-3,301,200\n"
	opts["preset"] = "jira"
	opts["source"] = "alt"
	opts["mode"] = "import"
	e.must(200, e.fileImport(e.chen, opts, csv)).json(t, &a)
	if a.Created != 3 || a.AltIDsSkipped != 1 {
		t.Fatalf("alt ids: %+v", a)
	}
	// C's parent "200" is B (its key), not A (whose alias 200 was refused).
	if e.fcount(`SELECT count(*) FROM issues c JOIN issues p ON p.id=c.parent_id WHERE c.org_id=$1 AND c.title='C' AND p.title='B'`, e.orgID) != 1 {
		t.Error("the parent follows the colliding alias")
	}

	// A new issue type becomes a label only when the label exists or labels are made.
	csv = "Summary,Issue key,Issue type\nT1,TY-1,Story\n"
	opts["source"] = "ty"
	e.must(200, e.fileImport(e.chen, opts, csv)).json(t, &a)
	if a.Created != 1 || a.MissingLabels.Count != 0 || e.fcount(`SELECT count(*) FROM labels WHERE org_id=$1 AND lower(name)='story'`, e.orgID) != 0 {
		t.Errorf("issue type without createLabels: %+v", a)
	}
	opts["source"] = "ty2"
	opts["createLabels"] = true
	e.must(200, e.fileImport(e.chen, opts, csv)).json(t, &a)
	if a.Created != 1 || a.Labelled != 1 || e.fcount(`SELECT count(*) FROM labels WHERE org_id=$1 AND lower(name)='story'`, e.orgID) != 1 {
		t.Errorf("issue type with createLabels: %+v", a)
	}

	// An assignee who is a member but has no access to the team is still
	// matched (decisions-T102 #15): the admin chose the team.
	u := e.newHuman("selmember", "sel@example.com", "member")
	if _, err := e.pool.Exec(context.Background(), `UPDATE org_members SET team_access='selected' WHERE org_id=$1 AND user_id=$2`, e.orgID, u.ID); err != nil {
		t.Fatal(err)
	}
	opts["source"] = "sel"
	opts["createLabels"] = false
	delete(opts, "preset")
	e.must(200, e.fileImport(e.chen, opts, "id,title,assignee\ns1,Mine,sel@example.com\n")).json(t, &a)
	if a.Assigned != 1 {
		t.Errorf("restricted member: %+v", a)
	}
}

// An import with parents and concurrent re-parenting PATCHes must not
// deadlock (lock order: parent lock, rank lock, counter; decisions-T14 #10).
func TestFileImport_ConcurrentWithReparent(t *testing.T) {
	e := newEnv(t)
	i1 := e.createIssue(e.chen, map[string]any{"title": "p1", "team": "ORB"})
	i2 := e.createIssue(e.chen, map[string]any{"title": "p2", "team": "ORB"})
	done := make(chan string, 2)
	go func() {
		for n := 0; n < 15; n++ {
			csv := "id,title,parent\na" + strconv.Itoa(n) + ",A,b" + strconv.Itoa(n) + "\nb" + strconv.Itoa(n) + ",B,\n"
			r := e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import", "source": "cc"}, csv)
			if r.status != 200 {
				done <- "import " + strconv.Itoa(r.status) + " " + string(r.body)
				return
			}
		}
		done <- ""
	}()
	go func() {
		for n := 0; n < 15; n++ {
			r, err := e.request("PATCH", "/api/v1/orgs/orbit/issues/"+i1.Identifier, e.chen, map[string]any{"parent": i2.Identifier, "state": "Todo"})
			if err != nil || (r.status != 200 && r.status != 409) {
				done <- "patch failed"
				return
			}
			r, err = e.request("PATCH", "/api/v1/orgs/orbit/issues/"+i1.Identifier, e.chen, map[string]any{"parent": nil, "state": "Backlog"})
			if err != nil || (r.status != 200 && r.status != 409) {
				done <- "patch2 failed"
				return
			}
		}
		done <- ""
	}()
	for k := 0; k < 2; k++ {
		if msg := <-done; msg != "" {
			t.Fatal(msg)
		}
	}
}

// rawMultipart posts form fields (name -> value, with the options part first)
// or an explicit ordered part list.
func (e *env) rawMultipart(token string, fields map[string]string, parts [][2]string) resp {
	e.t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	if parts == nil {
		parts = [][2]string{{"options", fields["options"]}, {"file", fields["file"]}}
	}
	for _, p := range parts {
		var w io.Writer
		if p[0] == "file" {
			w, _ = mw.CreateFormFile("file", "a.csv")
		} else {
			w, _ = mw.CreateFormField(p[0])
		}
		_, _ = io.WriteString(w, p[1])
	}
	_ = mw.Close()
	return e.rawFileImport(token, mw.FormDataContentType(), &b)
}

func TestFileImport_UpdateExisting(t *testing.T) {
	e := newEnv(t)
	e.newHuman("dana", "dana@example.com", "member")
	ctx := context.Background()
	opts := map[string]any{"team": "ORB", "mode": "import", "source": "tupd"}
	first := "ID,Title,Description,Status,Assignee,Priority,Estimate,Labels\n" +
		"U-1,Alpha,first text,To Do,,Low,3,\n" +
		"U-2,Beta,keep me,To Do,dana@example.com,High,,\n"
	var a fileImportAnswer
	e.must(200, e.fileImport(e.chen, opts, first)).json(t, &a)
	if a.Created != 2 {
		t.Fatalf("first %+v", a)
	}
	issueVer := func(title string) int {
		return e.fcount(`SELECT version FROM issues WHERE org_id=$1 AND title=$2`, e.orgID, title)
	}
	v1 := issueVer("Beta")

	second := "ID,Title,Description,Status,Assignee,Priority,Estimate,Labels\n" +
		"U-1,Alpha renamed,=2+2,Done,,Urgent,,\n" +
		"U-2,Beta,,,,,,\n"

	// Default: a re-run skips and never overwrites.
	var b fileImportAnswer
	e.must(200, e.fileImport(e.chen, opts, second)).json(t, &b)
	if b.Skipped != 2 || b.Created != 0 || e.fcount(`SELECT count(*) FROM issues WHERE org_id=$1 AND title='Alpha renamed'`, e.orgID) != 0 {
		t.Fatalf("default rerun %+v", b)
	}
	// A dry run with the option writes nothing.
	opts["updateExisting"] = true
	opts["mode"] = "dry_run"
	var d struct{ Updated, Unchanged, Skipped int }
	e.must(200, e.fileImport(e.chen, opts, second)).json(t, &d)
	if d.Updated != 1 || d.Unchanged != 1 || d.Skipped != 0 || e.fcount(`SELECT count(*) FROM issues WHERE org_id=$1 AND title='Alpha renamed'`, e.orgID) != 0 {
		t.Fatalf("dry %+v", d)
	}
	opts["mode"] = "import"
	var c struct {
		Updated, Unchanged, Created, UpdateRefused int
		Committed                                  bool
	}
	e.must(200, e.fileImport(e.chen, opts, second)).json(t, &c)
	if !c.Committed || c.Updated != 1 || c.Unchanged != 1 || c.Created != 0 {
		t.Fatalf("update %+v", c)
	}
	if e.fcount(`SELECT count(*) FROM issues i JOIN workflow_states s ON s.id=i.state_id WHERE i.org_id=$1 AND i.title='Alpha renamed' AND i.description LIKE '=2+2%Imported from tupd U-1' AND s.type='completed' AND i.completed_at IS NOT NULL AND i.priority=1 AND i.estimate=3 AND i.version=2`, e.orgID) != 1 {
		t.Fatal("alpha not updated, or an empty cell cleared the estimate")
	}
	if issueVer("Beta") != v1 || e.fcount(`SELECT count(*) FROM issues WHERE org_id=$1 AND title='Beta' AND description LIKE 'keep me%' AND assignee_id IS NOT NULL AND priority=2`, e.orgID) != 1 {
		t.Fatal("an empty row changed Beta")
	}
	if e.fcount(`SELECT count(*) FROM issue_state_changes WHERE org_id=$1 AND source='import'`, e.orgID) != 3 {
		t.Fatal("state history of the update")
	}

	// Another team of the same org: the issue is never touched.
	tx, _ := e.pool.Begin(ctx)
	if _, err := tracker.CreateTeamTx(ctx, e.q.WithTx(tx), e.orgID, "SEC", "Second", ""); err != nil {
		t.Fatal(err)
	}
	_ = tx.Commit(ctx)
	opts["team"] = "SEC"
	var r struct{ Updated, UpdateRefused, Created int }
	e.must(200, e.fileImport(e.chen, opts, "ID,Title\nU-1,Hijacked\n")).json(t, &r)
	if r.UpdateRefused != 1 || r.Updated != 0 || e.fcount(`SELECT count(*) FROM issues WHERE org_id=$1 AND title='Hijacked'`, e.orgID) != 0 {
		t.Fatalf("other team %+v", r)
	}
	opts["team"] = "ORB"

	// An archived issue is refused.
	if _, err := e.pool.Exec(ctx, `UPDATE issues SET archived_at=now() WHERE org_id=$1 AND title='Beta'`, e.orgID); err != nil {
		t.Fatal(err)
	}
	e.must(200, e.fileImport(e.chen, opts, "ID,Title\nU-2,Beta archived edit\n")).json(t, &r)
	if r.UpdateRefused != 1 || e.fcount(`SELECT count(*) FROM issues WHERE org_id=$1 AND title='Beta archived edit'`, e.orgID) != 0 {
		t.Fatalf("archived %+v", r)
	}
}

// The memory of another org with the same source and external id never lets a
// run in this org touch that org's issue.
func TestFileImport_UpdateExistingCrossOrg(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other := e.newOrg("other", "OTH")
	var stateID, teamID uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT s.id, s.team_id FROM workflow_states s WHERE s.org_id=$1 AND s.archived_at IS NULL LIMIT 1`, other).Scan(&stateID, &teamID); err != nil {
		t.Fatal(err)
	}
	var id uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO issues (org_id, team_id, number, title, state_id) VALUES ($1,$2,1,'Other org issue',$3) RETURNING id`, other, teamID, stateID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO import_mappings (org_id, source, entity_type, source_id, target_id) VALUES ($1,'tx','issue','X-1',$2)`, other, id); err != nil {
		t.Fatal(err)
	}
	var a struct{ Created, Updated, Skipped, UpdateRefused int }
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import", "source": "tx", "updateExisting": true}, "ID,Title\nX-1,Mine\n")).json(t, &a)
	if a.Created != 1 || a.Updated != 0 {
		t.Fatalf("cross-org %+v", a)
	}
	if e.fcount(`SELECT count(*) FROM issues WHERE id=$1 AND title='Other org issue'`, id) != 1 {
		t.Fatal("the other org's issue changed")
	}
}

// An update row whose cell the importer cannot understand must change nothing
// (decisions-T102 #42): never the default state, never priority 0, no date, no assignee.
func TestFileImport_UpdateExistingIgnoresUnusableCells(t *testing.T) {
	e := newEnv(t)
	e.newHuman("dana", "dana@example.com", "member")
	opts := map[string]any{"team": "ORB", "mode": "import", "source": "tbad", "updateExisting": true}
	var a fileImportAnswer
	e.must(200, e.fileImport(e.chen, opts, "ID,Title,Status,Priority,Due Date,Assignee,Estimate\nG-1,Keep,Done,High,2030-01-02,dana@example.com,5\n")).json(t, &a)
	if a.Created != 1 {
		t.Fatalf("seed %+v", a)
	}
	v := e.fcount(`SELECT version FROM issues WHERE org_id=$1 AND title='Keep'`, e.orgID)
	var b struct{ Updated, Unchanged int }
	e.must(200, e.fileImport(e.chen, opts, "ID,Title,Status,Priority,Due Date,Assignee,Estimate\nG-1,Keep,Weird Status,Banana,notadate,nobody@example.com,abc\n")).json(t, &b)
	if b.Unchanged != 1 || b.Updated != 0 {
		t.Fatalf("answer %+v", b)
	}
	if e.fcount(`SELECT count(*) FROM issues i JOIN workflow_states s ON s.id=i.state_id WHERE i.org_id=$1 AND i.title='Keep' AND s.type='completed' AND i.priority=2 AND i.due_date='2030-01-02' AND i.assignee_id IS NOT NULL AND i.estimate=5 AND i.version=$2`, e.orgID, v) != 1 {
		t.Fatal("an unusable cell changed or cleared a value")
	}
}

func TestFileImport_UpdateExistingLabelAndCompletedKept(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	opts := map[string]any{"team": "ORB", "mode": "import", "source": "tlbl", "updateExisting": true, "createLabels": true}
	e.must(200, e.fileImport(e.chen, opts, "ID,Title,Status,Labels\nL-1,Lab,Done,\nL-2,Shipit,Done,\n")).json(t, &fileImportAnswer{})
	// A second completed state in the same team.
	if _, err := e.pool.Exec(ctx, `INSERT INTO workflow_states (org_id, team_id, name, type, position) SELECT org_id, id, 'Shipped', 'completed', 99 FROM teams WHERE org_id=$1 AND key='ORB'`, e.orgID); err != nil {
		t.Fatal(err)
	}
	v := e.fcount(`SELECT version FROM issues WHERE org_id=$1 AND title='Lab'`, e.orgID)
	var b struct{ Updated, Unchanged int }
	e.must(200, e.fileImport(e.chen, opts, "ID,Title,Labels\nL-1,Lab,newlbl\n")).json(t, &b)
	if b.Updated != 1 || e.fcount(`SELECT version FROM issues WHERE org_id=$1 AND title='Lab'`, e.orgID) != v+1 ||
		e.fcount(`SELECT count(*) FROM issue_labels il JOIN labels l ON l.id=il.label_id JOIN issues i ON i.id=il.issue_id WHERE i.title='Lab' AND i.org_id=$1 AND l.name='newlbl'`, e.orgID) != 1 {
		t.Fatalf("label-only update %+v", b)
	}
	if e.fcount(`SELECT count(*) FROM issues WHERE org_id=$1 AND title='Shipit' AND completed_at IS NOT NULL`, e.orgID) != 1 {
		t.Fatal("seed")
	}
	var before string
	if err := e.pool.QueryRow(ctx, `SELECT completed_at::text FROM issues WHERE org_id=$1 AND title='Shipit'`, e.orgID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	e.must(200, e.fileImport(e.chen, opts, "ID,Title,Status\nL-2,Shipit,Shipped\n")).json(t, &b)
	var after, st string
	if err := e.pool.QueryRow(ctx, `SELECT i.completed_at::text, s.name FROM issues i JOIN workflow_states s ON s.id=i.state_id WHERE i.org_id=$1 AND i.title='Shipit'`, e.orgID).Scan(&after, &st); err != nil {
		t.Fatal(err)
	}
	if st != "Shipped" || after != before {
		t.Fatalf("state %s completed_at %s -> %s", st, before, after)
	}
}

// The update reads its rows FOR UPDATE: a row another transaction holds makes
// the import wait, then answer 503 with nothing written.
func TestFileImport_UpdateExistingRowLock(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	opts := map[string]any{"team": "ORB", "mode": "import", "source": "tlock", "updateExisting": true}
	e.must(200, e.fileImport(e.chen, opts, "ID,Title\nK-1,Locked\n")).json(t, &fileImportAnswer{})
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM issues WHERE org_id=$1 AND title='Locked' FOR UPDATE`, e.orgID); err != nil {
		t.Fatal(err)
	}
	e.must(503, e.fileImport(e.chen, opts, "ID,Title\nK-1,Renamed\n"))
	_ = tx.Rollback(ctx)
	if e.fcount(`SELECT count(*) FROM issues WHERE org_id=$1 AND title='Renamed'`, e.orgID) != 0 {
		t.Fatal("wrote while locked")
	}
}
