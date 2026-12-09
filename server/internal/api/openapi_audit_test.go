package api

import (
	"reflect"
	"slices"
	"sort"
	"testing"

	"devops/internal/audit"
)

// TestOpenAPIAuditSchemasMatchModels: the audit schemas have the Go fields
// (LAUN-321). Every field is always present (a null is a value).
func TestOpenAPIAuditSchemasMatchModels(t *testing.T) {
	s := loadSpec(t)
	for name, v := range map[string]any{"AuditItem": audit.Item{}, "AuditPage": audit.Page{}, "AuditSettings": AuditSettings{}} {
		sc, ok := s.Components.Schemas[name]
		if !ok {
			t.Fatalf("schema %s missing", name)
		}
		fields, optional := jsonFields(reflect.TypeOf(v))
		var props []string
		for p := range sc.Properties {
			props = append(props, p)
		}
		sort.Strings(props)
		if !slices.Equal(fields, props) {
			t.Errorf("%s: Go fields %v\n  schema properties %v", name, fields, props)
		}
		var always []string
		for _, f := range fields {
			if !optional[f] {
				always = append(always, f)
			}
		}
		req := slices.Clone(sc.Required)
		sort.Strings(req)
		if !slices.Equal(always, req) {
			t.Errorf("%s: always-present %v\n  required %v", name, always, req)
		}
	}
}
