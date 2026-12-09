// Package viewdisplay checks the display options of an issue page (LAUN-365,
// docs/internal/decisions-T130.md): the order, the grouping, the show or hide
// choices and the row and card properties that the web app of LAUN-289 keeps.
// The remembered view (notify) and the saved view (tracker) both hold them, so
// the one set of allowed values lives here.
package viewdisplay

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"

	"devops/internal/httpx"
)

// MaxBytes bounds the stored blob; the migration CHECK is the backstop.
const MaxBytes = 4096

var (
	orders    = set("default", "status", "dueDate", "title")
	groups    = set("default", "none", "team", "parent", "cycle")
	lanes     = set("none", "team", "parent", "cycle", "assignee", "priority")
	props     = set("id", "status", "priority", "assignee", "delegate", "project", "labels", "dueDate", "estimate", "created", "updated", "cycle")
	completed = map[int]bool{0: true, 7: true, 30: true, 90: true}
)

func set(v ...string) map[string]bool {
	m := make(map[string]bool, len(v))
	for _, s := range v {
		m[s] = true
	}
	return m
}

// Options is one place's display options. A nil property list means the
// defaults; an empty list is a real choice (every property off). The zero
// value is the defaults.
type Options struct {
	Order         string   `json:"order,omitempty"`
	Reverse       bool     `json:"reverse,omitempty"`
	Group         string   `json:"group,omitempty"`
	Lanes         string   `json:"lanes,omitempty"`
	HideSubIssues bool     `json:"hideSubIssues,omitempty"`
	CompletedDays int      `json:"completedDays,omitempty"`
	RowProps      []string `json:"rowProps"`
	CardProps     []string `json:"cardProps"`
}

func cleanProps(name string, in []string) ([]string, error) {
	if in == nil {
		return nil, nil
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, p := range in {
		if !props[p] {
			return nil, httpx.Invalid("%s holds an unknown property", name)
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out, nil
}

// Clean checks the values and returns the options to store.
func (o Options) Clean() (Options, error) {
	if o.Order != "" && !orders[o.Order] {
		return o, httpx.Invalid("display.order must be default, status, dueDate or title")
	}
	if o.Group != "" && !groups[o.Group] {
		return o, httpx.Invalid("display.group must be default, none, team, parent or cycle")
	}
	if o.Lanes != "" && !lanes[o.Lanes] {
		return o, httpx.Invalid("display.lanes must be none, team, parent, cycle, assignee or priority")
	}
	if !completed[o.CompletedDays] {
		return o, httpx.Invalid("display.completedDays must be 0, 7, 30 or 90")
	}
	var err error
	if o.RowProps, err = cleanProps("display.rowProps", o.RowProps); err != nil {
		return o, err
	}
	if o.CardProps, err = cleanProps("display.cardProps", o.CardProps); err != nil {
		return o, err
	}
	return o, nil
}

// IsDefault reports whether the options equal the defaults.
func (o Options) IsDefault() bool {
	return (o.Order == "" || o.Order == "default") && !o.Reverse && (o.Group == "" || o.Group == "default") && (o.Lanes == "" || o.Lanes == "none") &&
		!o.HideSubIssues && o.CompletedDays == 0 && o.RowProps == nil && o.CardProps == nil
}

// Parse reads a JSON object strictly (unknown keys are refused) and cleans it.
// Empty input, `null` and `{}` are the defaults.
func Parse(raw []byte) (Options, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return Options{}, nil
	}
	if bytes.Contains(raw, []byte(`\u0000`)) {
		return Options{}, httpx.Invalid("display must not hold a NUL character")
	}
	if raw[0] != '{' {
		return Options{}, httpx.Invalid("display must be an object")
	}
	if len(raw) > MaxBytes {
		return Options{}, httpx.Invalid("display is larger than %d bytes", MaxBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var o Options
	if err := dec.Decode(&o); err != nil {
		return Options{}, httpx.Invalid("display is not valid: unknown key or wrong type")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Options{}, httpx.Invalid("display must be one object")
	}
	return o.Clean()
}

// Marshal is the stored form: `{}` for the defaults.
func (o Options) Marshal() ([]byte, error) {
	if o.IsDefault() {
		return []byte("{}"), nil
	}
	return json.Marshal(o)
}
