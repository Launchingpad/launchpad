package fileimport

import (
	"errors"
	"strings"
	"testing"
)

func parse(t *testing.T, s string, o Options) *Result {
	t.Helper()
	r, err := ParseCSV(strings.NewReader(s), o)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return r
}

func TestCSVBasic(t *testing.T) {
	r := parse(t, "\xEF\xBB\xBFID,Title,Status,Assignee,Labels,Priority,Parent,Due date\nA1,Fix it,Open,a@example.com,\"bug, ui\",High,,2026-12-01\nA2,Sub,Done,,,,A1,\n", Options{})
	if len(r.Rows) != 2 || !r.HasExtern {
		t.Fatalf("rows %d extern %v", len(r.Rows), r.HasExtern)
	}
	a := r.Rows[0]
	if a.ExternalID != "A1" || a.Title != "Fix it" || a.Assignee != "a@example.com" || len(a.Labels) != 2 || a.Priority != "High" || a.Line != 2 {
		t.Fatalf("row %+v", a)
	}
	if r.Rows[1].Parent != "A1" {
		t.Fatalf("parent %+v", r.Rows[1])
	}
}

func TestCSVInjectionCellsAreData(t *testing.T) {
	r := parse(t, "title,description\n=cmd|' /C calc'!A0,+1+1\n@SUM(A1),-2\n", Options{})
	if r.Rows[0].Title != "=cmd|' /C calc'!A0" || r.Rows[0].Description != "+1+1" || r.Rows[1].Title != "@SUM(A1)" || r.Rows[1].Description != "-2" {
		t.Fatalf("cells changed: %+v", r.Rows)
	}
}

func TestCSVRejects(t *testing.T) {
	cases := map[string]string{
		"nul":     "title\nab\x00c\n",
		"utf16":   "\xff\xfet\x00",
		"badutf8": "title\n\xff\xfe\n",
		"empty":   "",
		"notitle": "foo,bar\n1,2\n",
		"unclose": "title\n\"abc\n",
	}
	for name, in := range cases {
		_, err := ParseCSV(strings.NewReader(in), Options{})
		if err == nil || !IsFormat(err) {
			t.Errorf("%s: err %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "abc") {
			t.Errorf("%s: error quotes the file: %v", name, err)
		}
	}
}

func TestCSVCaps(t *testing.T) {
	var b strings.Builder
	b.WriteString("title\n")
	for i := 0; i <= MaxRows; i++ {
		b.WriteString("x\n")
	}
	if _, err := ParseCSV(strings.NewReader(b.String()), Options{}); err == nil || !IsFormat(err) {
		t.Fatalf("rows: %v", err)
	}
	h := strings.Repeat("c,", MaxColumns) + "title\n"
	if _, err := ParseCSV(strings.NewReader(h), Options{}); err == nil || !IsFormat(err) {
		t.Fatalf("cols: %v", err)
	}
	r := parse(t, "title,description\nok,fine\nbig,"+strings.Repeat("a", MaxCellBytes+1)+"\n", Options{})
	if len(r.Rows) != 1 || len(r.Errors) != 1 || r.Errors[0].Line != 3 {
		t.Fatalf("cell cap: %+v %+v", r.Rows, r.Errors)
	}
}

func TestJiraPreset(t *testing.T) {
	in := "Summary,Issue key,Issue id,Status,Labels,Labels,Parent,Custom field (Story point estimate),Sprint\n" +
		"One,PRJ-1,100,To Do,a,b,,3,S1\nTwo,PRJ-2,101,Done,,,100,,\n"
	r := parse(t, in, Options{Preset: PresetJira})
	if r.Rows[0].ExternalID != "PRJ-1" || len(r.Rows[0].AltIDs) != 1 || r.Rows[0].AltIDs[0] != "100" || len(r.Rows[0].Labels) != 2 || r.Rows[0].Estimate != "3" {
		t.Fatalf("%+v", r.Rows[0])
	}
	if r.Rows[1].Parent != "100" {
		t.Fatalf("%+v", r.Rows[1])
	}
	if len(r.Ignored) != 1 || r.Ignored[0] != "Sprint" {
		t.Fatalf("ignored %v", r.Ignored)
	}
}

func TestColumnsOverrideAndDelimiter(t *testing.T) {
	r := parse(t, "Name;Ticket;Notes\nx;K-1;hello\n", Options{Columns: map[string]string{"title": "Notes", "externalId": "Ticket"}})
	if r.Rows[0].Title != "hello" || r.Rows[0].ExternalID != "K-1" {
		t.Fatalf("%+v", r.Rows[0])
	}
	if _, err := ParseCSV(strings.NewReader("a,b\n1,2\n"), Options{Columns: map[string]string{"title": "zzz"}}); err == nil {
		t.Fatal("unknown header accepted")
	}
	if _, err := ParseCSV(strings.NewReader("a,b\n1,2\n"), Options{Columns: map[string]string{"bogus": "a"}}); err == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestJiraJSON(t *testing.T) {
	in := `{"startAt":0,"issues":[{"id":"100","key":"P-1","fields":{"summary":"One","description":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hello"}]}]},"status":{"name":"Done"},"assignee":{"emailAddress":"a@example.com"},"labels":["x"],"priority":{"name":"High"},"duedate":"2026-12-01"}},{"id":"101","key":"P-2","fields":{"summary":"Two","description":"plain","parent":{"key":"P-1"}}}]}`
	r, err := ParseJiraJSON(strings.NewReader(in), JSONOptions{})
	if err != nil || len(r.Rows) != 2 {
		t.Fatalf("%v %+v", err, r)
	}
	if r.Rows[0].Description != "Hello" || r.Rows[0].State != "Done" || r.Rows[0].Assignee != "a@example.com" || r.Rows[1].Parent != "P-1" || r.Rows[1].Description != "plain" {
		t.Fatalf("%+v", r.Rows)
	}
	r, err = ParseJiraJSON(strings.NewReader(`[{"key":"P-9","fields":{"summary":"S"}}]`), JSONOptions{})
	if err != nil || len(r.Rows) != 1 {
		t.Fatalf("array: %v", err)
	}
	for _, bad := range []string{`{"x":1}`, `nope`, `5`, "{\"issues\":[{\"key\":\"a\x00\"}]}"} {
		if _, err := ParseJiraJSON(strings.NewReader(bad), JSONOptions{}); err == nil || !IsFormat(err) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestReadErrorPasses(t *testing.T) {
	if _, err := ParseCSV(errReader{}, Options{}); err == nil {
		t.Fatal("no error")
	}
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]int{"Highest": 1, "high": 2, "Medium": 3, "Lowest": 4, "": 0, "2": 2} {
		if p, ok := Priority(in); !ok || p != want {
			t.Errorf("priority %q: %d %v", in, p, ok)
		}
	}
	if _, ok := Priority("whenever"); ok {
		t.Error("unknown priority ok")
	}
	if ty, ok := StateType("In  Progress"); !ok || ty != "started" {
		t.Error("state type")
	}
	if d, ok := DueDate("15/Nov/26 12:00 AM"); !ok || d != "2026-11-15" {
		t.Errorf("due %q %v", d, ok)
	}
	if _, ok := DueDate("soon"); ok {
		t.Error("bad due ok")
	}
	if e, ok := Estimate("2.6"); !ok || *e != 3 {
		t.Error("estimate")
	}
	if _, ok := Estimate("5000"); ok {
		t.Error("big estimate ok")
	}
	if CleanText("a\x00b\x07c\r\nd\te") != "abc\nd\te" {
		t.Errorf("clean %q", CleanText("a\x00b\x07c\r\nd\te"))
	}
}

func TestWideRowIsRefusedWithoutItsMemory(t *testing.T) {
	in := "title\n" + strings.Repeat(",", 10<<20)
	if _, err := ParseCSV(strings.NewReader(in), Options{}); err == nil || !IsFormat(err) {
		t.Fatalf("wide row: %v", err)
	}
	// Commas inside quotes are text, not fields.
	r := parse(t, "title,description\nx,\""+strings.Repeat(",", 5000)+"\"\n", Options{})
	if len(r.Rows) != 1 {
		t.Fatal("quoted commas refused")
	}
}

func TestJiraEpicLinkAndIssueType(t *testing.T) {
	in := "Summary,Issue key,Issue Type,Custom field (Epic Link),Parent\nA,P-1,Story,P-9,\nB,P-2,Bug,P-9,P-1\n"
	r := parse(t, in, Options{Preset: PresetJira})
	if r.Rows[0].Parent != "P-9" || r.Rows[1].Parent != "P-1" || r.Rows[0].IssueType != "Story" {
		t.Fatalf("%+v", r.Rows)
	}
}

func TestJiraJSONNulAndNestedADF(t *testing.T) {
	in := `{"issues":[{"id":"1\u0000","key":"K\u0000-1","fields":{"summary":"S","parent":{"key":"Q\u0000"},"issuetype":{"name":"Ta\u0000sk"},"description":{"type":"doc","content":[{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"one"}]},{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"nested"}]}]}]}]}]}]}}}]}`
	r, err := ParseJiraJSON(strings.NewReader(in), JSONOptions{})
	if err != nil {
		t.Fatal(err)
	}
	g := r.Rows[0]
	if g.ExternalID != "K-1" || g.AltIDs[0] != "1" || g.Parent != "Q" || g.IssueType != "Task" {
		t.Fatalf("%+v", g)
	}
	if !strings.Contains(g.Description, "- one") || !strings.Contains(g.Description, "- nested") {
		t.Fatalf("adf %q", g.Description)
	}
}

func TestTimestampOrderAndLimits(t *testing.T) {
	for _, c := range []struct {
		in, order, want string
		ok              bool
	}{
		{"2024-03-04", "", "2024-03-04", true},
		{"03/04/2024", "", "", false},
		{"03/04/2024", "dmy", "2024-04-03", true},
		{"03/04/2024 3:04 PM", "mdy", "2024-03-04", true},
		{"13/04/2024", "mdy", "", false},
		{"2024-05-01T10:00:00.000+0000", "", "2024-05-01", true},
		{"12/Mar/24 2:15 PM", "", "2024-03-12", true},
		{"1900-01-01", "", "", false},
		{"", "", "", false},
		{strings.Repeat("1", 200), "dmy", "", false},
	} {
		got, ok := Timestamp(c.in, c.order)
		if ok != c.ok || (ok && got.Format("2006-01-02") != c.want) {
			t.Errorf("%q %q: %v %v", c.in, c.order, got, ok)
		}
	}
	if !ValidDateOrder("") || !ValidDateOrder("dmy") || ValidDateOrder("ymd") {
		t.Fatal("ValidDateOrder")
	}
	if d, ok := DueDateOrder("03/04/2024", "dmy"); !ok || d != "2024-04-03" {
		t.Fatal(d)
	}
}

func TestParseCommentsAndDatesCSV(t *testing.T) {
	in := "Key,Summary,Created,Comment,Comment\nA-1,T,2024-01-02,\"12/Mar/24 2:15 PM;acc1;hello; world\",=1+1\n"
	r, err := ParseCSV(strings.NewReader(in), Options{Preset: PresetJira})
	if err != nil || len(r.Rows) != 1 {
		t.Fatal(err)
	}
	row := r.Rows[0]
	if row.Created != "2024-01-02" || len(row.Comments) != 2 {
		t.Fatalf("%+v", row)
	}
	if c := row.Comments[0]; c.Author != "acc1" || c.Body != "hello; world" || c.Created == "" {
		t.Fatalf("%+v", c)
	}
	if c := row.Comments[1]; c.Body != "=1+1" || c.Author != "" {
		t.Fatalf("%+v", c)
	}
	// More than MaxComments: counted.
	var b strings.Builder
	b.WriteString("Summary")
	for i := 0; i < MaxComments+3; i++ {
		b.WriteString(",Comment")
	}
	b.WriteString("\nS")
	for i := 0; i < MaxComments+3; i++ {
		b.WriteString(",c")
	}
	b.WriteString("\n")
	r, err = ParseCSV(strings.NewReader(b.String()), Options{})
	if err != nil || len(r.Rows[0].Comments) != MaxComments || r.Rows[0].CommentsCut != 3 {
		t.Fatalf("%v %+v", err, r.Rows)
	}
}

func TestParseJiraJSONCustomFields(t *testing.T) {
	in := `[{"key":"K-1","fields":{"summary":"S","customfield_1":8.5,"customfield_2":{"key":"K-0"},"customfield_3":[1]}}]`
	r, err := ParseJiraJSON(strings.NewReader(in), JSONOptions{EstimateField: "customfield_1", EpicField: "customfield_2"})
	if err != nil || r.Rows[0].Estimate != "8.5" || r.Rows[0].Parent != "K-0" {
		t.Fatalf("%v %+v", err, r.Rows)
	}
	r, _ = ParseJiraJSON(strings.NewReader(in), JSONOptions{EstimateField: "customfield_3", EpicField: "customfield_9"})
	if r.Rows[0].Estimate != "" || r.Rows[0].Parent != "" {
		t.Fatalf("%+v", r.Rows[0])
	}
	if !ValidCustomField("customfield_10016") || ValidCustomField("customfield_") || ValidCustomField("x") {
		t.Fatal("ValidCustomField")
	}
}

func TestJiraCommentsDecodeCapped(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"comments":[`)
	for i := 0; i < 100000; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"body":"c"}`)
	}
	b.WriteString(`]}`)
	var jc jiraComments
	if err := jc.UnmarshalJSON([]byte(b.String())); err != nil {
		t.Fatal(err)
	}
	if len(jc.Kept) != MaxComments || jc.Dropped != 100000-MaxComments || cap(jc.Kept) > 2*MaxComments {
		t.Fatalf("kept %d cap %d dropped %d", len(jc.Kept), cap(jc.Kept), jc.Dropped)
	}
	r, err := ParseJiraJSON(strings.NewReader(`[{"key":"A-1","fields":{"summary":"S","comment":`+b.String()+`}}]`), JSONOptions{})
	if err != nil || len(r.Rows[0].Comments) != MaxComments || r.Rows[0].CommentsCut != 100000-MaxComments {
		t.Fatalf("%v", err)
	}
}

func TestCommentCellEdgeCases(t *testing.T) {
	// A date first, then the author, then the text: an ISO date counts as a date.
	c := parseCommentCell("2024-01-05;fixed;done")
	if c.Created != "2024-01-05" || c.Author != "fixed" || c.Body != "done" {
		t.Fatalf("%+v", c)
	}
	// Not a date: the whole cell is the text.
	if c := parseCommentCell("fixed;in;v2"); c.Author != "" || c.Body != "fixed;in;v2" {
		t.Fatalf("%+v", c)
	}
	// A count column is not a comment.
	in := "Summary,Comments,Comment\nS,3,real\n"
	r, err := ParseCSV(strings.NewReader(in), Options{})
	if err != nil || len(r.Rows[0].Comments) != 1 || r.Rows[0].Comments[0].Body != "real" {
		t.Fatalf("%v %+v", err, r.Rows)
	}
	// Exactly 64 KiB is read, one byte more is a row error.
	ok := strings.Repeat("a", MaxCellBytes)
	r, err = ParseCSV(strings.NewReader("Summary,Comment\nS,"+ok+"\nT,"+ok+"b\n"), Options{})
	if err != nil || len(r.Rows) != 1 || len(r.Errors) != 1 || len(r.Rows[0].Comments[0].Body) != MaxCellBytes {
		t.Fatalf("%v %+v %+v", err, r.Rows, r.Errors)
	}
}

func TestJiraFieldsShapeAndCase(t *testing.T) {
	for _, bad := range []string{
		`[{"key":"A","fields":[]}]`, `[{"key":"A","fields":"x"}]`, `[{"key":"A","fields":{"comment":[]}}]`,
		`[{"key":"A","fields":{"comment":{"comments":{}}}}]`,
	} {
		if _, err := ParseJiraJSON(strings.NewReader(bad), JSONOptions{}); err == nil || !IsFormat(err) {
			t.Errorf("%s: want a format error, got %v", bad, err)
		}
	}
	for _, ok := range []string{`[{"key":"A","fields":null}]`, `[{"key":"A","fields":{"comment":null}}]`, `[{"key":"A","fields":{"comment":{"comments":null}}}]`} {
		if _, err := ParseJiraJSON(strings.NewReader(ok), JSONOptions{}); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	in := `[{"key":"A","fields":{"SUMMARY":"Upper","DueDate":"2024-01-02","CustomField_5":7,"Comment":{"Comments":[{"body":"x"}]}}}]`
	r, err := ParseJiraJSON(strings.NewReader(in), JSONOptions{EstimateField: "customfield_5"})
	if err != nil || r.Rows[0].Title != "Upper" || r.Rows[0].DueDate != "2024-01-02" || r.Rows[0].Estimate != "7" || len(r.Rows[0].Comments) != 1 {
		t.Fatalf("%v %+v", err, r.Rows)
	}
}

func TestNumericCommentRuleOnlyForBareCSVCells(t *testing.T) {
	r, err := ParseCSV(strings.NewReader("Summary,Comments,Comment\nS,3,\"2024-01-05;bob;100\"\n"), Options{})
	if err != nil || len(r.Rows[0].Comments) != 1 || r.Rows[0].Comments[0].Body != "100" || r.Rows[0].Comments[0].Author != "bob" {
		t.Fatalf("%v %+v", err, r.Rows[0].Comments)
	}
	j, err := ParseJiraJSON(strings.NewReader(`[{"key":"A","fields":{"summary":"S","comment":{"comments":[{"body":"2"}]}}}]`), JSONOptions{})
	if err != nil || len(j.Rows[0].Comments) != 1 || j.Rows[0].Comments[0].Body != "2" {
		t.Fatalf("%v %+v", err, j.Rows)
	}
}
