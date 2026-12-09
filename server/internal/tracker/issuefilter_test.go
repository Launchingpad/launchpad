package tracker

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"devops/internal/auth"
	"devops/internal/httpx"
)

var filterNow = time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)

func TestParseIssueFilter(t *testing.T) {
	good := []string{
		`{"field":"assignee","op":"in","value":["me","none","alice"]}`,
		`{"field":"priority","op":"nin","value":1}`,
		`{"and":[{"or":[{"field":"label","op":"all","value":["a","b"]},{"not":{"field":"blocked","op":"is","value":true}}]}]}`,
		`{"field":"dueDate","op":"quarter","value":"2026-Q4"}`,
		`{"field":"createdAt","op":"lastDays","value":30}`,
		`{"field":"completedAt","op":"unset"}`,
		`{"field":"estimate","op":"gte","value":3}`,
		`{"field":"estimate","op":"in","value":["none",2]}`,
		`{"field":"cycle","op":"in","value":["active","3","none"]}`,
		`{"field":"priority","op":"in","value":["Urgent","low",3]}`,
	}
	for _, g := range good {
		if _, err := ParseIssueFilter([]byte(g), filterNow); err != nil {
			t.Errorf("%s: %v", g, err)
		}
	}
	rule := `{"field":"priority","op":"in","value":[1]}`
	nest := func(n int) string {
		s := rule
		for i := 0; i < n; i++ {
			s = `{"and":[` + s + `]}`
		}
		return s
	}
	bad := map[string]string{
		"not json":       `{`,
		"trailing":       rule + ` {}`,
		"unknown key":    `{"field":"priority","op":"in","value":[1],"x":1}`,
		"empty":          `{}`,
		"empty group":    `{"and":[]}`,
		"mixed":          `{"and":[` + rule + `],"not":` + rule + `}`,
		"field":          `{"field":"id","op":"in","value":["x"]}`,
		"op":             `{"field":"assignee","op":"before","value":["x"]}`,
		"no value":       `{"field":"assignee","op":"in"}`,
		"empty list":     `{"field":"assignee","op":"in","value":[]}`,
		"nul":            `{"field":"assignee","op":"in","value":["a\u0000b"]}`,
		"object value":   `{"field":"assignee","op":"in","value":[{"a":1}]}`,
		"priority":       `{"field":"priority","op":"in","value":[5]}`,
		"unset value":    `{"field":"dueDate","op":"unset","value":1}`,
		"bool":           `{"field":"blocked","op":"is","value":"yes"}`,
		"lastDays":       `{"field":"createdAt","op":"lastDays","value":0}`,
		"month":          `{"field":"createdAt","op":"month","value":"2026-00"}`,
		"quarter":        `{"field":"createdAt","op":"quarter","value":"2026-Q9"}`,
		"date":           `{"field":"createdAt","op":"before","value":"yesterday"}`,
		"subscriber":     `{"field":"subscriber","op":"in","value":["bob"]}`,
		"stateType":      `{"field":"stateType","op":"in","value":["done"]}`,
		"milestone":      `{"field":"milestone","op":"in","value":["Beta"]}`,
		"cycle":          `{"field":"cycle","op":"in","value":["0"]}`,
		"estimate two":   `{"field":"estimate","op":"gt","value":[1,2]}`,
		"text rules":     `{"and":[` + strings.Repeat(`{"field":"query","op":"contains","value":"a"},`, maxFilterQueries) + `{"field":"query","op":"contains","value":"b"}]}`,
		"too deep":       nest(maxFilterDepth),
		"too long":       `{"field":"query","op":"contains","value":"` + strings.Repeat("x", maxFilterBytes) + `"}`,
		"long value":     `{"field":"query","op":"contains","value":"` + strings.Repeat("x", maxFilterValueLen+1) + `"}`,
		"too many kids":  `{"or":[` + strings.Repeat(rule+",", maxFilterChildren) + rule + `]}`,
		"too many nodes": `{"and":[` + strings.Repeat(`{"or":[`+strings.Repeat(rule+",", 9)+rule+`]},`, 5) + rule + `]}`,
	}
	for name, b := range bad {
		if _, err := ParseIssueFilter([]byte(b), filterNow); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := ParseIssueFilter([]byte(nest(maxFilterDepth-1)), filterNow); err != nil {
		t.Errorf("depth at the cap: %v", err)
	}
}

// The compiler only ever binds values: no value text is in the SQL, and every placeholder has an argument.
func TestCompileFilterBindsOnly(t *testing.T) {
	evil := `x'); DROP TABLE issues; --`
	raw := `{"or":[
		{"field":"assignee","op":"in","value":["` + evil + `","me","none"]},
		{"field":"label","op":"all","value":["` + evil + `"]},
		{"field":"project","op":"nin","value":["` + evil + `","none"]},
		{"field":"state","op":"in","value":["` + evil + `"]},
		{"field":"milestone","op":"in","value":["` + uuid.NewString() + `","none"]},
		{"field":"project","op":"in","value":["` + uuid.NewString() + `"]},
		{"field":"team","op":"in","value":["orb"]},
		{"field":"stateType","op":"nin","value":["started"]},
		{"field":"query","op":"contains","value":"` + evil + `"},
		{"field":"dueDate","op":"month","value":"2026-11"},
		{"field":"createdAt","op":"lastDays","value":7},
		{"field":"priority","op":"in","value":[1,2]},
		{"field":"estimate","op":"gte","value":2},
		{"field":"blocking","op":"is","value":false},
		{"not":{"field":"duplicate","op":"is","value":true}},
		{"field":"hasChangeRequest","op":"is","value":true},
		{"field":"hasLink","op":"is","value":true},
		{"field":"hasFile","op":"is","value":false},
		{"field":"addedToCycleAt","op":"lastDays","value":3},
		{"field":"subscriber","op":"nin","value":["me"]}
	]}`
	n, err := ParseIssueFilter([]byte(raw), filterNow)
	if err != nil {
		t.Fatal(err)
	}
	args := []any{uuid.New()}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	org := &auth.Org{ID: args[0].(uuid.UUID)}
	var s Service // no database: these fields resolve nothing
	sql, err := s.compileFilter(context.Background(), org, &auth.Principal{UserID: uuid.New()}, n, arg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sql, "DROP") || strings.Contains(sql, "x'") {
		t.Errorf("a value is in the SQL: %s", sql)
	}
	used := map[string]bool{}
	for _, m := range regexp.MustCompile(`\$\d+`).FindAllString(sql, -1) {
		used[m] = true
	}
	for i := 2; i <= len(args); i++ {
		if !used["$"+strconv.Itoa(i)] {
			t.Errorf("argument $%d is never used", i)
		}
	}
}

// LAUN-361: a statement timeout (SQLSTATE 57014) is a 503 overloaded that
// names no row; any other error stays internal.
func TestListErrTimeout(t *testing.T) {
	err := listErr(&pgconn.PgError{Code: "57014", Message: "canceling statement due to statement timeout"})
	var he *httpx.Error
	if !errors.As(err, &he) || he.Status != http.StatusServiceUnavailable || he.Code != httpx.CodeOverloaded {
		t.Fatalf("timeout mapped to %v", err)
	}
	var other *httpx.Error
	if errors.As(listErr(errors.New("boom")), &other) {
		t.Fatal("a plain error must stay internal")
	}
}
