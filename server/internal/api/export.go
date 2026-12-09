package api

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// Org data export (LAUN-324, decisions-T56-export.md): GET /export streams the
// issues, issue comments, projects and cycles the caller may see, as one JSON
// document or one zip of CSV files. A read: no event, no Idempotency-Key. Every
// row comes from tracker.OpenExport, which scopes by the caller's teams.

// exportCSVName is the zip entry of an entity.
func exportCSVName(entity string) string { return entity + ".csv" }

// Export limits (decisions-T56 #7): three exports at once on the server and one
// for each user. A fourth, or a second of the same user, is 429.
const (
	exportMaxConcurrent  = 3
	defaultExportTimeout = 60 * time.Second
)

// exportLimiter counts the running exports. The zero value is ready; max 0
// means exportMaxConcurrent.
type exportLimiter struct {
	mu    sync.Mutex
	max   int
	users map[uuid.UUID]bool
}

// acquire takes a slot for user. The release func frees it; it is safe to call twice.
func (l *exportLimiter) acquire(user uuid.UUID) (release func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	max := l.max
	if max == 0 {
		max = exportMaxConcurrent
	}
	if l.users[user] || len(l.users) >= max {
		return nil, false
	}
	if l.users == nil {
		l.users = map[uuid.UUID]bool{}
	}
	l.users[user] = true
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			delete(l.users, user)
			l.mu.Unlock()
		})
	}, true
}

// inUse is the number of running exports.
func (l *exportLimiter) inUse() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.users)
}

// exportWriter writes the stream with a rolling write deadline: each write
// must finish within timeout, so a client that stops reading is cut off, and
// no write starts after the export's context has ended.
type exportWriter struct {
	w       http.ResponseWriter
	rc      *http.ResponseController
	ctx     context.Context
	timeout time.Duration
	started bool
}

func (e *exportWriter) Write(b []byte) (int, error) {
	if err := e.ctx.Err(); err != nil {
		return 0, err
	}
	e.started = true
	_ = e.rc.SetWriteDeadline(time.Now().Add(e.timeout))
	return e.w.Write(b)
}

func (s *Server) exportOrg(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	q := r.URL.Query()
	for k := range q {
		if k != "format" && k != "team" {
			s.fail(w, r, httpx.Invalid("unknown query parameter %q", k))
			return
		}
	}
	format := q.Get("format")
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "csv" {
		s.fail(w, r, httpx.Invalid("format must be json or csv"))
		return
	}
	// The slot is released on every way out, a panic (the abort below) included.
	release, ok := s.exports.acquire(p.UserID)
	if !ok {
		w.Header().Set("Retry-After", "30")
		s.fail(w, r, httpx.Errorf(http.StatusTooManyRequests, httpx.CodeRateLimited, "too many exports are running; try again later"))
		return
	}
	defer release()
	ex, err := s.svc.OpenExport(r.Context(), o, q.Get("team"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer ex.Close()
	// The server's write deadline is replaced by a rolling one (exportWriter).
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})

	now := timeNow().UTC()
	ext, ctype := ".json", "application/json"
	if format == "csv" {
		ext, ctype = ".zip", "application/zip"
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", `attachment; filename="launchpad-export-`+o.Slug+"-"+now.Format("20060102")+ext+`"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	timeout := s.ExportWriteTimeout
	if timeout <= 0 {
		timeout = defaultExportTimeout
	}
	ew := &exportWriter{w: w, rc: http.NewResponseController(w), ctx: ex.Context(), timeout: timeout}
	bw := bufio.NewWriterSize(ew, 64<<10)
	if s.exportBeforeStream != nil {
		err = s.exportBeforeStream()
	}
	if err == nil {
		if format == "csv" {
			err = writeExportCSV(bw, ex, now)
		} else {
			err = writeExportJSON(bw, ex, o.Slug, now)
		}
	}
	if err == nil {
		err = bw.Flush()
	}
	if err != nil {
		if !ew.started {
			// Nothing is out (the buffer holds the first 64 KiB): a clean 500.
			h.Del("Content-Disposition")
			s.fail(w, r, err)
			return
		}
		// Bytes are out: the status cannot change. Cut the connection so the
		// client sees a failed download, never a clean short file.
		s.log.ErrorContext(r.Context(), "export failed while streaming", "err", err)
		panic(http.ErrAbortHandler)
	}
}

// exportCell is one value as text, for a CSV cell.
func exportCell(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return csvSafe(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case time.Time:
		return x.Format(time.RFC3339Nano)
	case []string:
		return csvSafe(strings.Join(x, "; "))
	}
	return ""
}

// csvSafe stops a spreadsheet from running a cell as a formula (CSV injection):
// a text whose first character is a tab or CR, or whose first non-space
// character is = + - @ or | (a DDE command), gets a leading apostrophe.
func csvSafe(s string) string {
	if s == "" {
		return s
	}
	if s[0] == '\t' || s[0] == '\r' {
		return "'" + s
	}
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		if strings.ContainsRune("=+-@|", r) {
			return "'" + s
		}
		break
	}
	return s
}

func writeExportCSV(w io.Writer, ex *tracker.Export, now time.Time) error {
	zw := zip.NewWriter(w)
	for _, name := range tracker.ExportEntities {
		f, err := zw.CreateHeader(&zip.FileHeader{Name: exportCSVName(name), Method: zip.Deflate, Modified: now})
		if err != nil {
			return err
		}
		cw := csv.NewWriter(f)
		if err := cw.Write(ex.Columns(name)); err != nil {
			return err
		}
		cells := make([]string, len(ex.Columns(name)))
		if err := ex.Stream(name, func(row []any) error {
			for i, v := range row {
				cells[i] = exportCell(v)
			}
			return cw.Write(cells)
		}); err != nil {
			return err
		}
		cw.Flush()
		if err := cw.Error(); err != nil {
			return err
		}
	}
	return zw.Close()
}

// jsonValue is one value as JSON.
func jsonValue(v any) ([]byte, error) {
	if t, ok := v.(interface{ Format(string) string }); ok {
		return json.Marshal(t.Format(time.RFC3339Nano))
	}
	return json.Marshal(v)
}

func writeExportJSON(w io.Writer, ex *tracker.Export, org string, now time.Time) error {
	head, _ := json.Marshal(map[string]string{"org": org, "exportedAt": now.Format(time.RFC3339)})
	// The head object without its closing brace, then one array per entity.
	if _, err := w.Write(head[:len(head)-1]); err != nil {
		return err
	}
	for _, name := range tracker.ExportEntities {
		key, _ := json.Marshal(name)
		if _, err := io.WriteString(w, ","+string(key)+":["); err != nil {
			return err
		}
		cols := ex.Columns(name)
		first := true
		if err := ex.Stream(name, func(row []any) error {
			var b strings.Builder
			if !first {
				b.WriteByte(',')
			}
			first = false
			b.WriteString("\n{")
			for i, v := range row {
				if i > 0 {
					b.WriteByte(',')
				}
				k, _ := json.Marshal(cols[i])
				val, err := jsonValue(v)
				if err != nil {
					return err
				}
				b.Write(k)
				b.WriteByte(':')
				b.Write(val)
			}
			b.WriteByte('}')
			_, err := io.WriteString(w, b.String())
			return err
		}); err != nil {
			return err
		}
		if _, err := io.WriteString(w, "]"); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "}\n")
	return err
}
