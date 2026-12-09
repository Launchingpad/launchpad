package fileimport

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// Limits (decisions-T102 #6). The byte cap of the whole file belongs to the
// caller (http.MaxBytesReader).
const (
	MaxRows      = 5000
	MaxColumns   = 200
	MaxCellBytes = 64 << 10
	MaxLabels    = 50
	MaxComments  = 50 // comments kept per row; more are counted and dropped
)

// Presets and formats.
const (
	PresetCSV      = "csv"
	PresetJira     = "jira"
	PresetJiraJSON = "jira_json"
)

// Row is one issue of the file, as text. Nothing here is interpreted yet.
type Row struct {
	Line        int // 1-based line of the record (CSV) or index of the issue (JSON)
	ExternalID  string
	AltIDs      []string // other ids the file's parent column may use (Jira issue id)
	Title       string
	Description string
	State       string
	Assignee    string
	Labels      []string
	Priority    string
	Parent      string
	DueDate     string
	Estimate    string
	IssueType   string // Jira only: becomes a label when the importer is told so
	Created     string // LAUN-385: the issue's created time, as text; read with the date order
	Updated     string
	Comments    []Comment
	CommentsCut int    // comments over MaxComments that were dropped
	epic        string // Jira Epic Link: the parent when no Parent is given
}

// Comment is one comment of a row. Author is text only: no login is made.
// Created is the file's text for the time (empty when the file gave none).
type Comment struct {
	Author  string
	Created string
	Body    string
}

// RowError is a row the parser dropped. Reason is a fixed text.
type RowError struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

// Result is a parsed file.
type Result struct {
	Rows      []Row
	Errors    []RowError
	Used      []string // header names that were mapped to a field
	Ignored   []string // header names that were not (at most 50)
	HasExtern bool     // an external id column exists
}

// FormatError is a problem with the file as a whole. Its text is fixed and
// never quotes the file.
type FormatError struct{ Msg string }

func (e *FormatError) Error() string { return e.Msg }

func bad(format string, a ...any) error { return &FormatError{Msg: fmt.Sprintf(format, a...)} }

// IsFormat reports whether err is a FormatError.
func IsFormat(err error) bool { var fe *FormatError; return errors.As(err, &fe) }

// Options select the preset and override header names.
type Options struct {
	Preset  string            // csv (default) or jira
	Columns map[string]string // field name -> header name
}

// Fields are the field names a header can map to.
var Fields = []string{"externalId", "title", "description", "state", "assignee", "labels", "priority", "parent", "dueDate", "estimate", "createdAt", "updatedAt", "comment"}

func normHeader(h string) string {
	return strings.Join(strings.Fields(strings.ToLower(h)), " ")
}

var csvSynonyms = map[string]string{
	"id": "externalId", "key": "externalId", "external id": "externalId", "externalid": "externalId",
	"title": "title", "summary": "title", "name": "title",
	"description": "description", "body": "description",
	"state": "state", "status": "state",
	"assignee": "assignee", "assigned to": "assignee",
	"labels": "labels", "label": "labels", "tags": "labels",
	"priority": "priority",
	"parent":   "parent", "parent id": "parent", "parent key": "parent",
	"due date": "dueDate", "due": "dueDate", "duedate": "dueDate",
	"estimate": "estimate", "points": "estimate", "story points": "estimate",
	"created": "createdAt", "created at": "createdAt", "created date": "createdAt",
	"updated": "updatedAt", "updated at": "updatedAt", "modified": "updatedAt",
	"comment": "comment", "comments": "comment",
}

var jiraSynonyms = map[string]string{
	"issue key": "externalId", "issue id": "altId",
	"summary": "title", "description": "description", "status": "state",
	"assignee": "assignee", "assignee id": "", "labels": "labels", "priority": "priority",
	"parent": "parent", "parent id": "parent", "parent key": "parent",
	"due date":   "dueDate",
	"issue type": "issueType",
	"created":    "createdAt", "updated": "updatedAt", "comment": "comment",
	"epic link":                           "epic",
	"custom field (epic link)":            "epic",
	"custom field (story point estimate)": "estimate", "custom field (story points)": "estimate",
}

// detectDelimiter picks the delimiter of the header line.
func detectDelimiter(line []byte) rune {
	best, n := ',', 0
	for _, d := range []rune{',', ';', '\t'} {
		if c := bytes.Count(line, []byte(string(d))); c > n {
			best, n = d, c
		}
	}
	return best
}

// ParseCSV reads a CSV stream. The caller bounds the byte size.
func ParseCSV(r io.Reader, opt Options) (*Result, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	head, _ := br.Peek(4)
	switch {
	case bytes.HasPrefix(head, []byte{0xEF, 0xBB, 0xBF}):
		_, _ = br.Discard(3)
	case bytes.HasPrefix(head, []byte{0xFF, 0xFE}), bytes.HasPrefix(head, []byte{0xFE, 0xFF}):
		return nil, bad("the file is UTF-16: save it as UTF-8")
	}
	first, _ := br.Peek(8192)
	if i := bytes.IndexByte(first, '\n'); i >= 0 {
		first = first[:i]
	}
	comma := detectDelimiter(first)
	cr := csv.NewReader(&recGuard{r: br, comma: byte(comma)})
	cr.Comma = comma
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = false
	header, err := cr.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, bad("the file is empty")
		}
		return nil, readErr(err)
	}
	if len(header) > MaxColumns {
		return nil, bad("too many columns (at most %d)", MaxColumns)
	}
	for _, h := range header {
		if !utf8.ValidString(h) {
			return nil, bad("the file is not valid UTF-8: save it as UTF-8")
		}
	}

	field, alt, used, ignored, err := mapHeader(header, opt)
	if err != nil {
		return nil, err
	}
	res := &Result{Used: used, Ignored: ignored}
	for _, f := range field {
		if f == "externalId" {
			res.HasExtern = true
		}
	}
	titleCol := false
	for _, f := range field {
		if f == "title" {
			titleCol = true
		}
	}
	if !titleCol {
		return nil, bad("no title column: name it Title or Summary, or map it with columns.title")
	}

	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, readErr(err)
		}
		line, _ := cr.FieldPos(0)
		if blank(rec) {
			continue
		}
		if len(res.Rows) >= MaxRows {
			return nil, bad("too many rows (at most %d)", MaxRows)
		}
		row := Row{Line: line}
		okRow := true
		for i, v := range rec {
			if i >= len(header) {
				break
			}
			if !utf8.ValidString(v) {
				return nil, bad("the file is not valid UTF-8: save it as UTF-8")
			}
			if len(v) > MaxCellBytes {
				if field[i] != "" || alt[i] {
					res.Errors = append(res.Errors, RowError{Line: line, Reason: "a cell is too long"})
					okRow = false
					break
				}
				continue
			}
			v = CleanText(v)
			if alt[i] {
				if v = strings.TrimSpace(v); v != "" {
					row.AltIDs = append(row.AltIDs, v)
				}
				continue
			}
			assign(&row, field[i], v)
		}
		if okRow {
			if row.Parent == "" {
				row.Parent = row.epic
			}
			row.Sanitize()
			res.Rows = append(res.Rows, row)
		}
	}
	return res, nil
}

func blank(rec []string) bool {
	for _, v := range rec {
		if strings.TrimSpace(v) != "" {
			return false
		}
	}
	return true
}

func assign(row *Row, f, v string) {
	if f == "" {
		return
	}
	t := strings.TrimSpace(v)
	switch f {
	case "labels":
		for _, l := range splitLabels(t) {
			if len(row.Labels) < MaxLabels {
				row.Labels = append(row.Labels, l)
			}
		}
		return
	case "description":
		// A description keeps its inner spacing; only an empty one is skipped.
		if row.Description == "" {
			row.Description = v
		}
		return
	}
	if t == "" {
		return
	}
	set := func(p *string) {
		if *p == "" {
			*p = t
		}
	}
	switch f {
	case "externalId":
		set(&row.ExternalID)
	case "title":
		set(&row.Title)
	case "state":
		set(&row.State)
	case "assignee":
		set(&row.Assignee)
	case "priority":
		set(&row.Priority)
	case "parent":
		set(&row.Parent)
	case "dueDate":
		set(&row.DueDate)
	case "issueType":
		set(&row.IssueType)
	case "epic":
		set(&row.epic)
	case "estimate":
		set(&row.Estimate)
	case "createdAt":
		set(&row.Created)
	case "updatedAt":
		set(&row.Updated)
	case "comment":
		c := parseCommentCell(t)
		// A bare numeric CSV cell is a count column ("Comments: 3"), not a comment.
		// Only here: a dated cell ("2024-01-05;bob;100") and Jira JSON comments keep a numeric text.
		if c.Created == "" && c.Author == "" && strings.Trim(c.Body, "0123456789") == "" {
			return
		}
		addComment(row, c)
	}
}

func addComment(row *Row, c Comment) {
	if strings.TrimSpace(c.Body) == "" {
		return
	}
	if len(row.Comments) >= MaxComments {
		row.CommentsCut++
		return
	}
	row.Comments = append(row.Comments, c)
}

// parseCommentCell reads one comment cell. Jira's CSV writes
// "<date>;<author>;<text>"; the date must read in some date order, else the
// whole cell is the text. The cell is text only, never executed.
func parseCommentCell(t string) Comment {
	if parts := strings.SplitN(t, ";", 3); len(parts) == 3 && len(parts[0]) <= 40 {
		d := strings.TrimSpace(parts[0])
		_, a := Timestamp(d, DateDMY)
		_, b := Timestamp(d, DateMDY)
		if a || b {
			return Comment{Created: d, Author: strings.TrimSpace(parts[1]), Body: strings.TrimSpace(parts[2])}
		}
	}
	return Comment{Body: t}
}

// splitLabels splits one cell on commas (a Jira cell holds one label; a plain
// CSV may hold several).
func splitLabels(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// mapHeader gives, for each column, its field ("" for none) and whether it is
// an alternate id column.
func mapHeader(header []string, opt Options) (field []string, alt []bool, used, ignored []string, err error) {
	syn := csvSynonyms
	switch opt.Preset {
	case "", PresetCSV:
	case PresetJira:
		syn = jiraSynonyms
	default:
		return nil, nil, nil, nil, bad("unknown preset")
	}
	override := map[string]string{} // normalised header -> field
	for f, h := range opt.Columns {
		ok := false
		for _, known := range Fields {
			if f == known {
				ok = true
			}
		}
		if !ok {
			return nil, nil, nil, nil, bad("unknown field %q in columns", cleanShort(f))
		}
		found := false
		for _, hh := range header {
			if normHeader(hh) == normHeader(h) {
				found = true
			}
		}
		if !found {
			return nil, nil, nil, nil, bad("columns.%s names a header that is not in the file", f)
		}
		override[normHeader(h)] = f
	}
	field = make([]string, len(header))
	alt = make([]bool, len(header))
	for i, h := range header {
		n := normHeader(h)
		f, ok := override[n]
		if !ok {
			f, ok = syn[n]
			if !ok && opt.Preset == PresetJira && strings.Contains(n, "story point") {
				f, ok = "estimate", true
			}
		}
		switch {
		case ok && f == "altId":
			alt[i] = true
			used = append(used, h)
		case ok && f != "":
			field[i] = f
			used = append(used, h)
		default:
			if len(ignored) < 50 {
				ignored = append(ignored, h)
			}
		}
	}
	// An explicit mapping replaces the automatic one for that field.
	if len(override) > 0 {
		taken := map[string]bool{}
		for _, f := range override {
			taken[f] = true
		}
		for i, h := range header {
			if _, isOverride := override[normHeader(h)]; !isOverride && taken[field[i]] {
				field[i] = ""
			}
		}
	}
	return field, alt, used, ignored, nil
}

func cleanShort(s string) string {
	if len(s) > 30 {
		s = s[:30]
	}
	return strings.ToValidUTF8(s, "")
}

func readErr(err error) error {
	var pe *csv.ParseError
	if errors.As(err, &pe) {
		return bad("the CSV is malformed near line %d", pe.StartLine)
	}
	if errors.Is(err, errNUL) {
		return bad("the file contains a NUL byte")
	}
	if errors.Is(err, errTooWide) {
		return bad("a row has too many columns (at most %d)", MaxColumns)
	}
	return err // for example the caller's size limit
}

var errNUL = errors.New("nul byte")

var errTooWide = errors.New("too many fields in a record")

// nulGuard fails the read when a NUL byte passes through.
type nulGuard struct{ r io.Reader }

func (g *nulGuard) Read(p []byte) (int, error) {
	n, err := g.r.Read(p)
	if bytes.IndexByte(p[:n], 0) >= 0 {
		return n, errNUL
	}
	return n, err
}

// recGuard fails on a NUL byte, and on a record with more than MaxColumns
// delimiters outside quotes. encoding/csv allocates every field of a record
// before the caller can look at it, so a 10 MiB line of commas would cost
// gigabytes; this stops it after MaxColumns+1 fields of memory at most.
type recGuard struct {
	r     io.Reader
	comma byte
	inQ   bool
	n     int
}

func (g *recGuard) Read(p []byte) (int, error) {
	n, err := g.r.Read(p)
	for _, c := range p[:n] {
		switch {
		case c == 0:
			return 0, errNUL
		case c == '"':
			g.inQ = !g.inQ
		case g.inQ:
		case c == '\n':
			g.n = 0
		case c == g.comma:
			if g.n++; g.n > MaxColumns {
				return 0, errTooWide
			}
		}
	}
	return n, err
}

// CleanText normalises line ends and removes control characters other than
// newline and tab.
func CleanText(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r < 0x20 || r == 0x7f:
			return -1
		}
		return r
	}, s)
}

// Sanitize removes control characters from every text field and trims the
// ids. A NUL byte cannot reach the database (it would be a 500); this is the
// one place both parsers and the writer use.
func (r *Row) Sanitize() {
	c := func(s string) string { return strings.TrimSpace(CleanText(s)) }
	r.ExternalID = c(r.ExternalID)
	r.Title = c(r.Title)
	r.Description = CleanText(r.Description)
	r.State = c(r.State)
	r.Assignee = c(r.Assignee)
	r.Priority = c(r.Priority)
	r.Parent = c(r.Parent)
	r.DueDate = c(r.DueDate)
	r.Estimate = c(r.Estimate)
	r.IssueType = c(r.IssueType)
	r.Created = c(r.Created)
	r.Updated = c(r.Updated)
	cs := r.Comments[:0:0]
	for _, cm := range r.Comments {
		cm.Author, cm.Created, cm.Body = c(cm.Author), c(cm.Created), c(cm.Body)
		if cm.Body != "" {
			cs = append(cs, cm)
		}
	}
	r.Comments = cs
	r.epic = c(r.epic)
	alts := r.AltIDs[:0:0]
	for _, a := range r.AltIDs {
		if a = c(a); a != "" {
			alts = append(alts, a)
		}
	}
	r.AltIDs = alts
	labels := r.Labels[:0:0]
	for _, l := range r.Labels {
		if l = c(l); l != "" {
			labels = append(labels, l)
		}
	}
	r.Labels = labels
}
