package api

import (
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"devops/internal/emailchange"
)

// TestOpenAPIEmailChangeSchemasMatchModels is TestOpenAPISignupSchemasMatchModels
// for the email-change models (LAUN-298). No response schema holds a hash, a code
// or a token property.
func TestOpenAPIEmailChangeSchemasMatchModels(t *testing.T) {
	s := loadSpec(t)
	check := func(name string, v any, isResponse bool) {
		t.Helper()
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
		if !isResponse {
			return
		}
		for _, p := range props {
			if lp := strings.ToLower(p); strings.Contains(lp, "hash") || strings.Contains(lp, "code") || lp == "token" {
				t.Errorf("%s (a response) has the property %s", name, p)
			}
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
			t.Errorf("%s: always-present fields %v\n  schema required %v", name, always, req)
		}
	}
	check("EmailChangeStatus", emailchange.Status{}, true)
	check("EmailChangeConfirmResponse", emailchange.ConfirmResponse{}, true)
	check("EmailChangeOldAddressResponse", emailchange.DecideResponse{}, true)
	check("EmailChangeRequest", emailchange.CreateRequest{}, false)
	check("EmailChangeConfirmRequest", emailchange.ConfirmRequest{}, false)
	check("EmailChangeOldAddressRequest", emailchange.DecideRequest{}, false)
}
