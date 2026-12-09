package tracker

import (
	"context"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
)

// Customers and customer requests (LAUN-287, decisions-T110-customers.md). A
// customer is org-wide. A request is attached to at most one issue or project
// and is visible with it (T20): a request on a hidden team's issue is the 404
// of a missing one, and is left out of every list and count.

const (
	maxCustomerDomains  = 10
	maxCustomerNotes    = 10000
	maxRequestBody      = 10000
	maxCustomerRequests = 500   // one page of requests (customer page, issue or project block)
	maxCustomerList     = 1000  // one page of customers
	maxExportRequests   = 50000 // the CSV export of an install
	maxRevenue          = int64(1) << 50
	maxCustomerSize     = 100_000_000
)

var customerStatuses = map[string]bool{"prospect": true, "active": true, "churned": true}

// domainRe is a host name: labels of letters, digits and hyphens, two or more.
var domainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// Customer is the customer resource. RequestCount holds only the requests the
// caller can see.
type Customer struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	Domains      []string  `json:"domains"`
	Owner        *UserRef  `json:"owner"`
	Status       string    `json:"status"`
	Tier         string    `json:"tier"`
	Size         *int32    `json:"size"`
	Revenue      *int64    `json:"revenue"`
	Notes        string    `json:"notes"`
	RequestCount int       `json:"requestCount"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// CustomerProjectRef names the project a request is attached to.
type CustomerProjectRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// CustomerRequest is the customer request resource.
type CustomerRequest struct {
	ID             uuid.UUID           `json:"id"`
	CustomerID     uuid.UUID           `json:"customerId"`
	CustomerName   string              `json:"customerName"`
	CustomerTier   string              `json:"customerTier"`
	Body           string              `json:"body"`
	SourceURL      *string             `json:"sourceUrl"`
	RequesterName  string              `json:"requesterName"`
	RequesterEmail string              `json:"requesterEmail"`
	Important      bool                `json:"important"`
	RequestedAt    time.Time           `json:"requestedAt"`
	Issue          *IssueRef           `json:"issue"`
	Project        *CustomerProjectRef `json:"project"`
	CreatedBy      *UserRef            `json:"createdBy"`
	CreatedAt      time.Time           `json:"createdAt"`
	UpdatedAt      time.Time           `json:"updatedAt"`

	// revenue is the customer's revenue, for the export only.
	revenue *int64
}

// CustomerRevenue returns the customer's revenue (export).
func (r CustomerRequest) CustomerRevenue() *int64 { return r.revenue }

// --- validation -------------------------------------------------------------

func normalizeCustomerName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if n := utf8.RuneCountInString(v); n < 1 || n > 120 || strings.ContainsRune(v, 0) {
		return "", httpx.Invalid("name must be 1-120 characters")
	}
	return v, nil
}

func normalizeDomains(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, d := range in {
		d = strings.ToLower(strings.TrimSpace(d))
		if len(d) > 253 || !domainRe.MatchString(d) {
			return nil, httpx.Invalid("domains must be host names such as example.com")
		}
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	if len(out) > maxCustomerDomains {
		return nil, httpx.Invalid("at most %d domains", maxCustomerDomains)
	}
	return out, nil
}

func normalizeCustomerStatus(v string) (string, error) {
	if !customerStatuses[v] {
		return "", httpx.Invalid("status must be prospect, active or churned")
	}
	return v, nil
}

func normalizeTier(v string) (string, error) {
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > 40 || strings.ContainsRune(v, 0) {
		return "", httpx.Invalid("tier must be at most 40 characters")
	}
	return v, nil
}

func checkCustomerSize(v *int64) (*int32, error) {
	if v == nil {
		return nil, nil
	}
	if *v < 0 || *v > maxCustomerSize {
		return nil, httpx.Invalid("size must be 0 to %d", maxCustomerSize)
	}
	n := int32(*v)
	return &n, nil
}

func checkRevenue(v *int64) error {
	if v != nil && (*v < 0 || *v > maxRevenue) {
		return httpx.Invalid("revenue must be 0 to %d", maxRevenue)
	}
	return nil
}

func normalizeNotes(v string) (string, error) {
	if utf8.RuneCountInString(v) > maxCustomerNotes || strings.ContainsRune(v, 0) {
		return "", httpx.Invalid("notes must be at most %d characters", maxCustomerNotes)
	}
	return v, nil
}

func normalizeRequestBody(v string) (string, error) {
	v = strings.TrimSpace(v)
	if n := utf8.RuneCountInString(v); n < 1 || n > maxRequestBody || strings.ContainsRune(v, 0) {
		return "", httpx.Invalid("body must be 1-%d characters", maxRequestBody)
	}
	return v, nil
}

// normalizeSourceURL accepts an absolute http or https link. The server never
// fetches it (T110 #9).
func normalizeSourceURL(v string) (*string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil, nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(v) > 2048 || strings.ContainsRune(v, 0) {
		return nil, httpx.Invalid("sourceUrl must be an http or https link of at most 2048 characters")
	}
	// A link with user:pass@ would store a credential in a row the whole org reads (T110 #9).
	if u.User != nil {
		return nil, httpx.Invalid("sourceUrl must not hold a user name or password")
	}
	return &v, nil
}

func normalizeRequesterName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > 200 || strings.ContainsRune(v, 0) {
		return "", httpx.Invalid("requesterName must be at most 200 characters")
	}
	return v, nil
}

func normalizeRequesterEmail(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	a, err := mail.ParseAddress(v)
	if err != nil || a.Address != v || len(v) > 320 {
		return "", httpx.Invalid("requesterEmail must be an email address")
	}
	return v, nil
}

// --- customers ----------------------------------------------------------------

func customerFromRow(r dbq.ListCustomersRow) Customer {
	d := r.Domains
	if d == nil {
		d = []string{}
	}
	return Customer{ID: r.ID, Name: r.Name, Domains: d, Owner: userRef(r.OwnerID, r.OwnerUsername, r.OwnerName), Status: r.Status,
		Tier: r.Tier, Size: r.Size, Revenue: r.Revenue, Notes: r.Notes, RequestCount: int(r.RequestCount),
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

// CustomerFilter narrows ListCustomers. Empty fields do not filter. Limit 0 is
// the page maximum; Cursor is the opaque nextCursor of the last page.
type CustomerFilter struct {
	Query, Status, Tier, Owner string
	Limit                      int
	Cursor                     string
}

// pageArgs reads limit and cursor. The cursor is an offset the server made; a
// value that is not one is a 400. def is the page maximum.
func pageArgs(limit int, cursor string, def int) (lim, off int32, err error) {
	if limit < 0 || limit > def {
		return 0, 0, httpx.Invalid("limit must be 1 to %d", def)
	}
	if limit == 0 {
		limit = def
	}
	o := 0
	if cursor != "" {
		o, err = strconv.Atoi(cursor)
		if err != nil || o < 0 || o > 10_000_000 {
			return 0, 0, httpx.Invalid("invalid cursor")
		}
	}
	return int32(limit), int32(o), nil
}

// nextPage trims the extra row the query read and builds nextCursor.
func nextPage[T any](rows []T, lim, off int32) ([]T, *string) {
	if int32(len(rows)) <= lim {
		return rows, nil
	}
	c := strconv.Itoa(int(off + lim))
	return rows[:lim], &c
}

// likeEscape makes a user's text literal inside ILIKE (T110 #12).
var likeEscape = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ListCustomers lists the org's customers by name, with the count of the
// requests the caller can see.
func (s *Service) ListCustomers(ctx context.Context, org *auth.Org, p *auth.Principal, f CustomerFilter) (httpx.Page[Customer], error) {
	lim, off, err := pageArgs(f.Limit, f.Cursor, maxCustomerList)
	if err != nil {
		return httpx.Page[Customer]{}, err
	}
	var owner *uuid.UUID
	if f.Owner != "" {
		id, err := resolveAssignee(ctx, s.q, org.ID, p, f.Owner)
		if err != nil {
			return httpx.Page[Customer]{}, asInvalid(err, "owner %q is not a member of this org", f.Owner)
		}
		owner = &id
	}
	if f.Status != "" {
		if _, err := normalizeCustomerStatus(f.Status); err != nil {
			return httpx.Page[Customer]{}, err
		}
	}
	rows, err := s.listCustomers(ctx, s.q, org, uuid.Nil, f, owner, lim+1, off)
	if err != nil {
		return httpx.Page[Customer]{}, err
	}
	items, next := nextPage(rows, lim, off)
	return httpx.Page[Customer]{Items: items, NextCursor: next}, nil
}

func (s *Service) listCustomers(ctx context.Context, q *dbq.Queries, org *auth.Org, id uuid.UUID, f CustomerFilter, owner *uuid.UUID, limit, offset int32) ([]Customer, error) {
	all, ids := org.Access.Args()
	var query *string
	if t := strings.TrimSpace(f.Query); t != "" {
		t = likeEscape.Replace(t)
		query = &t
	}
	arg := dbq.ListCustomersParams{AllTeams: all, TeamIds: ids, OrgID: org.ID, Query: query,
		Status: strPtr(f.Status), Tier: strPtr(strings.TrimSpace(f.Tier)), OwnerID: owner, RowLimit: limit, RowOffset: offset}
	if id != uuid.Nil {
		arg.CustomerID = &id
	}
	rows, err := q.ListCustomers(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("list customers: %w", err)
	}
	out := make([]Customer, 0, len(rows))
	for _, r := range rows {
		out = append(out, customerFromRow(r))
	}
	return out, nil
}

// GetCustomer reads one customer (404 for another org's).
func (s *Service) GetCustomer(ctx context.Context, org *auth.Org, id uuid.UUID) (Customer, error) {
	return s.readCustomer(ctx, s.q, org, id)
}

func (s *Service) readCustomer(ctx context.Context, q *dbq.Queries, org *auth.Org, id uuid.UUID) (Customer, error) {
	list, err := s.listCustomers(ctx, q, org, id, CustomerFilter{}, nil, 1, 0)
	if err != nil {
		return Customer{}, err
	}
	if len(list) == 0 {
		return Customer{}, httpx.NotFound("customer")
	}
	return list[0], nil
}

// CustomerInput is the POST /customers body.
type CustomerInput struct {
	Name    string   `json:"name"`
	Domains []string `json:"domains"`
	Owner   string   `json:"owner"` // username or "me"
	Status  string   `json:"status"`
	Tier    string   `json:"tier"`
	Size    *int64   `json:"size"`
	Revenue *int64   `json:"revenue"`
	Notes   string   `json:"notes"`
}

// CreateCustomer adds a customer. Names are unique ignoring case (409).
func (s *Service) CreateCustomer(ctx context.Context, org *auth.Org, p *auth.Principal, in CustomerInput) (Customer, error) {
	name, err := normalizeCustomerName(in.Name)
	if err != nil {
		return Customer{}, err
	}
	domains, err := normalizeDomains(in.Domains)
	if err != nil {
		return Customer{}, err
	}
	status := in.Status
	if status == "" {
		status = "active"
	}
	if status, err = normalizeCustomerStatus(status); err != nil {
		return Customer{}, err
	}
	tier, err := normalizeTier(in.Tier)
	if err != nil {
		return Customer{}, err
	}
	size, err := checkCustomerSize(in.Size)
	if err != nil {
		return Customer{}, err
	}
	if err := checkRevenue(in.Revenue); err != nil {
		return Customer{}, err
	}
	notes, err := normalizeNotes(in.Notes)
	if err != nil {
		return Customer{}, err
	}
	var id uuid.UUID
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var owner *uuid.UUID
		if in.Owner != "" {
			o, err := resolveAssignee(ctx, q, org.ID, p, in.Owner)
			if err != nil {
				return err
			}
			owner = &o
		}
		c, err := q.InsertCustomer(ctx, dbq.InsertCustomerParams{OrgID: org.ID, Name: name, Domains: domains, OwnerID: owner,
			Status: status, Tier: tier, Size: size, Revenue: in.Revenue, Notes: notes})
		if err != nil {
			if database.IsPgCode(err, database.CodeUniqueViolation) {
				return conflict("a customer named %q already exists", name)
			}
			return fmt.Errorf("insert customer: %w", err)
		}
		id = c.ID
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.CustomerCreated, EntityType: "customer", EntityID: c.ID,
			ActorID: &p.UserID, Payload: map[string]any{"id": c.ID, "name": c.Name}}, events.ScopeOrg())
		return err
	})
	if err != nil {
		return Customer{}, err
	}
	return s.readCustomer(ctx, s.q, org, id)
}

// UpdateCustomerInput is the PATCH /customers/{id} body. Absent fields stay.
type UpdateCustomerInput struct {
	Name    httpx.Opt[string]   `json:"name"`
	Domains httpx.Opt[[]string] `json:"domains"`
	Owner   httpx.Opt[string]   `json:"owner"` // null clears
	Status  httpx.Opt[string]   `json:"status"`
	Tier    httpx.Opt[string]   `json:"tier"`
	Size    httpx.Opt[int64]    `json:"size"`    // null clears
	Revenue httpx.Opt[int64]    `json:"revenue"` // null clears
	Notes   httpx.Opt[string]   `json:"notes"`
}

// UpdateCustomer changes a customer under its row lock.
func (s *Service) UpdateCustomer(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID, in UpdateCustomerInput) (Customer, error) {
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.GetCustomerForUpdate(ctx, dbq.GetCustomerForUpdateParams{OrgID: org.ID, ID: id})
		if err != nil {
			return notFound(err, "customer")
		}
		next := dbq.UpdateCustomerParams{OrgID: org.ID, ID: id, Name: cur.Name, Domains: cur.Domains, OwnerID: cur.OwnerID,
			Status: cur.Status, Tier: cur.Tier, Size: cur.Size, Revenue: cur.Revenue, Notes: cur.Notes}
		var changes []string
		nonNull := func(set, null bool, field string) error {
			if set && null {
				return httpx.Invalid("%s cannot be null", field)
			}
			return nil
		}
		if in.Name.Set {
			if err := nonNull(true, in.Name.Null, "name"); err != nil {
				return err
			}
			if next.Name, err = normalizeCustomerName(in.Name.V); err != nil {
				return err
			}
			changes = append(changes, "name")
		}
		if in.Domains.Set {
			if err := nonNull(true, in.Domains.Null, "domains"); err != nil {
				return err
			}
			if next.Domains, err = normalizeDomains(in.Domains.V); err != nil {
				return err
			}
			changes = append(changes, "domains")
		}
		if in.Owner.Set {
			next.OwnerID = nil
			if !in.Owner.Null {
				o, err := resolveAssignee(ctx, q, org.ID, p, in.Owner.V)
				if err != nil {
					return err
				}
				next.OwnerID = &o
			}
			changes = append(changes, "owner")
		}
		if in.Status.Set {
			if err := nonNull(true, in.Status.Null, "status"); err != nil {
				return err
			}
			if next.Status, err = normalizeCustomerStatus(in.Status.V); err != nil {
				return err
			}
			changes = append(changes, "status")
		}
		if in.Tier.Set {
			if err := nonNull(true, in.Tier.Null, "tier"); err != nil {
				return err
			}
			if next.Tier, err = normalizeTier(in.Tier.V); err != nil {
				return err
			}
			changes = append(changes, "tier")
		}
		if in.Size.Set {
			next.Size = nil
			if !in.Size.Null {
				if next.Size, err = checkCustomerSize(&in.Size.V); err != nil {
					return err
				}
			}
			changes = append(changes, "size")
		}
		if in.Revenue.Set {
			next.Revenue = nil
			if !in.Revenue.Null {
				if err := checkRevenue(&in.Revenue.V); err != nil {
					return err
				}
				v := in.Revenue.V
				next.Revenue = &v
			}
			changes = append(changes, "revenue")
		}
		if in.Notes.Set {
			if err := nonNull(true, in.Notes.Null, "notes"); err != nil {
				return err
			}
			if next.Notes, err = normalizeNotes(in.Notes.V); err != nil {
				return err
			}
			changes = append(changes, "notes")
		}
		if len(changes) == 0 {
			return nil
		}
		c, err := q.UpdateCustomer(ctx, next)
		if err != nil {
			if database.IsPgCode(err, database.CodeUniqueViolation) {
				return conflict("a customer named %q already exists", next.Name)
			}
			return fmt.Errorf("update customer: %w", err)
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.CustomerUpdated, EntityType: "customer", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "name": c.Name, "changes": changes}}, events.ScopeOrg())
		return err
	})
	if err != nil {
		return Customer{}, err
	}
	return s.readCustomer(ctx, s.q, org, id)
}

// DeleteCustomer removes a customer and, with it, its requests (and the
// requester names and addresses they hold).
func (s *Service) DeleteCustomer(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.GetCustomerForUpdate(ctx, dbq.GetCustomerForUpdateParams{OrgID: org.ID, ID: id})
		if err != nil {
			return notFound(err, "customer")
		}
		gone, err := q.ListCustomerRequestRefs(ctx, dbq.ListCustomerRequestRefsParams{OrgID: org.ID, CustomerID: id})
		if err != nil {
			return fmt.Errorf("list deleted requests: %w", err)
		}
		if _, err := q.DeleteCustomer(ctx, dbq.DeleteCustomerParams{OrgID: org.ID, ID: id}); err != nil {
			return fmt.Errorf("delete customer: %w", err)
		}
		// The cascade removes the requests: one customer_request.deleted each, ids only.
		for _, g := range gone {
			scope, err := requestEventScope(ctx, q, org.ID, g.IssueID, g.ProjectID)
			if err != nil {
				return err
			}
			if _, err := events.Emit(ctx, q, org.ID, events.Event{Type: events.CustomerRequestDeleted, EntityType: "customer_request", EntityID: g.ID,
				ActorID: &p.UserID, Payload: map[string]any{"id": g.ID, "customerId": id, "issueId": g.IssueID, "projectId": g.ProjectID}}, scope); err != nil {
				return err
			}
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.CustomerDeleted, EntityType: "customer", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "name": cur.Name}}, events.ScopeOrg())
		return err
	})
}

// MergeCustomers moves every request of source to target, fills the target's
// empty fields from the source, joins the domains and deletes the source.
func (s *Service) MergeCustomers(ctx context.Context, org *auth.Org, p *auth.Principal, targetID, sourceID uuid.UUID) (Customer, error) {
	if targetID == sourceID {
		return Customer{}, httpx.Invalid("a customer cannot be merged into itself")
	}
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		locked, err := q.LockCustomers(ctx, dbq.LockCustomersParams{OrgID: org.ID, Ids: []uuid.UUID{targetID, sourceID}})
		if err != nil {
			return fmt.Errorf("lock customers: %w", err)
		}
		if len(locked) != 2 {
			// The path names the target (404); a source that is not there is a bad body (400).
			if _, err := q.GetCustomerForUpdate(ctx, dbq.GetCustomerForUpdateParams{OrgID: org.ID, ID: targetID}); err != nil {
				return notFound(err, "customer")
			}
			return httpx.Invalid("unknown sourceId")
		}
		tgt, err := q.GetCustomerForUpdate(ctx, dbq.GetCustomerForUpdateParams{OrgID: org.ID, ID: targetID})
		if err != nil {
			return notFound(err, "customer")
		}
		src, err := q.GetCustomerForUpdate(ctx, dbq.GetCustomerForUpdateParams{OrgID: org.ID, ID: sourceID})
		if err != nil {
			return notFound(err, "customer")
		}
		next := dbq.UpdateCustomerParams{OrgID: org.ID, ID: targetID, Name: tgt.Name, Domains: tgt.Domains, OwnerID: tgt.OwnerID,
			Status: tgt.Status, Tier: tgt.Tier, Size: tgt.Size, Revenue: tgt.Revenue, Notes: tgt.Notes}
		if domains, err := normalizeDomains(append(append([]string{}, tgt.Domains...), src.Domains...)); err != nil {
			return httpx.Invalid("the merged customer would have more than %d domains", maxCustomerDomains)
		} else {
			next.Domains = domains
		}
		if next.OwnerID == nil {
			next.OwnerID = src.OwnerID
		}
		if next.Tier == "" {
			next.Tier = src.Tier
		}
		if next.Size == nil {
			next.Size = src.Size
		}
		if next.Revenue == nil {
			next.Revenue = src.Revenue
		}
		if src.Notes != "" {
			joined := src.Notes
			if tgt.Notes != "" {
				joined = tgt.Notes + "\n\n" + src.Notes
			}
			// Never drop the source's notes before the source is deleted.
			if utf8.RuneCountInString(joined) > maxCustomerNotes {
				return httpx.Invalid("the merged notes would be longer than %d characters; shorten the notes of one customer first", maxCustomerNotes)
			}
			next.Notes = joined
		}
		// The requests move before the delete, so the cascade cannot take them.
		moved, err := q.ListCustomerRequestRefs(ctx, dbq.ListCustomerRequestRefsParams{OrgID: org.ID, CustomerID: sourceID})
		if err != nil {
			return fmt.Errorf("list moved requests: %w", err)
		}
		if _, err := q.MoveCustomerRequests(ctx, dbq.MoveCustomerRequestsParams{OrgID: org.ID, TargetID: targetID, SourceID: sourceID}); err != nil {
			return fmt.Errorf("move customer requests: %w", err)
		}
		if _, err := q.DeleteCustomer(ctx, dbq.DeleteCustomerParams{OrgID: org.ID, ID: sourceID}); err != nil {
			return fmt.Errorf("delete merged customer: %w", err)
		}
		if _, err := q.UpdateCustomer(ctx, next); err != nil {
			return fmt.Errorf("update merged customer: %w", err)
		}
		// One customer_request.updated per re-pointed request, ids only, scoped like the request.
		for _, m := range moved {
			scope, err := requestEventScope(ctx, q, org.ID, m.IssueID, m.ProjectID)
			if err != nil {
				return err
			}
			if _, err := events.Emit(ctx, q, org.ID, events.Event{Type: events.CustomerRequestUpdated, EntityType: "customer_request", EntityID: m.ID,
				ActorID: &p.UserID, Payload: map[string]any{"id": m.ID, "customerId": targetID, "issueId": m.IssueID, "projectId": m.ProjectID,
					"changes": []string{"customer"}, "mergedFrom": sourceID}}, scope); err != nil {
				return err
			}
		}
		if _, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.CustomerDeleted, EntityType: "customer", EntityID: sourceID,
			ActorID: &p.UserID, Payload: map[string]any{"id": sourceID, "name": src.Name, "mergedInto": targetID}}, events.ScopeOrg()); err != nil {
			return err
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.CustomerUpdated, EntityType: "customer", EntityID: targetID,
			ActorID: &p.UserID, Payload: map[string]any{"id": targetID, "name": next.Name, "changes": []string{"merged"}, "mergedFrom": sourceID}},
			events.ScopeOrg())
		return err
	})
	if err != nil {
		return Customer{}, err
	}
	return s.readCustomer(ctx, s.q, org, targetID)
}

// --- requests -----------------------------------------------------------------

func requestFromRow(r dbq.ListCustomerRequestsRow) CustomerRequest {
	out := CustomerRequest{ID: r.ID, CustomerID: r.CustomerID, CustomerName: r.CustomerName, CustomerTier: r.CustomerTier,
		Body: r.Body, SourceURL: r.SourceUrl, RequesterName: r.RequesterName, RequesterEmail: r.RequesterEmail,
		Important: r.Important, RequestedAt: r.RequestedAt, CreatedBy: userRef(r.CreatedByID, r.CreatedByUsername, r.CreatedByName),
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, revenue: r.CustomerRevenue}
	if r.IssueID != nil {
		out.Issue = &IssueRef{ID: *r.IssueID, Identifier: r.IssueIdentifier, Title: r.IssueTitle, StateName: r.StateName, StateType: r.StateType}
	}
	if r.ProjectID != nil {
		out.Project = &CustomerProjectRef{ID: *r.ProjectID, Name: r.ProjectName}
	}
	return out
}

// CustomerRequestFilter narrows ListCustomerRequests: one customer, one issue
// (a reference such as ORB-12) or one project (an id).
type CustomerRequestFilter struct {
	CustomerID uuid.UUID
	Issue      string
	ProjectID  uuid.UUID
	Limit      int    // 0 is the page maximum
	Cursor     string // the nextCursor of the last page
}

func (s *Service) queryRequests(ctx context.Context, q *dbq.Queries, org *auth.Org, requestID, customerID uuid.UUID, issueID, projectID *uuid.UUID, limit, offset int32) ([]CustomerRequest, error) {
	all, ids := org.Access.Args()
	arg := dbq.ListCustomerRequestsParams{OrgID: org.ID, IssueID: issueID, ProjectID: projectID, AllTeams: all, TeamIds: ids, RowLimit: limit, RowOffset: offset}
	if requestID != uuid.Nil {
		arg.RequestID = &requestID
	}
	if customerID != uuid.Nil {
		arg.CustomerID = &customerID
	}
	rows, err := q.ListCustomerRequests(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("list customer requests: %w", err)
	}
	out := make([]CustomerRequest, 0, len(rows))
	for _, r := range rows {
		out = append(out, requestFromRow(r))
	}
	return out, nil
}

// ListCustomerRequests lists the requests the caller can see, newest first.
// A hidden issue or project in the filter is the 404 of a missing one.
func (s *Service) ListCustomerRequests(ctx context.Context, org *auth.Org, f CustomerRequestFilter) (httpx.Page[CustomerRequest], error) {
	none := httpx.Page[CustomerRequest]{}
	lim, off, err := pageArgs(f.Limit, f.Cursor, maxCustomerRequests)
	if err != nil {
		return none, err
	}
	var issueID, projectID *uuid.UUID
	if f.CustomerID != uuid.Nil {
		if _, err := s.readCustomer(ctx, s.q, org, f.CustomerID); err != nil {
			return none, err
		}
	}
	if f.Issue != "" {
		id, err := resolveIssueID(ctx, s.q, org, f.Issue)
		if err != nil {
			return none, err
		}
		issueID = &id
	}
	if f.ProjectID != uuid.Nil {
		all, ids := org.Access.Args()
		if _, err := s.q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: f.ProjectID, AllTeams: all, TeamIds: ids}); err != nil {
			return none, notFound(err, "project")
		}
		projectID = &f.ProjectID
	}
	rows, err := s.queryRequests(ctx, s.q, org, uuid.Nil, f.CustomerID, issueID, projectID, lim+1, off)
	if err != nil {
		return none, err
	}
	items, next := nextPage(rows, lim, off)
	return httpx.Page[CustomerRequest]{Items: items, NextCursor: next}, nil
}

// ExportCustomerRequests returns the requests for the CSV export (admin route:
// an org admin sees every team), at most maxExportRequests. truncated is true
// when more rows exist.
func (s *Service) ExportCustomerRequests(ctx context.Context, org *auth.Org) (rows []CustomerRequest, truncated bool, err error) {
	rows, err = s.queryRequests(ctx, s.q, org, uuid.Nil, uuid.Nil, nil, nil, maxExportRequests+1, 0)
	if err != nil {
		return nil, false, err
	}
	if len(rows) > maxExportRequests {
		return rows[:maxExportRequests], true, nil
	}
	return rows, false, nil
}

// GetCustomerRequest reads one request the caller can see.
func (s *Service) GetCustomerRequest(ctx context.Context, org *auth.Org, id uuid.UUID) (CustomerRequest, error) {
	return s.readRequest(ctx, s.q, org, id)
}

func (s *Service) readRequest(ctx context.Context, q *dbq.Queries, org *auth.Org, id uuid.UUID) (CustomerRequest, error) {
	list, err := s.queryRequests(ctx, q, org, id, uuid.Nil, nil, nil, 1, 0)
	if err != nil {
		return CustomerRequest{}, err
	}
	if len(list) == 0 {
		return CustomerRequest{}, httpx.NotFound("customer request")
	}
	return list[0], nil
}

// requestTarget resolves the issue or project a request is attached to, with
// the caller's access (a hidden one is a 400 in a body, T20), and the event scope.
func (s *Service) requestTarget(ctx context.Context, q *dbq.Queries, org *auth.Org, issueRef, projectRef string) (issueID, projectID *uuid.UUID, err error) {
	if issueRef != "" && projectRef != "" {
		return nil, nil, httpx.Invalid("a request is attached to an issue or a project, not both")
	}
	if issueRef != "" {
		id, err := resolveIssueID(ctx, q, org, issueRef)
		if err != nil {
			return nil, nil, asInvalid(err, "unknown issue %q", issueRef)
		}
		return &id, nil, nil
	}
	if projectRef != "" {
		id, err := uuid.Parse(projectRef)
		if err != nil {
			return nil, nil, httpx.Invalid("project must be a project id")
		}
		all, ids := org.Access.Args()
		if _, err := q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids}); err != nil {
			return nil, nil, invalidRef(err, "unknown project %q", projectRef)
		}
		return nil, &id, nil
	}
	return nil, nil, nil
}

func sameID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func requestEventScope(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, issueID, projectID *uuid.UUID) (events.Scope, error) {
	switch {
	case issueID != nil:
		return issueEventScope(ctx, q, orgID, *issueID)
	case projectID != nil:
		return projectEventScope(ctx, q, orgID, *projectID)
	}
	return events.ScopeOrg(), nil
}

// CustomerRequestInput is the POST /customers/{id}/requests body.
type CustomerRequestInput struct {
	Body           string     `json:"body"`
	SourceURL      string     `json:"sourceUrl"`
	RequesterName  string     `json:"requesterName"`
	RequesterEmail string     `json:"requesterEmail"`
	Important      bool       `json:"important"`
	RequestedAt    *time.Time `json:"requestedAt"`
	Issue          string     `json:"issue"`   // reference such as ORB-12
	Project        string     `json:"project"` // project id
}

// CreateCustomerRequest records a request of a customer.
func (s *Service) CreateCustomerRequest(ctx context.Context, org *auth.Org, p *auth.Principal, customerID uuid.UUID, in CustomerRequestInput) (CustomerRequest, error) {
	body, err := normalizeRequestBody(in.Body)
	if err != nil {
		return CustomerRequest{}, err
	}
	src, err := normalizeSourceURL(in.SourceURL)
	if err != nil {
		return CustomerRequest{}, err
	}
	name, err := normalizeRequesterName(in.RequesterName)
	if err != nil {
		return CustomerRequest{}, err
	}
	email, err := normalizeRequesterEmail(in.RequesterEmail)
	if err != nil {
		return CustomerRequest{}, err
	}
	at := s.now()
	if in.RequestedAt != nil {
		at = in.RequestedAt.UTC()
		if at.After(s.now().Add(24 * time.Hour)) {
			return CustomerRequest{}, httpx.Invalid("requestedAt cannot be in the future")
		}
	}
	var id uuid.UUID
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.ShareLockCustomer(ctx, dbq.ShareLockCustomerParams{OrgID: org.ID, ID: customerID}); err != nil {
			return notFound(err, "customer")
		}
		issueID, projectID, err := s.requestTarget(ctx, q, org, in.Issue, in.Project)
		if err != nil {
			return err
		}
		cr, err := q.InsertCustomerRequest(ctx, dbq.InsertCustomerRequestParams{OrgID: org.ID, CustomerID: customerID, Body: body,
			SourceUrl: src, RequesterName: name, RequesterEmail: email, Important: in.Important, RequestedAt: at,
			IssueID: issueID, ProjectID: projectID, CreatedBy: &p.UserID})
		if err != nil {
			// The issue or project was deleted after it was read: a bad body, not a 500.
			if database.IsPgCode(err, database.CodeForeignKeyViolation) {
				return httpx.Invalid("the issue or project no longer exists")
			}
			return fmt.Errorf("insert customer request: %w", err)
		}
		id = cr.ID
		scope, err := requestEventScope(ctx, q, org.ID, issueID, projectID)
		if err != nil {
			return err
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.CustomerRequestCreated, EntityType: "customer_request", EntityID: cr.ID,
			ActorID: &p.UserID, Payload: map[string]any{"id": cr.ID, "customerId": customerID, "issueId": issueID, "projectId": projectID}}, scope)
		return err
	})
	if err != nil {
		return CustomerRequest{}, err
	}
	return s.readRequest(ctx, s.q, org, id)
}

// UpdateCustomerRequestInput is the PATCH /customer-requests/{id} body. Absent
// fields stay. issue or project moves the request (null detaches it).
type UpdateCustomerRequestInput struct {
	Body           httpx.Opt[string]    `json:"body"`
	SourceURL      httpx.Opt[string]    `json:"sourceUrl"`
	RequesterName  httpx.Opt[string]    `json:"requesterName"`
	RequesterEmail httpx.Opt[string]    `json:"requesterEmail"`
	Important      httpx.Opt[bool]      `json:"important"`
	RequestedAt    httpx.Opt[time.Time] `json:"requestedAt"`
	Issue          httpx.Opt[string]    `json:"issue"`
	Project        httpx.Opt[string]    `json:"project"`
}

// UpdateCustomerRequest edits or moves a request the caller can see.
func (s *Service) UpdateCustomerRequest(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID, in UpdateCustomerRequestInput) (CustomerRequest, error) {
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// Scope first: a request on a hidden issue or project is a 404.
		if _, err := s.readRequest(ctx, q, org, id); err != nil {
			return err
		}
		cur, err := q.GetCustomerRequestForUpdate(ctx, dbq.GetCustomerRequestForUpdateParams{OrgID: org.ID, ID: id})
		if err != nil {
			return notFound(err, "customer request")
		}
		next := dbq.UpdateCustomerRequestParams{OrgID: org.ID, ID: id, Body: cur.Body, SourceUrl: cur.SourceUrl,
			RequesterName: cur.RequesterName, RequesterEmail: cur.RequesterEmail, Important: cur.Important,
			RequestedAt: cur.RequestedAt, IssueID: cur.IssueID, ProjectID: cur.ProjectID}
		var changes []string
		reject := func(null bool, field string) error {
			if null {
				return httpx.Invalid("%s cannot be null", field)
			}
			return nil
		}
		if in.Body.Set {
			if err := reject(in.Body.Null, "body"); err != nil {
				return err
			}
			if next.Body, err = normalizeRequestBody(in.Body.V); err != nil {
				return err
			}
			changes = append(changes, "body")
		}
		if in.SourceURL.Set {
			next.SourceUrl = nil
			if !in.SourceURL.Null {
				if next.SourceUrl, err = normalizeSourceURL(in.SourceURL.V); err != nil {
					return err
				}
			}
			changes = append(changes, "sourceUrl")
		}
		if in.RequesterName.Set {
			if err := reject(in.RequesterName.Null, "requesterName"); err != nil {
				return err
			}
			if next.RequesterName, err = normalizeRequesterName(in.RequesterName.V); err != nil {
				return err
			}
			changes = append(changes, "requesterName")
		}
		if in.RequesterEmail.Set {
			if err := reject(in.RequesterEmail.Null, "requesterEmail"); err != nil {
				return err
			}
			if next.RequesterEmail, err = normalizeRequesterEmail(in.RequesterEmail.V); err != nil {
				return err
			}
			changes = append(changes, "requesterEmail")
		}
		if in.Important.Set {
			if err := reject(in.Important.Null, "important"); err != nil {
				return err
			}
			next.Important = in.Important.V
			changes = append(changes, "important")
		}
		if in.RequestedAt.Set {
			if err := reject(in.RequestedAt.Null, "requestedAt"); err != nil {
				return err
			}
			if in.RequestedAt.V.After(s.now().Add(24 * time.Hour)) {
				return httpx.Invalid("requestedAt cannot be in the future")
			}
			next.RequestedAt = in.RequestedAt.V.UTC()
			changes = append(changes, "requestedAt")
		}
		if in.Issue.Set || in.Project.Set {
			// An empty string is not "detach": null is (T110 #3).
			if (in.Issue.Set && !in.Issue.Null && strings.TrimSpace(in.Issue.V) == "") ||
				(in.Project.Set && !in.Project.Null && strings.TrimSpace(in.Project.V) == "") {
				return httpx.Invalid("issue and project must be a reference or null; null detaches")
			}
			// A new issue replaces the project and the other way round; null detaches.
			issueRef, projectRef := "", ""
			switch {
			case in.Issue.Set && !in.Issue.Null:
				issueRef = in.Issue.V
			case in.Project.Set && !in.Project.Null:
				projectRef = in.Project.V
			}
			if in.Issue.Set && !in.Issue.Null && in.Project.Set && !in.Project.Null {
				return httpx.Invalid("a request is attached to an issue or a project, not both")
			}
			var wantIssue, wantProject *uuid.UUID
			if issueRef != "" || projectRef != "" {
				if wantIssue, wantProject, err = s.requestTarget(ctx, q, org, issueRef, projectRef); err != nil {
					return err
				}
			} else if (in.Issue.Set && in.Issue.Null) || (in.Project.Set && in.Project.Null) {
				// Detach only what the null names; the other side stays when it was not named.
				wantIssue, wantProject = cur.IssueID, cur.ProjectID
				if in.Issue.Set && in.Issue.Null {
					wantIssue = nil
				}
				if in.Project.Set && in.Project.Null {
					wantProject = nil
				}
			}
			next.IssueID, next.ProjectID = wantIssue, wantProject
			// A detached request is visible to the whole org, so only an org admin
			// with the admin scope may widen who sees it (T110 #3).
			if (cur.IssueID != nil || cur.ProjectID != nil) && wantIssue == nil && wantProject == nil &&
				!(org.Role == "admin" && p.HasScope(auth.ScopeAdmin)) {
				return httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "only an org admin can detach a request from its issue or project")
			}
			changes = append(changes, "target")
		}
		if len(changes) == 0 {
			return nil
		}
		if _, err := q.UpdateCustomerRequest(ctx, next); err != nil {
			// The issue or project was deleted after it was read: a bad body, not a 500.
			if database.IsPgCode(err, database.CodeForeignKeyViolation) {
				return httpx.Invalid("the issue or project no longer exists")
			}
			return fmt.Errorf("update customer request: %w", err)
		}
		// A move is seen by the old scope too: one event for each (ids only).
		if !sameID(cur.IssueID, next.IssueID) || !sameID(cur.ProjectID, next.ProjectID) {
			old, err := requestEventScope(ctx, q, org.ID, cur.IssueID, cur.ProjectID)
			if err != nil {
				return err
			}
			if _, err := events.Emit(ctx, q, org.ID, events.Event{Type: events.CustomerRequestUpdated, EntityType: "customer_request", EntityID: id,
				ActorID: &p.UserID, Payload: map[string]any{"id": id, "customerId": cur.CustomerID, "issueId": cur.IssueID,
					"projectId": cur.ProjectID, "changes": []string{"target"}, "movedAway": true}}, old); err != nil {
				return err
			}
		}
		scope, err := requestEventScope(ctx, q, org.ID, next.IssueID, next.ProjectID)
		if err != nil {
			return err
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.CustomerRequestUpdated, EntityType: "customer_request", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "customerId": cur.CustomerID, "issueId": next.IssueID,
				"projectId": next.ProjectID, "changes": changes}}, scope)
		return err
	})
	if err != nil {
		return CustomerRequest{}, err
	}
	return s.readRequest(ctx, s.q, org, id)
}

// DeleteCustomerRequest removes a request the caller can see.
func (s *Service) DeleteCustomerRequest(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := s.readRequest(ctx, q, org, id); err != nil {
			return err
		}
		cur, err := q.GetCustomerRequestForUpdate(ctx, dbq.GetCustomerRequestForUpdateParams{OrgID: org.ID, ID: id})
		if err != nil {
			return notFound(err, "customer request")
		}
		if _, err := q.DeleteCustomerRequest(ctx, dbq.DeleteCustomerRequestParams{OrgID: org.ID, ID: id}); err != nil {
			return fmt.Errorf("delete customer request: %w", err)
		}
		scope, err := requestEventScope(ctx, q, org.ID, cur.IssueID, cur.ProjectID)
		if err != nil {
			return err
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.CustomerRequestDeleted, EntityType: "customer_request", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "customerId": cur.CustomerID, "issueId": cur.IssueID, "projectId": cur.ProjectID}}, scope)
		return err
	})
}
