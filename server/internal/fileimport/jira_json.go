package fileimport

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

var errShape = errors.New("unexpected shape")

type jiraPerson struct {
	Email string `json:"emailAddress"`
	Name  string `json:"displayName"`
}

type jiraComment struct {
	Author  *jiraPerson     `json:"author"`
	Body    json.RawMessage `json:"body"`
	Created string          `json:"created"`
}

// jiraComments keeps at most MaxComments comments of one issue and counts the
// rest (LAUN-385). The array is read element by element, so an issue with
// 100,000 comments never holds more than one extra at a time.
type jiraComments struct {
	Kept    []jiraComment
	Dropped int
}

func (jc *jiraComments) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return nil
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return errShape
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		if k, _ := kt.(string); !strings.EqualFold(k, "comments") {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return err
			}
			continue
		}
		if t, err := dec.Token(); err != nil || t != json.Delim('[') {
			if err == nil && t == nil {
				continue // "comments": null
			}
			return errShape
		}
		for dec.More() {
			if len(jc.Kept) >= MaxComments {
				var skip json.RawMessage
				if err := dec.Decode(&skip); err != nil {
					return err
				}
				jc.Dropped++
				continue
			}
			var c jiraComment
			if err := dec.Decode(&c); err != nil {
				return err
			}
			jc.Kept = append(jc.Kept, c)
		}
		if _, err := dec.Token(); err != nil {
			return err
		}
	}
	return nil
}

type jiraFields struct {
	Summary     string
	Description json.RawMessage
	Status      *struct {
		Name string `json:"name"`
	}
	Assignee *jiraPerson
	Labels   []string
	Priority *struct {
		Name string `json:"name"`
	}
	Parent *struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	DueDate   string
	IssueType *struct {
		Name string `json:"name"`
	}
	Created string
	Updated string
	Comment jiraComments
	custom  map[string]json.RawMessage // raw custom fields (LAUN-385), each at most 64 KiB
}

// UnmarshalJSON reads the fields in ONE pass (no second parse for the custom
// fields): known keys into their place, customfield_N raw, the rest skipped.
func (f *jiraFields) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return nil
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return errShape // the old struct decoder refused an array or a string here
	}
	targets := map[string]any{
		"summary": &f.Summary, "description": &f.Description, "status": &f.Status, "assignee": &f.Assignee,
		"labels": &f.Labels, "priority": &f.Priority, "parent": &f.Parent, "duedate": &f.DueDate,
		"issuetype": &f.IssueType, "created": &f.Created, "updated": &f.Updated, "comment": &f.Comment,
	}
	f.custom = map[string]json.RawMessage{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		k, _ := kt.(string)
		if t, ok := targets[strings.ToLower(k)]; ok { // case-insensitive, as struct tags were
			if err := dec.Decode(t); err != nil {
				return err
			}
			continue
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		if strings.HasPrefix(strings.ToLower(k), "customfield_") && len(raw) <= MaxCellBytes {
			f.custom[strings.ToLower(k)] = raw
		}
	}
	return nil
}

type jiraIssue struct {
	ID     string     `json:"id"`
	Key    string     `json:"key"`
	Fields jiraFields `json:"fields"`
}

// JSONOptions names the Jira custom fields of a site (LAUN-385): the ids differ
// per site, so the admin gives them. Each is empty (not read) or customfield_N.
type JSONOptions struct {
	EstimateField string
	EpicField     string
}

var customFieldRe = regexp.MustCompile(`^customfield_[0-9]{1,10}$`)

// ValidCustomField reports whether s is empty or a Jira custom field id.
func ValidCustomField(s string) bool { return s == "" || customFieldRe.MatchString(s) }

// ParseJiraJSON reads a Jira JSON export: the REST search answer
// ({"issues": [...]}) or a bare array of issues. Only the fields the importer
// maps are read; the rest is skipped. A description is Jira's text (API v2)
// or its document format (API v3, flattened to plain text).
func ParseJiraJSON(r io.Reader, jo JSONOptions) (*Result, error) {
	br := bufioPeek(r)
	if br.err != nil {
		return nil, br.err
	}
	dec := json.NewDecoder(br.r)
	tok, err := dec.Token()
	if err != nil {
		return nil, bad("the file is not valid JSON")
	}
	res := &Result{HasExtern: true, Used: []string{"key", "summary", "description", "status", "assignee", "labels", "priority", "parent", "duedate", "created", "updated", "comment"}}
	idx := 0
	readArray := func() error {
		if _, err := dec.Token(); err != nil { // the "["
			return bad("the file is not valid JSON")
		}
		for dec.More() {
			var is jiraIssue
			if err := dec.Decode(&is); err != nil {
				return bad("the JSON has an issue of an unexpected shape")
			}
			idx++
			if idx > MaxRows {
				return bad("too many rows (at most %d)", MaxRows)
			}
			res.Rows = append(res.Rows, jiraRow(idx, &is, jo))
		}
		_, err := dec.Token()
		if err != nil {
			return bad("the file is not valid JSON")
		}
		return nil
	}
	d, ok := tok.(json.Delim)
	if !ok {
		return nil, bad("the JSON must be an issue list")
	}
	if d == '[' {
		// The first token is consumed; Decode continues inside the array.
		for dec.More() {
			var is jiraIssue
			if err := dec.Decode(&is); err != nil {
				return nil, bad("the JSON has an issue of an unexpected shape")
			}
			idx++
			if idx > MaxRows {
				return nil, bad("too many rows (at most %d)", MaxRows)
			}
			res.Rows = append(res.Rows, jiraRow(idx, &is, jo))
		}
	} else {
		found := false
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, bad("the file is not valid JSON")
			}
			key, _ := kt.(string)
			if key == "issues" && !found {
				found = true
				if err := readArray(); err != nil {
					return nil, err
				}
				continue
			}
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, bad("the file is not valid JSON")
			}
		}
		if !found {
			return nil, bad("the JSON has no issues list")
		}
	}
	for i := range res.Rows {
		for _, s := range []string{res.Rows[i].Title, res.Rows[i].Description, res.Rows[i].ExternalID} {
			if !utf8.ValidString(s) {
				return nil, bad("the file is not valid UTF-8")
			}
		}
	}
	return res, nil
}

type peeked struct {
	r   io.Reader
	err error
}

// bufioPeek drops a UTF-8 BOM and refuses a NUL byte (it reads through a
// guard) and a UTF-16 BOM.
func bufioPeek(r io.Reader) peeked {
	head := make([]byte, 3)
	n, _ := io.ReadFull(r, head)
	head = head[:n]
	switch {
	case bytes.HasPrefix(head, []byte{0xEF, 0xBB, 0xBF}):
		head = head[3:]
	case bytes.HasPrefix(head, []byte{0xFF, 0xFE}), bytes.HasPrefix(head, []byte{0xFE, 0xFF}):
		return peeked{err: bad("the file is UTF-16: save it as UTF-8")}
	}
	return peeked{r: &nulGuard{r: io.MultiReader(bytes.NewReader(head), r)}}
}

func jiraRow(idx int, is *jiraIssue, jo JSONOptions) Row {
	row := Row{Line: idx, ExternalID: strings.TrimSpace(is.Key), Title: strings.TrimSpace(CleanText(is.Fields.Summary))}
	if v := strings.TrimSpace(is.ID); v != "" {
		row.AltIDs = []string{v}
	}
	row.Description = CleanText(adfOrText(is.Fields.Description))
	if s := is.Fields.Status; s != nil {
		row.State = strings.TrimSpace(s.Name)
	}
	if a := is.Fields.Assignee; a != nil {
		row.Assignee = strings.TrimSpace(a.Email)
		if row.Assignee == "" {
			row.Assignee = strings.TrimSpace(a.Name)
		}
	}
	for _, l := range is.Fields.Labels {
		if l = strings.TrimSpace(CleanText(l)); l != "" && len(row.Labels) < MaxLabels {
			row.Labels = append(row.Labels, l)
		}
	}
	if p := is.Fields.Priority; p != nil {
		row.Priority = strings.TrimSpace(p.Name)
	}
	if p := is.Fields.Parent; p != nil {
		row.Parent = strings.TrimSpace(p.Key)
		if row.Parent == "" {
			row.Parent = strings.TrimSpace(p.ID)
		}
	}
	row.DueDate = strings.TrimSpace(is.Fields.DueDate)
	if t := is.Fields.IssueType; t != nil {
		row.IssueType = t.Name
	}
	row.Created = strings.TrimSpace(is.Fields.Created)
	row.Updated = strings.TrimSpace(is.Fields.Updated)
	{
		row.CommentsCut += is.Fields.Comment.Dropped
		for _, jc := range is.Fields.Comment.Kept {
			cm := Comment{Created: strings.TrimSpace(jc.Created), Body: adfOrText(jc.Body)}
			if a := jc.Author; a != nil {
				cm.Author = strings.TrimSpace(a.Email)
				if cm.Author == "" {
					cm.Author = strings.TrimSpace(a.Name)
				}
			}
			addComment(&row, cm)
		}
	}
	if jo.EstimateField != "" {
		row.Estimate = scalarText(is.Fields.custom[jo.EstimateField], false)
	}
	if jo.EpicField != "" {
		row.epic = scalarText(is.Fields.custom[jo.EpicField], true)
		if row.Parent == "" {
			row.Parent = row.epic
		}
	}
	row.Sanitize()
	return row
}

// scalarText reads a custom field value as text: a number, a string, or (with
// key) an object with a key or id. Anything else is empty.
func scalarText(raw json.RawMessage, key bool) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	switch raw[0] {
	case '"':
		var s string
		_ = json.Unmarshal(raw, &s)
		return strings.TrimSpace(s)
	case '{':
		if !key {
			return ""
		}
		var o struct{ Key, ID string }
		if json.Unmarshal(raw, &o) != nil {
			return ""
		}
		if o.Key != "" {
			return strings.TrimSpace(o.Key)
		}
		return strings.TrimSpace(o.ID)
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

// adfOrText returns a JSON string as is, or the plain text of an Atlassian
// document (depth and size bounded).
func adfOrText(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
		return ""
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	var b strings.Builder
	adfWalk(&b, doc, 0)
	return strings.TrimSpace(b.String())
}

func adfWalk(b *strings.Builder, n map[string]any, depth int) {
	if depth > 40 || b.Len() > MaxCellBytes*4 {
		return
	}
	typ, _ := n["type"].(string)
	switch typ {
	case "text":
		t, _ := n["text"].(string)
		b.WriteString(t)
		return
	case "hardBreak":
		b.WriteString("\n")
		return
	case "mention":
		if a, ok := n["attrs"].(map[string]any); ok {
			t, _ := a["text"].(string)
			b.WriteString(t)
		}
		return
	case "listItem":
		b.WriteString("- ")
	}
	kids, _ := n["content"].([]any)
	for _, k := range kids {
		if m, ok := k.(map[string]any); ok {
			adfWalk(b, m, depth+1)
		}
	}
	switch typ {
	case "paragraph", "heading", "listItem", "codeBlock", "blockquote", "rule":
		if !strings.HasSuffix(b.String(), "\n") {
			b.WriteString("\n")
		}
	}
}
