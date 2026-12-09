package tracker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/httpx"
)

// The typed issue filter (LAUN-288, docs/internal/decisions-T81-advanced-filters.md).
// ParseIssueFilter checks the JSON and turns every value into its typed form;
// compileFilter turns the tree into ONE boolean SQL text. Every value is a bind
// parameter; the only text spliced in comes from the fixed tables below.

// Caps (T81 #9): no unbounded tree, no unbounded OR.
const (
	maxFilterBytes    = 16 << 10
	maxFilterDepth    = 4
	maxFilterNodes    = 50
	maxFilterChildren = 20
	maxFilterValues   = 50
	maxFilterValueLen = 200
	// maxFilterQueries caps the text rules: each is a scan of title and description (T81 #9).
	maxFilterQueries = 3
)

// FilterNode is one node of the filter tree: a group (and, or, not) or a rule.
type FilterNode struct {
	And   []FilterNode    `json:"and,omitempty"`
	Or    []FilterNode    `json:"or,omitempty"`
	Not   *FilterNode     `json:"not,omitempty"`
	Field string          `json:"field,omitempty"`
	Op    string          `json:"op,omitempty"`
	Value json.RawMessage `json:"value,omitempty"`

	// Set by validation.
	strs []string
	ints []int64
	flag bool
	t1   time.Time // before / after / lastDays start / range start
	t2   time.Time // range end (exclusive), or the upper bound of lastDays
}

type fieldSpec struct {
	ops  []string
	kind string // user, text, ref, int, label, date, bool, query
}

var inNin = []string{"in", "nin"}

var filterFields = map[string]fieldSpec{
	"assignee":         {inNin, "user"},
	"createdBy":        {inNin, "user"},
	"subscriber":       {inNin, "me"},
	"state":            {inNin, "text"},
	"stateType":        {inNin, "stateType"},
	"team":             {inNin, "text"},
	"product":          {inNin, "text"},
	"project":          {inNin, "text"},
	"milestone":        {inNin, "milestone"},
	"cycle":            {inNin, "cycle"},
	"parent":           {inNin, "text"},
	"priority":         {inNin, "priority"},
	"estimate":         {[]string{"in", "nin", "lt", "lte", "gt", "gte"}, "estimate"},
	"label":            {[]string{"any", "all", "none"}, "text"},
	"createdAt":        {dateOps, "date"},
	"updatedAt":        {dateOps, "date"},
	"completedAt":      {dateOps, "date"},
	"dueDate":          {dateOps, "date"},
	"addedToCycleAt":   {dateOps, "date"},
	"blocked":          {[]string{"is"}, "bool"},
	"blocking":         {[]string{"is"}, "bool"},
	"duplicate":        {[]string{"is"}, "bool"},
	"hasChangeRequest": {[]string{"is"}, "bool"},
	// LAUN-287 (decisions-T110 #8): the customers whose requests are attached to the issue.
	"customer":           {inNin, "text"},
	"customerTier":       {inNin, "text"},
	"customerRevenue":    {[]string{"lt", "lte", "gt", "gte"}, "revenue"},
	"hasCustomerRequest": {[]string{"is"}, "bool"},
	"hasLink":            {[]string{"is"}, "bool"},
	"hasFile":            {[]string{"is"}, "bool"},
	"query":              {[]string{"contains"}, "query"},
}

var dateOps = []string{"before", "after", "lastDays", "month", "quarter", "set", "unset"}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ParseIssueFilter parses and validates a filter. now fixes the relative date
// forms, so a page and its cursor agree.
func ParseIssueFilter(raw []byte, now time.Time) (*FilterNode, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) > maxFilterBytes {
		return nil, httpx.Invalid("filter is larger than %d bytes", maxFilterBytes)
	}
	var n FilterNode
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&n); err != nil {
		return nil, httpx.Invalid("filter must be a JSON object of and / or / not groups and field / op / value rules")
	}
	if dec.More() {
		return nil, httpx.Invalid("filter has data after the object")
	}
	st := &filterState{}
	if err := n.validate(1, st, now); err != nil {
		return nil, err
	}
	return &n, nil
}

// filterState counts what the caps limit.
type filterState struct{ nodes, queries int }

func (n *FilterNode) validate(depth int, count *filterState, now time.Time) error {
	if depth > maxFilterDepth {
		return httpx.Invalid("filter is nested deeper than %d groups", maxFilterDepth)
	}
	if count.nodes++; count.nodes > maxFilterNodes {
		return httpx.Invalid("filter has more than %d nodes", maxFilterNodes)
	}
	shapes := 0
	rule := n.Field != "" || n.Op != "" || n.Value != nil
	for _, b := range []bool{n.And != nil, n.Or != nil, n.Not != nil, rule} {
		if b {
			shapes++
		}
	}
	if shapes != 1 {
		return httpx.Invalid("a filter node is exactly one of and, or, not, or a field / op / value rule")
	}
	switch {
	case n.And != nil || n.Or != nil:
		kids, name := n.And, "and"
		if n.Or != nil {
			kids, name = n.Or, "or"
		}
		if len(kids) == 0 {
			return httpx.Invalid("%s group is empty", name)
		}
		if len(kids) > maxFilterChildren {
			return httpx.Invalid("%s group has more than %d members", name, maxFilterChildren)
		}
		for i := range kids {
			if err := kids[i].validate(depth+1, count, now); err != nil {
				return err
			}
		}
		return nil
	case n.Not != nil:
		return n.Not.validate(depth+1, count, now)
	}
	if n.Field == "query" {
		if count.queries++; count.queries > maxFilterQueries {
			return httpx.Invalid("filter has more than %d text rules", maxFilterQueries)
		}
	}
	return n.validateRule(now)
}

// values reads a rule value as a list of strings; numbers keep their text.
func (n *FilterNode) values() ([]string, error) {
	if len(n.Value) == 0 || string(n.Value) == "null" {
		return nil, fmt.Errorf("needs a value")
	}
	var items []json.RawMessage
	if n.Value[0] == '[' {
		if err := json.Unmarshal(n.Value, &items); err != nil {
			return nil, fmt.Errorf("value must be a list")
		}
	} else {
		items = []json.RawMessage{n.Value}
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("value is an empty list")
	}
	if len(items) > maxFilterValues {
		return nil, fmt.Errorf("value has more than %d items", maxFilterValues)
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		var s string
		switch {
		case len(it) > 0 && it[0] == '"':
			if err := json.Unmarshal(it, &s); err != nil {
				return nil, fmt.Errorf("value is not text")
			}
		default:
			var num json.Number
			if err := json.Unmarshal(it, &num); err != nil {
				return nil, fmt.Errorf("value must be text or a number")
			}
			s = num.String()
		}
		s = strings.TrimSpace(s)
		if s == "" || utf8.RuneCountInString(s) > maxFilterValueLen || strings.ContainsRune(s, 0) {
			return nil, fmt.Errorf("a value is empty, longer than %d characters or holds a NUL", maxFilterValueLen)
		}
		out = append(out, s)
	}
	return out, nil
}

func (n *FilterNode) validateRule(now time.Time) error {
	spec, ok := filterFields[n.Field]
	if !ok {
		return httpx.Invalid("unknown filter field %q", n.Field)
	}
	if !has(spec.ops, n.Op) {
		return httpx.Invalid("filter field %s does not take operator %q", n.Field, n.Op)
	}
	bad := func(format string, a ...any) error {
		return httpx.Invalid("filter %s: %s", n.Field, fmt.Sprintf(format, a...))
	}
	if spec.kind == "date" && (n.Op == "set" || n.Op == "unset") {
		if n.Value != nil && string(n.Value) != "null" {
			return bad("%s takes no value", n.Op)
		}
		return nil
	}
	if spec.kind == "bool" {
		if err := json.Unmarshal(n.Value, &n.flag); err != nil {
			return bad("value must be true or false")
		}
		return nil
	}
	vals, err := n.values()
	if err != nil {
		return bad("%v", err)
	}
	n.strs = vals
	switch spec.kind {
	case "user":
		for i := range vals {
			n.strs[i] = strings.ToLower(vals[i])
		}
	case "me":
		for _, v := range vals {
			if !strings.EqualFold(v, "me") {
				return bad("only \"me\" is allowed")
			}
		}
	case "stateType":
		for _, v := range vals {
			if !validStateTypes[v] {
				return bad("unknown state type %q", v)
			}
		}
	case "priority":
		for _, v := range vals {
			p, err := strconv.Atoi(v)
			if names := map[string]int{"none": 0, "urgent": 1, "high": 2, "medium": 3, "low": 4}; err != nil {
				var ok bool
				if p, ok = names[strings.ToLower(v)]; !ok {
					return bad("priority must be 0 to 4, or none, urgent, high, medium or low")
				}
			}
			if p < 0 || p > 4 {
				return bad("priority must be 0 to 4, or none, urgent, high, medium or low")
			}
			n.ints = append(n.ints, int64(p))
		}
	case "estimate":
		for _, v := range vals {
			if strings.EqualFold(v, "none") && (n.Op == "in" || n.Op == "nin") {
				continue
			}
			e, err := strconv.Atoi(v)
			if err != nil || e < 0 || e > 1000 {
				return bad("estimate must be 0 to 1000")
			}
			n.ints = append(n.ints, int64(e))
		}
		if (n.Op != "in" && n.Op != "nin") && len(vals) != 1 {
			return bad("%s takes one number", n.Op)
		}
	case "revenue":
		if len(vals) != 1 {
			return bad("%s takes one number", n.Op)
		}
		r, err := strconv.ParseInt(vals[0], 10, 64)
		if err != nil || r < 0 || r > maxRevenue {
			return bad("revenue must be a whole number from 0 to %d", maxRevenue)
		}
		n.ints = []int64{r}
	case "milestone":
		for _, v := range vals {
			if _, err := uuid.Parse(v); err != nil && !strings.EqualFold(v, "none") {
				return bad("a milestone is an id or none")
			}
		}
	case "cycle":
		for _, v := range vals {
			if _, err := uuid.Parse(v); err == nil || v == "active" || strings.EqualFold(v, "none") {
				continue
			}
			if c, err := strconv.Atoi(v); err != nil || c < 1 {
				return bad("a cycle is a number, active, an id or none")
			}
		}
	case "query":
		if len(vals) != 1 {
			return bad("contains takes one text")
		}
	case "date":
		if len(vals) != 1 {
			return bad("%s takes one value", n.Op)
		}
		return n.parseDate(vals[0], now)
	}
	return nil
}

func (n *FilterNode) parseDate(v string, now time.Time) error {
	bad := func(format string, a ...any) error {
		return httpx.Invalid("filter %s: %s", n.Field, fmt.Sprintf(format, a...))
	}
	switch n.Op {
	case "before", "after":
		t, err := ParseTimeFilter(v, now)
		if err != nil {
			return bad("%v", err)
		}
		n.t1 = t
	case "lastDays":
		d, err := strconv.Atoi(v)
		if err != nil || d < 1 || d > 3660 {
			return bad("lastDays must be 1 to 3660")
		}
		n.t1 = now.UTC().AddDate(0, 0, -d)
		n.t2 = now.UTC()
	case "month":
		t, err := time.Parse("2006-01", v)
		if err != nil {
			return bad("month must be YYYY-MM")
		}
		n.t1, n.t2 = t, t.AddDate(0, 1, 0)
	case "quarter":
		year, q, ok := strings.Cut(strings.ToUpper(v), "-Q")
		y, e1 := strconv.Atoi(year)
		qn, e2 := strconv.Atoi(q)
		if !ok || e1 != nil || e2 != nil || len(year) != 4 || qn < 1 || qn > 4 {
			return bad("quarter must be YYYY-Qn")
		}
		n.t1 = time.Date(y, time.Month(3*(qn-1)+1), 1, 0, 0, 0, 0, time.UTC)
		n.t2 = n.t1.AddDate(0, 3, 0)
	}
	return nil
}

// filterCompiler holds what a compile needs.
type filterCompiler struct {
	ctx context.Context
	s   *Service
	org *auth.Org
	p   *auth.Principal
	arg argFunc
}

// compileFilter returns the boolean SQL of the tree. It adds only bind
// parameters through arg.
func (s *Service) compileFilter(ctx context.Context, org *auth.Org, p *auth.Principal, n *FilterNode, arg argFunc) (string, error) {
	c := &filterCompiler{ctx: ctx, s: s, org: org, p: p, arg: arg}
	return c.node(n)
}

func (c *filterCompiler) node(n *FilterNode) (string, error) {
	switch {
	case n.And != nil:
		return c.group(n.And, " AND ")
	case n.Or != nil:
		return c.group(n.Or, " OR ")
	case n.Not != nil:
		sub, err := c.node(n.Not)
		if err != nil {
			return "", err
		}
		return "NOT COALESCE(" + sub + ", FALSE)", nil
	}
	return c.rule(n)
}

func (c *filterCompiler) group(kids []FilterNode, glue string) (string, error) {
	parts := make([]string, len(kids))
	for i := range kids {
		s, err := c.node(&kids[i])
		if err != nil {
			return "", err
		}
		parts[i] = s
	}
	return "(" + strings.Join(parts, glue) + ")", nil
}

// negate makes the rule's positive predicate its negation for nin, none and unset.
func negate(neg bool, pred string) string {
	if neg {
		return "(NOT COALESCE(" + pred + ", FALSE))"
	}
	return "(" + pred + ")"
}

func (c *filterCompiler) rule(n *FilterNode) (string, error) {
	neg := n.Op == "nin" || n.Op == "none" || n.Op == "unset"
	pred, err := c.predicate(n)
	if err != nil {
		return "", err
	}
	return negate(neg, pred), nil
}

// split sorts values into the ones that name a special case and the rest.
func split(vals []string, special string) (hasSpecial bool, rest []string) {
	for _, v := range vals {
		if strings.EqualFold(v, special) {
			hasSpecial = true
		} else {
			rest = append(rest, v)
		}
	}
	return
}

func lowerAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.ToLower(s)
	}
	return out
}

func orJoin(parts []string) string {
	if len(parts) == 0 {
		return "FALSE"
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

// The positive predicate of one rule.
func (c *filterCompiler) predicate(n *FilterNode) (string, error) {
	arg := c.arg
	switch n.Field {
	case "assignee", "createdBy":
		col, join := "i.assignee_id", "a.username"
		if n.Field == "createdBy" {
			col, join = "i.creator_id", "c.username"
		}
		var parts []string
		rest := n.strs
		var me, none bool
		if me, rest = split(rest, "me"); me {
			parts = append(parts, col+" = "+arg(c.p.UserID))
		}
		if none, rest = split(rest, "none"); none {
			parts = append(parts, col+" IS NULL")
		}
		if len(rest) > 0 {
			parts = append(parts, join+" = ANY("+arg(rest)+"::text[])")
		}
		return orJoin(parts), nil
	case "subscriber":
		return `/* scope: team */ EXISTS (SELECT 1 FROM issue_subscriptions sb WHERE sb.org_id = i.org_id AND sb.issue_id = i.id
			AND sb.user_id = ` + arg(c.p.UserID) + ` AND sb.state = 'subscribed')`, nil
	case "state":
		ids, names := []uuid.UUID{}, []string{}
		for _, st := range n.strs {
			if id, err := uuid.Parse(st); err == nil {
				ids = append(ids, id)
			} else {
				names = append(names, strings.ToLower(st))
			}
		}
		return fmt.Sprintf("(i.state_id = ANY(%s::uuid[]) OR lower(s.name) = ANY(%s::text[]))", arg(ids), arg(names)), nil
	case "stateType":
		return "s.type = ANY(" + arg(n.strs) + "::text[])", nil
	case "team":
		ids, keys := []uuid.UUID{}, []string{}
		for _, v := range n.strs {
			if id, err := uuid.Parse(v); err == nil {
				id, err = teamFilterID(c.ctx, c.s.q, c.org, id)
				if err != nil {
					return "", fmt.Errorf("resolve team filter: %w", err)
				}
				ids = append(ids, id)
			} else {
				keys = append(keys, strings.ToUpper(v))
			}
		}
		return fmt.Sprintf("(i.team_id = ANY(%s::uuid[]) OR t.key = ANY(%s::text[]))", arg(ids), arg(keys)), nil
	case "product":
		ids := []uuid.UUID{}
		for _, v := range n.strs {
			pr, err := resolveProduct(c.ctx, c.s.q, c.org, v)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
			case err != nil:
				return "", fmt.Errorf("resolve product filter: %w", err)
			default:
				ids = append(ids, pr.ID)
			}
		}
		return "/* scope: team */ i.team_id IN (SELECT pt.team_id FROM product_teams pt WHERE pt.org_id = i.org_id AND pt.product_id = ANY(" + arg(ids) + "::uuid[]))", nil
	case "label":
		names := lowerAll(n.strs)
		uniq := map[string]bool{}
		for _, nm := range names {
			uniq[nm] = true
		}
		// A team label of a hidden team never matches (T20 #8).
		sub := `/* scope: team */ (SELECT count(DISTINCT lower(l.name)) FROM issue_labels il
			JOIN labels l ON l.org_id = il.org_id AND l.id = il.label_id
			WHERE il.org_id = i.org_id AND il.issue_id = i.id AND lower(l.name) = ANY(` + arg(names) + `::text[])
			AND (l.team_id IS NULL OR ` + teamScope(c.org, "l.team_id", arg) + `))`
		if n.Op == "all" {
			return sub + " = " + arg(int32(len(uniq))), nil
		}
		return sub + " > 0", nil
	case "project":
		none, rest := split(n.strs, "none")
		var parts []string
		if none {
			// A project the caller cannot see counts as none (T20 #40), as the flat filter.
			parts = append(parts, `/* scope: project */ (i.project_id IS NULL OR NOT EXISTS (SELECT 1 FROM projects pn
				WHERE pn.org_id = i.org_id AND pn.id = i.project_id AND `+projectScope(c.org, "pn", arg)+`))`)
		}
		if len(rest) > 0 {
			ids, names := []uuid.UUID{}, []string{}
			for _, v := range rest {
				if id, err := uuid.Parse(v); err == nil {
					ids = append(ids, id)
				} else {
					names = append(names, strings.ToLower(v))
				}
			}
			parts = append(parts, `/* scope: project */ EXISTS (SELECT 1 FROM projects pr WHERE pr.org_id = i.org_id AND pr.id = i.project_id
				AND (pr.id = ANY(`+arg(ids)+`::uuid[]) OR lower(pr.name) = ANY(`+arg(names)+`::text[])) AND `+projectScope(c.org, "pr", arg)+`)`)
		}
		return orJoin(parts), nil
	case "milestone":
		none, rest := split(n.strs, "none")
		var parts []string
		if none {
			parts = append(parts, `/* scope: project */ (i.milestone_id IS NULL OR NOT EXISTS (SELECT 1 FROM milestones mn
				JOIN projects mnp ON mnp.org_id = mn.org_id AND mnp.id = mn.project_id
				WHERE mn.org_id = i.org_id AND mn.id = i.milestone_id AND `+projectScope(c.org, "mnp", arg)+`))`)
		}
		if len(rest) > 0 {
			ids := make([]uuid.UUID, len(rest))
			for i, v := range rest {
				ids[i], _ = uuid.Parse(v) // validated
			}
			parts = append(parts, `/* scope: project */ EXISTS (SELECT 1 FROM milestones mm
				JOIN projects mmp ON mmp.org_id = mm.org_id AND mmp.id = mm.project_id
				WHERE mm.org_id = i.org_id AND mm.id = i.milestone_id AND mm.id = ANY(`+arg(ids)+`::uuid[]) AND `+projectScope(c.org, "mmp", arg)+`)`)
		}
		return orJoin(parts), nil
	case "cycle":
		none, rest := split(n.strs, "none")
		var parts []string
		if none {
			parts = append(parts, "i.cycle_id IS NULL")
		}
		var conds []string
		for _, v := range rest {
			switch id, err := uuid.Parse(v); {
			case err == nil:
				cid, err := resolveCycleID(c.ctx, c.s.q, c.org, id)
				if err != nil {
					return "", invalidRef(err, "unknown cycle %q", v)
				}
				conds = append(conds, "cy.id = "+arg(cid))
			case v == "active":
				conds = append(conds, "(cy.starts_at <= now() AND cy.ends_at > now() AND cy.completed_at IS NULL)")
			default:
				num, _ := strconv.Atoi(v) // validated
				conds = append(conds, "cy.number = "+arg(int32(num)))
			}
		}
		if len(conds) > 0 {
			parts = append(parts, "/* scope: team */ EXISTS (SELECT 1 FROM cycles cy WHERE cy.org_id = i.org_id AND cy.id = i.cycle_id AND "+
				orJoin(conds)+" AND "+teamScope(c.org, "cy.team_id", arg)+")")
		}
		return orJoin(parts), nil
	case "parent":
		none, rest := split(n.strs, "none")
		var parts []string
		if none {
			parts = append(parts, "i.parent_id IS NULL")
		}
		if len(rest) > 0 {
			ids := make([]uuid.UUID, 0, len(rest))
			for _, v := range rest {
				pid, err := resolveIssueID(c.ctx, c.s.q, c.org, v)
				if err != nil {
					return "", asInvalid(err, "unknown parent %q", v)
				}
				ids = append(ids, pid)
			}
			parts = append(parts, "i.parent_id = ANY("+arg(ids)+"::uuid[])")
		}
		return orJoin(parts), nil
	case "priority":
		ps := make([]int16, len(n.ints))
		for i, v := range n.ints {
			ps[i] = int16(v)
		}
		return "i.priority = ANY(" + arg(ps) + "::int2[])", nil
	case "estimate":
		switch n.Op {
		case "lt", "lte", "gt", "gte":
			ops := map[string]string{"lt": "<", "lte": "<=", "gt": ">", "gte": ">="}
			return "i.estimate " + ops[n.Op] + " " + arg(int32(n.ints[0])), nil
		}
		none, _ := split(n.strs, "none")
		es := make([]int32, len(n.ints))
		for i, v := range n.ints {
			es[i] = int32(v)
		}
		parts := []string{"i.estimate = ANY(" + arg(es) + "::int4[])"}
		if none {
			parts = append(parts, "i.estimate IS NULL")
		}
		return orJoin(parts), nil
	case "createdAt", "updatedAt", "completedAt", "dueDate", "addedToCycleAt":
		return c.datePredicate(n), nil
	case "blocked":
		return c.boolRel(n.flag, `/* scope: team */ EXISTS (SELECT 1 FROM issue_relations br
			JOIN issues bi ON bi.org_id = br.org_id AND bi.id = br.issue_id
			JOIN workflow_states bs ON bs.org_id = bi.org_id AND bs.id = bi.state_id
			WHERE br.org_id = i.org_id AND br.type = 'blocks' AND br.related_issue_id = i.id
			AND bi.archived_at IS NULL AND bs.type NOT IN ('completed', 'canceled')
			AND `+teamScope(c.org, "bi.team_id", arg)+`)`), nil
	case "blocking":
		return c.boolRel(n.flag, `/* scope: team */ EXISTS (SELECT 1 FROM issue_relations kr
			JOIN issues ki ON ki.org_id = kr.org_id AND ki.id = kr.related_issue_id
			JOIN workflow_states ks ON ks.org_id = ki.org_id AND ks.id = ki.state_id
			WHERE kr.org_id = i.org_id AND kr.type = 'blocks' AND kr.issue_id = i.id
			AND ki.archived_at IS NULL AND ks.type NOT IN ('completed', 'canceled')
			AND `+teamScope(c.org, "ki.team_id", arg)+`)`), nil
	case "duplicate":
		return c.boolRel(n.flag, `/* scope: team */ EXISTS (SELECT 1 FROM issue_relations dr
			JOIN issues di ON di.org_id = dr.org_id AND di.id = CASE WHEN dr.issue_id = i.id THEN dr.related_issue_id ELSE dr.issue_id END
			WHERE dr.org_id = i.org_id AND dr.type = 'duplicate_of' AND (dr.issue_id = i.id OR dr.related_issue_id = i.id)
			AND `+teamScope(c.org, "di.team_id", arg)+`)`), nil
	case "hasChangeRequest":
		return c.boolRel(n.flag, `/* scope: team */ EXISTS (SELECT 1 FROM mr_links ml WHERE ml.org_id = i.org_id AND ml.issue_id = i.id)`), nil
	case "customer":
		ids, names := []uuid.UUID{}, []string{}
		for _, v := range n.strs {
			if id, err := uuid.Parse(v); err == nil {
				ids = append(ids, id)
			} else {
				names = append(names, strings.ToLower(v))
			}
		}
		// The issue is already in the caller's visible set, and so are its requests.
		return `/* scope: team */ EXISTS (SELECT 1 FROM customer_requests cr JOIN customers cu ON cu.org_id = cr.org_id AND cu.id = cr.customer_id
			WHERE cr.org_id = i.org_id AND cr.issue_id = i.id AND (cu.id = ANY(` + arg(ids) + `::uuid[]) OR lower(cu.name) = ANY(` + arg(names) + `::text[])))`, nil
	case "customerTier":
		return `/* scope: team */ EXISTS (SELECT 1 FROM customer_requests cr JOIN customers cu ON cu.org_id = cr.org_id AND cu.id = cr.customer_id
			WHERE cr.org_id = i.org_id AND cr.issue_id = i.id AND lower(cu.tier) = ANY(` + arg(lowerAll(n.strs)) + `::text[]))`, nil
	case "customerRevenue":
		ops := map[string]string{"lt": "<", "lte": "<=", "gt": ">", "gte": ">="}
		return `/* scope: team */ EXISTS (SELECT 1 FROM customer_requests cr JOIN customers cu ON cu.org_id = cr.org_id AND cu.id = cr.customer_id
			WHERE cr.org_id = i.org_id AND cr.issue_id = i.id AND cu.revenue ` + ops[n.Op] + ` ` + arg(n.ints[0]) + `)`, nil
	case "hasCustomerRequest":
		return c.boolRel(n.flag, `/* scope: team */ EXISTS (SELECT 1 FROM customer_requests cr WHERE cr.org_id = i.org_id AND cr.issue_id = i.id)`), nil
	case "hasLink":
		return c.boolRel(n.flag, `/* scope: team */ EXISTS (SELECT 1 FROM attachments al WHERE al.org_id = i.org_id AND al.issue_id = i.id AND al.kind = 'link')`), nil
	case "hasFile":
		return c.boolRel(n.flag, `/* scope: team */ EXISTS (SELECT 1 FROM attachments af WHERE af.org_id = i.org_id AND af.issue_id = i.id AND af.kind = 'file')`), nil
	case "query":
		p := arg(likePattern(n.strs[0]))
		return "(i.title ILIKE " + p + " OR i.description ILIKE " + p + ")", nil
	}
	return "", httpx.Invalid("unknown filter field %q", n.Field)
}

func (c *filterCompiler) boolRel(want bool, pred string) string {
	if want {
		return pred
	}
	return "NOT " + pred
}

func (c *filterCompiler) datePredicate(n *FilterNode) string {
	col, cast := map[string]string{
		"createdAt": "i.created_at", "updatedAt": "i.updated_at", "completedAt": "i.completed_at", "dueDate": "i.due_date",
		"addedToCycleAt": "i.cycle_added_at",
	}[n.Field], "::timestamptz"
	date := n.Field == "dueDate"
	if date {
		cast = "::date"
	}
	switch n.Op {
	case "set", "unset":
		return col + " IS NOT NULL"
	case "before":
		return col + " < " + c.arg(n.t1) + cast
	case "after":
		return col + " >= " + c.arg(n.t1) + cast
	case "lastDays":
		if date {
			return "(" + col + " >= " + c.arg(n.t1) + cast + " AND " + col + " <= " + c.arg(n.t2) + cast + ")"
		}
		return col + " >= " + c.arg(n.t1) + cast
	}
	// month, quarter: a half-open range.
	return "(" + col + " >= " + c.arg(n.t1) + cast + " AND " + col + " < " + c.arg(n.t2) + cast + ")"
}
