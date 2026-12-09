package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"

	"devops/internal/fileimport"
	"devops/internal/httpx"
	"devops/internal/tracker"
)

// The file import (LAUN-320, docs/internal/decisions-T102-file-import.md): one
// multipart request, the part "options" (JSON) first and the part "file"
// second. The upload is untrusted: capped, streamed, UTF-8 only, no archive.
// Org admins only, never an agent. No event, no Idempotency-Key (a re-run is
// safe by the external id).

const (
	importFileMaxBytes    = 10 << 20
	importFileOptionBytes = 64 << 10
)

type importFileOptions struct {
	Team           string            `json:"team"`
	Source         string            `json:"source"`
	Mode           string            `json:"mode"`
	Preset         string            `json:"preset"`
	Columns        map[string]string `json:"columns"`
	StateMap       map[string]string `json:"stateMap"`
	UserMap        map[string]string `json:"userMap"`
	CreateLabels   bool              `json:"createLabels"`
	UpdateExisting bool              `json:"updateExisting"`
	// LAUN-385: how a numeric date (03/04/2025) is read; and the Jira custom
	// field ids of a JSON export (story points, epic link).
	DateFormat string `json:"dateFormat"`
	JiraFields struct {
		Estimate string `json:"estimate"`
		Epic     string `json:"epic"`
	} `json:"jiraFields"`
}

type importFileResponse struct {
	tracker.FileImportResult
	Format  string   `json:"format"`
	Source  string   `json:"source"`
	Used    []string `json:"columnsUsed"`
	Ignored []string `json:"columnsIgnored"`
}

func tooLarge() error {
	return httpx.Errorf(http.StatusRequestEntityTooLarge, httpx.CodePayloadTooLarge, "the upload is too large (at most 10 MiB)")
}

func isTooLarge(err error) bool {
	var mb *http.MaxBytesError
	return errors.As(err, &mb)
}

func (s *Server) importFile(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	// Nothing is decompressed: a compressed body or part is refused, so no
	// compression bomb is possible.
	if r.Header.Get("Content-Encoding") != "" {
		s.fail(w, r, httpx.Errorf(http.StatusUnsupportedMediaType, httpx.CodeBadRequest, "send the upload uncompressed"))
		return
	}
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		s.fail(w, r, httpx.Errorf(http.StatusUnsupportedMediaType, httpx.CodeBadRequest, "send multipart/form-data: the part options, then the part file"))
		return
	}
	body := http.MaxBytesReader(w, r.Body, importFileMaxBytes+importFileOptionBytes+(64<<10))
	mr := multipart.NewReader(body, params["boundary"])

	part, err := mr.NextPart()
	if err != nil || part.FormName() != "options" {
		s.failImportRead(w, r, err, "the first part must be named options")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(part, importFileOptionBytes+1))
	if err != nil || len(raw) > importFileOptionBytes {
		s.failImportRead(w, r, err, "the options part is too large")
		return
	}
	var opt importFileOptions
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&opt); err != nil {
		s.fail(w, r, httpx.Invalid("the options part is not valid JSON of the documented shape"))
		return
	}

	if !fileimport.ValidDateOrder(opt.DateFormat) {
		s.fail(w, r, httpx.Invalid("dateFormat must be auto, dmy or mdy"))
		return
	}
	if !fileimport.ValidCustomField(opt.JiraFields.Estimate) || !fileimport.ValidCustomField(opt.JiraFields.Epic) {
		s.fail(w, r, httpx.Invalid("jiraFields must be Jira custom field ids such as customfield_10016"))
		return
	}

	part, err = mr.NextPart()
	if err != nil || part.FormName() != "file" {
		s.failImportRead(w, r, err, "the second part must be named file")
		return
	}
	if part.Header.Get("Content-Encoding") != "" || part.Header.Get("Content-Transfer-Encoding") != "" {
		s.fail(w, r, httpx.Invalid("send the file part as plain text, with no content encoding"))
		return
	}
	preset := opt.Preset
	if preset == "" {
		preset = fileimport.PresetCSV
	}
	if opt.Source == "" {
		opt.Source = map[string]string{fileimport.PresetJira: "jira", fileimport.PresetJiraJSON: "jira"}[preset]
		if opt.Source == "" {
			opt.Source = "csv"
		}
	}
	file := io.LimitReader(part, importFileMaxBytes+1)
	lr := &capReader{r: file, max: importFileMaxBytes}
	var parsed *fileimport.Result
	switch preset {
	case fileimport.PresetCSV, fileimport.PresetJira:
		parsed, err = fileimport.ParseCSV(lr, fileimport.Options{Preset: preset, Columns: opt.Columns})
	case fileimport.PresetJiraJSON:
		parsed, err = fileimport.ParseJiraJSON(lr, fileimport.JSONOptions{EstimateField: opt.JiraFields.Estimate, EpicField: opt.JiraFields.Epic})
	default:
		s.fail(w, r, httpx.Invalid("preset must be csv, jira or jira_json"))
		return
	}
	if lr.over {
		err = tooLarge() // a cut-off file parses as malformed: the size answer wins
	}
	if err != nil {
		switch {
		case isTooLarge(err):
			err = tooLarge()
		case fileimport.IsFormat(err):
			err = httpx.Invalid("%s", err.Error())
		}
		s.fail(w, r, err)
		return
	}
	// Exactly two parts: a third, or a second file, is refused.
	if extra, err := mr.NextPart(); err == nil {
		_ = extra.Close()
		s.fail(w, r, httpx.Invalid("send only the parts options and file"))
		return
	} else if !errors.Is(err, io.EOF) {
		s.failImportRead(w, r, err, "the multipart body is malformed")
		return
	}
	res, err := s.svc.ImportFileIssues(r.Context(), o, p, tracker.FileImportInput{
		Team: opt.Team, Source: opt.Source, Mode: opt.Mode, Rows: parsed.Rows,
		StateMap: opt.StateMap, UserMap: opt.UserMap, CreateLabels: opt.CreateLabels, UpdateExisting: opt.UpdateExisting, DateFormat: opt.DateFormat, ParseErrors: parsed.Errors,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if parsed.Used == nil {
		parsed.Used = []string{}
	}
	if parsed.Ignored == nil {
		parsed.Ignored = []string{}
	}
	httpx.WriteJSON(w, http.StatusOK, importFileResponse{FileImportResult: res, Format: preset, Source: opt.Source, Used: parsed.Used, Ignored: parsed.Ignored})
}

func (s *Server) failImportRead(w http.ResponseWriter, r *http.Request, err error, msg string) {
	if err != nil && isTooLarge(err) {
		s.fail(w, r, tooLarge())
		return
	}
	s.fail(w, r, httpx.Invalid("%s", msg))
}

// capReader marks a file that reached the cap (LimitReader reads one byte
// past it; that byte is dropped from the parse and flags the overflow).
type capReader struct {
	r    io.Reader
	max  int64
	n    int64
	over bool
}

func (c *capReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.n > c.max {
		c.over = true
		return 0, io.EOF
	}
	return n, err
}
