package api

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"
)

// LAUN-385: created and updated times, comments, Jira JSON custom fields, date order.

type fileImportExtra struct {
	fileImportAnswer
	DatesSet                int
	DatesInvalid            int
	CommentsCreated         int
	CommentsCut             int
	CommentsDropped         int
	UnmatchedCommentAuthors struct {
		Count  int
		Values []string
	}
	EstimateInvalid int
	Updated         int
}

func (e *env) issueTimes(ext string) (created, updated time.Time, version int) {
	e.t.Helper()
	err := e.pool.QueryRow(context.Background(), `SELECT i.created_at, i.updated_at, i.version FROM issues i
		JOIN import_mappings m ON m.org_id = i.org_id AND m.target_id = i.id AND m.entity_type='issue'
		WHERE i.org_id=$1 AND m.source_id=$2`, e.orgID, ext).Scan(&created, &updated, &version)
	if err != nil {
		e.t.Fatal(err)
	}
	return
}

func TestFileImport_DatesAndComments(t *testing.T) {
	e := newEnv(t)
	e.newHuman("dana", "dana@example.com", "member")
	future := time.Now().UTC().AddDate(1, 0, 0).Format("2006-01-02")
	file := "ID,Title,Created,Updated,Comment,Comment\n" +
		"D-1,Dated,03/04/2024 10:30,05/04/2024 11:00,\"dana@example.com\",\"=HYPERLINK(\"\"http://example.com\"\")\"\n" +
		"D-2,Future," + future + ",not a date,plain,\n" +
		"D-3,UpdatedOnly,,2024-02-01,,\n"
	// The comment cells here are bare text; the next file uses the Jira cell form.
	opts := map[string]any{"team": "ORB", "mode": "dry_run", "source": "dts", "dateFormat": "dmy"}
	evs := e.fcount(`SELECT count(*) FROM events WHERE org_id=$1`, e.orgID)
	users := e.fcount(`SELECT count(*) FROM users`)
	var dry, run fileImportExtra
	e.must(200, e.fileImport(e.chen, opts, file)).json(t, &dry)
	if e.fcount(`SELECT count(*) FROM comments WHERE org_id=$1`, e.orgID) != 0 {
		t.Fatal("dry run wrote a comment")
	}
	opts["mode"] = "import"
	e.must(200, e.fileImport(e.chen, opts, file)).json(t, &run)
	for _, a := range []fileImportExtra{dry, run} {
		if a.Created != 3 || a.DatesSet != 2 || a.DatesInvalid != 2 || a.CommentsCreated != 3 || a.Errors != 0 {
			t.Fatalf("counts %+v", a)
		}
	}
	if dry.CommentsCreated != run.CommentsCreated || dry.DatesSet != run.DatesSet || dry.DatesInvalid != run.DatesInvalid {
		t.Fatal("dry run and import disagree")
	}
	c, u, v := e.issueTimes("D-1")
	if c.Format("2006-01-02 15:04") != "2024-04-03 10:30" || u.Format("2006-01-02 15:04") != "2024-04-05 11:00" || v != 1 {
		t.Fatalf("D-1 %v %v v%d", c, u, v)
	}
	// LAUN-424: imported_at is set exactly on the issues that got the file's dates.
	for ext, want := range map[string]bool{"D-1": true, "D-2": false, "D-3": true} {
		var at *time.Time
		if err := e.pool.QueryRow(context.Background(), `SELECT i.imported_at FROM issues i
			JOIN import_mappings m ON m.org_id = i.org_id AND m.target_id = i.id AND m.entity_type='issue'
			WHERE i.org_id=$1 AND m.source_id=$2`, e.orgID, ext).Scan(&at); err != nil {
			t.Fatal(err)
		}
		if (at != nil) != want || (at != nil && time.Since(*at) > time.Minute) {
			t.Fatalf("%s imported_at %v, want set=%v", ext, at, want)
		}
	}
	c, u, _ = e.issueTimes("D-2") // future and unreadable: import time
	if time.Since(c) > time.Minute || time.Since(u) > time.Minute {
		t.Fatalf("D-2 %v %v", c, u)
	}
	c, u, _ = e.issueTimes("D-3")
	if c.Format("2006-01-02") != "2024-02-01" || !u.Equal(c) {
		t.Fatalf("D-3 %v %v", c, u)
	}
	var formula string
	if err := e.pool.QueryRow(context.Background(), `SELECT body FROM comments WHERE org_id=$1 AND body LIKE '=HYPER%'`, e.orgID).Scan(&formula); err != nil {
		t.Fatal(err)
	}
	if e.fcount(`SELECT count(*) FROM events WHERE org_id=$1`, e.orgID) != evs || e.fcount(`SELECT count(*) FROM users`) != users {
		t.Fatal("the import made an event or a user")
	}
	// A re-run skips: no second comment.
	e.must(200, e.fileImport(e.chen, opts, file)).json(t, &run)
	if run.Created != 0 || run.Skipped != 3 || run.CommentsCreated != 0 || e.fcount(`SELECT count(*) FROM comments WHERE org_id=$1`, e.orgID) != 3 {
		t.Fatalf("rerun %+v", run)
	}
}

func TestFileImport_JiraCSVCommentCellAndAuthors(t *testing.T) {
	e := newEnv(t)
	e.newHuman("dana", "dana@example.com", "member")
	file := "Issue key,Summary,Comment,Comment,Created\n" +
		"J-1,With comments,12/Mar/24 2:15 PM;dana@example.com;Matched author,13/Mar/24 9:00 AM;Stranger Danger;Unknown author text,15/Jan/24 8:00 AM\n"
	var a fileImportExtra
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import", "preset": "jira"}, file)).json(t, &a)
	if a.CommentsCreated != 2 || a.DatesSet != 1 || a.UnmatchedCommentAuthors.Count != 1 || a.UnmatchedCommentAuthors.Values[0] != "Stranger Danger" {
		t.Fatalf("%+v", a)
	}
	rows, err := e.pool.Query(context.Background(), `SELECT body, author_id IS NOT NULL, created_at FROM comments WHERE org_id=$1 ORDER BY created_at`, e.orgID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var b string
		var has bool
		var at time.Time
		if err := rows.Scan(&b, &has, &at); err != nil {
			t.Fatal(err)
		}
		got = append(got, b+"|"+at.Format("2006-01-02"))
		if strings.HasPrefix(b, "Stranger Danger wrote:") == has {
			t.Fatalf("author link wrong: %q %v", b, has)
		}
	}
	if len(got) != 2 || got[0] != "Matched author|2024-03-12" || !strings.HasSuffix(got[1], "|2024-03-13") {
		t.Fatalf("%q", got)
	}
}

func TestFileImport_AmbiguousDateNeedsOrder(t *testing.T) {
	e := newEnv(t)
	file := "ID,Title,Created,Due date\nA-1,T,03/04/2024,03/04/2024\n"
	var a fileImportExtra
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "dry_run", "source": "amb"}, file)).json(t, &a)
	if a.DatesSet != 0 || a.DatesInvalid != 1 {
		t.Fatalf("auto: %+v", a)
	}
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import", "source": "amb", "dateFormat": "mdy"}, file)).json(t, &a)
	c, _, _ := e.issueTimes("A-1")
	var due string
	if err := e.pool.QueryRow(context.Background(), `SELECT due_date::text FROM issues WHERE org_id=$1 AND title='T'`, e.orgID).Scan(&due); err != nil {
		t.Fatal(err)
	}
	if c.Format("2006-01-02") != "2024-03-04" || due != "2024-03-04" {
		t.Fatalf("mdy %v %s", c, due)
	}
	e.must(400, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "dry_run", "dateFormat": "ymd"}, file))
	e.must(400, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "dry_run", "preset": "jira_json", "jiraFields": map[string]any{"epic": "x; drop table"}}, "[]"))
}

func TestFileImport_JiraJSONCustomFieldsAndComments(t *testing.T) {
	e := newEnv(t)
	doc := `{"issues":[
	 {"id":"1","key":"E-1","fields":{"summary":"Epic","customfield_10016":5,"created":"2024-05-01T10:00:00.000+0000","updated":"2024-05-02T10:00:00.000+0000",
	   "comment":{"comments":[{"author":{"displayName":"Eve"},"body":"=cmd|' /C calc'!A0","created":"2024-05-01T11:00:00.000+0000"},
	   {"author":{"displayName":"Bob"},"body":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"adf text"}]}]}}]}}},
	 {"id":"2","key":"E-2","fields":{"summary":"Child","customfield_10016":"3.4","customfield_10014":"E-1"}},
	 {"id":"3","key":"E-3","fields":{"summary":"Bad","customfield_10016":"lots","customfield_10014":{"key":"E-2"}}}
	]}`
	opts := map[string]any{"team": "ORB", "mode": "import", "preset": "jira_json", "jiraFields": map[string]any{"estimate": "customfield_10016", "epic": "customfield_10014"}}
	var a fileImportExtra
	e.must(200, e.fileImport(e.chen, opts, doc)).json(t, &a)
	if a.Created != 3 || a.ParentsSet != 2 || a.EstimateInvalid != 1 || a.CommentsCreated != 2 || a.DatesSet != 1 {
		t.Fatalf("%+v", a)
	}
	var est *int32
	_ = e.pool.QueryRow(context.Background(), `SELECT estimate FROM issues WHERE org_id=$1 AND title='Child'`, e.orgID).Scan(&est)
	if est == nil || *est != 3 {
		t.Fatalf("estimate %v", est)
	}
	// Without the options, the custom fields are not read.
	delete(opts, "jiraFields")
	opts["source"] = "jira2"
	e.must(200, e.fileImport(e.chen, opts, doc)).json(t, &a)
	if a.ParentsSet != 0 {
		t.Fatalf("custom fields read without options: %+v", a)
	}
}

func TestFileImport_HugeAndHostileComments(t *testing.T) {
	e := newEnv(t)
	huge := strings.Repeat("x", 70<<10)
	file := "ID,Title,Comment\n" +
		"H-1,HugeCell," + huge + "\n" +
		"H-3,Ctl,\"a\x01b\"\n"
	var a fileImportExtra
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import", "source": "huge"}, file)).json(t, &a)
	if a.Errors != 1 || a.Created != 1 || a.CommentsCreated != 1 {
		t.Fatalf("%+v", a)
	}
	if e.fcount(`SELECT count(*) FROM comments WHERE org_id=$1 AND body='ab'`, e.orgID) != 1 {
		t.Fatal("control character kept")
	}
	// Jira JSON: a body over the table limit is cut, more than 50 comments are dropped.
	var cs []string
	cs = append(cs, `{"body":"`+strings.Repeat("y", 100005)+`"}`)
	for i := 0; i < 54; i++ {
		cs = append(cs, `{"body":"c"}`)
	}
	doc := `[{"key":"H-9","fields":{"summary":"Many","comment":{"comments":[` + strings.Join(cs, ",") + `]}}}]`
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import", "preset": "jira_json"}, doc)).json(t, &a)
	if a.CommentsCreated != 50 || a.CommentsDropped != 5 || a.CommentsCut != 1 {
		t.Fatalf("%+v", a)
	}
	if e.fcount(`SELECT count(*) FROM comments WHERE org_id=$1 AND char_length(body)=100000`, e.orgID) != 1 {
		t.Fatal("long body not cut to the limit")
	}
}

func TestFileImport_CommentCapPerFile(t *testing.T) {
	e := newEnv(t)
	var b strings.Builder
	b.WriteString("ID,Title")
	for i := 0; i < 50; i++ {
		b.WriteString(",Comment")
	}
	b.WriteString("\n")
	for r := 0; r < 210; r++ { // 10,500 comments
		b.WriteString("C-" + strconv.Itoa(r) + ",T")
		for i := 0; i < 50; i++ {
			b.WriteString(",c")
		}
		b.WriteString("\n")
	}
	var a fileImportExtra
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import", "source": "cap"}, b.String())).json(t, &a)
	if a.Created != 210 || a.CommentsCreated != 10000 || a.CommentsDropped != 500 {
		t.Fatalf("%+v", a)
	}
	if n := e.fcount(`SELECT count(*) FROM comments WHERE org_id=$1`, e.orgID); n != 10000 {
		t.Fatalf("%d comments stored", n)
	}
}

func TestFileImport_CommentAuthorNotAMember(t *testing.T) {
	e := newEnv(t)
	e.newUser("outsider") // a user of no org here
	file := "ID,Title,Comment\nN-1,T,\"2024-01-05;outsider;hi\"\nN-2,T2,\"2024-01-05;fixed;done\"\n"
	var a fileImportExtra
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import", "source": "nm"}, file)).json(t, &a)
	if a.CommentsCreated != 2 || a.UnmatchedCommentAuthors.Count != 2 {
		t.Fatalf("%+v", a)
	}
	if e.fcount(`SELECT count(*) FROM comments WHERE org_id=$1 AND author_id IS NULL AND (body LIKE 'outsider wrote:%' OR body LIKE 'fixed wrote:%')`, e.orgID) != 2 {
		t.Fatal("an unmatched author must be null with the name in the text")
	}
}

func TestFileImport_UpdateExistingLeavesDatesAndComments(t *testing.T) {
	e := newEnv(t)
	first := "ID,Title,Created,Comment\nU-1,One,2024-01-02,first\n"
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import", "source": "upd"}, first))
	c0, _, _ := e.issueTimes("U-1")
	var a fileImportExtra
	second := "ID,Title,Created,Updated,Comment\nU-1,One renamed,2023-05-05,2023-06-06,second\n"
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import", "source": "upd", "updateExisting": true}, second)).json(t, &a)
	if a.Updated != 1 || a.DatesSet != 0 || a.CommentsCreated != 0 {
		t.Fatalf("%+v", a)
	}
	c1, u1, _ := e.issueTimes("U-1")
	if !c1.Equal(c0) || u1.Year() < 2026 { // updated_at moves with the update, created_at never
		t.Fatalf("created %v updated %v", c1, u1)
	}
	if e.fcount(`SELECT count(*) FROM comments WHERE org_id=$1`, e.orgID) != 1 {
		t.Fatal("update made a comment")
	}
}

func TestFileImport_CommentCellExactly64KiB(t *testing.T) {
	e := newEnv(t)
	body := strings.Repeat("z", 64<<10)
	var a fileImportExtra
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import", "source": "k64"}, "ID,Title,Comment\nK-1,T,"+body+"\n")).json(t, &a)
	if a.Created != 1 || a.CommentsCreated != 1 || a.Errors != 0 {
		t.Fatalf("csv %+v", a)
	}
	doc := `[{"key":"K-2","fields":{"summary":"T","comment":{"comments":[{"body":"` + body + `"}]}}}]`
	e.must(200, e.fileImport(e.chen, map[string]any{"team": "ORB", "mode": "import", "preset": "jira_json"}, doc)).json(t, &a)
	if a.CommentsCreated != 1 {
		t.Fatalf("json %+v", a)
	}
	if e.fcount(`SELECT count(*) FROM comments WHERE org_id=$1 AND char_length(body)=65536`, e.orgID) != 2 {
		t.Fatal("both 64 KiB comments should be stored whole")
	}
}
