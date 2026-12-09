package api

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// Customers and customer requests (LAUN-287, decisions-T110-customers.md). Thin handlers.

func (s *Server) listCustomers(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	q := r.URL.Query()
	limit, err := queryLimit(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	page, err := s.svc.ListCustomers(r.Context(), o, p, tracker.CustomerFilter{Query: q.Get("q"), Status: q.Get("status"),
		Tier: q.Get("tier"), Owner: q.Get("owner"), Limit: limit, Cursor: q.Get("cursor")})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

func (s *Server) createCustomer(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	var in tracker.CustomerInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	c, err := s.svc.CreateCustomer(r.Context(), o, p, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, c)
}

func (s *Server) getCustomer(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "customer")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	c, err := s.svc.GetCustomer(r.Context(), o, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

func (s *Server) updateCustomer(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "customer")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.UpdateCustomerInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	c, err := s.svc.UpdateCustomer(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

func (s *Server) deleteCustomer(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "customer")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteCustomer(r.Context(), o, p, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// mergeInput is the POST /customers/{customer}/merge body: the customer that is
// merged INTO the one in the path, and deleted.
type mergeInput struct {
	SourceID uuid.UUID `json:"sourceId"`
}

func (s *Server) mergeCustomers(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "customer")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in mergeInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.SourceID == uuid.Nil {
		s.fail(w, r, httpx.Invalid("sourceId is required"))
		return
	}
	c, err := s.svc.MergeCustomers(r.Context(), o, p, id, in.SourceID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

func (s *Server) listCustomerRequests(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "customer")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeRequests(w, r, tracker.CustomerRequestFilter{CustomerID: id})
}

func (s *Server) listIssueCustomerRequests(w http.ResponseWriter, r *http.Request) {
	s.writeRequests(w, r, tracker.CustomerRequestFilter{Issue: chi.URLParam(r, "issue")})
}

func (s *Server) listProjectCustomerRequests(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "project")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeRequests(w, r, tracker.CustomerRequestFilter{ProjectID: id})
}

// queryLimit reads ?limit= (absent is 0, the page maximum; the service range-checks it).
func queryLimit(r *http.Request) (int, error) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, httpx.Invalid("limit must be a number")
	}
	return n, nil
}

func (s *Server) writeRequests(w http.ResponseWriter, r *http.Request, f tracker.CustomerRequestFilter) {
	o, _ := ctxOrgPrincipal(r)
	limit, err := queryLimit(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f.Limit, f.Cursor = limit, r.URL.Query().Get("cursor")
	page, err := s.svc.ListCustomerRequests(r.Context(), o, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

func (s *Server) createCustomerRequest(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "customer")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.CustomerRequestInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	cr, err := s.svc.CreateCustomerRequest(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, cr)
}

func (s *Server) getCustomerRequest(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "request")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	cr, err := s.svc.GetCustomerRequest(r.Context(), o, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, cr)
}

func (s *Server) updateCustomerRequest(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "request")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in tracker.UpdateCustomerRequestInput
	if err := httpx.DecodeJSON(w, r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	cr, err := s.svc.UpdateCustomerRequest(r.Context(), o, p, id, in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, cr)
}

func (s *Server) deleteCustomerRequest(w http.ResponseWriter, r *http.Request) {
	o, p := ctxOrgPrincipal(r)
	id, err := pathUUID(r, "request")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.svc.DeleteCustomerRequest(r.Context(), o, p, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// csvCell neutralises a spreadsheet formula: a cell that starts with = + - @
// (or a tab or CR) gets a leading apostrophe, so a customer's text never runs
// when an admin opens the file.
func csvCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

// exportCustomerRequests streams every request as CSV (admin).
func (s *Server) exportCustomerRequests(w http.ResponseWriter, r *http.Request) {
	o, _ := ctxOrgPrincipal(r)
	items, truncated, err := s.svc.ExportCustomerRequests(r.Context(), o)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	if truncated {
		w.Header().Set("X-Export-Truncated", "true")
	}
	w.Header().Set("Content-Disposition", `attachment; filename="customer-requests.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"customer", "tier", "customer_revenue", "requested_at", "important", "requester_name", "requester_email",
		"source_url", "issue", "issue_state", "project", "request"})
	for _, it := range items {
		rev, issue, state, project, src := "", "", "", "", ""
		if v := it.CustomerRevenue(); v != nil {
			rev = strconv.FormatInt(*v, 10)
		}
		if it.Issue != nil {
			issue, state = it.Issue.Identifier, it.Issue.StateName
		}
		if it.Project != nil {
			project = it.Project.Name
		}
		if it.SourceURL != nil {
			src = *it.SourceURL
		}
		_ = cw.Write([]string{csvCell(it.CustomerName), csvCell(it.CustomerTier), rev, it.RequestedAt.UTC().Format("2006-01-02T15:04:05Z"),
			strconv.FormatBool(it.Important), csvCell(it.RequesterName), csvCell(it.RequesterEmail), csvCell(src), issue, csvCell(state),
			csvCell(project), csvCell(it.Body)})
	}
	if truncated {
		// A last row, so a person who opens the file sees the cap too.
		_ = cw.Write([]string{"TRUNCATED: only the newest rows are in this file", "", "", "", "", "", "", "", "", "", "", ""})
	}
	cw.Flush()
}
