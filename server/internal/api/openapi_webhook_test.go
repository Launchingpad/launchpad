package api

import (
	"reflect"
	"slices"
	"sort"
	"testing"

	"devops/internal/notify"
)

// TestOpenAPIWebhookSchemasMatchModels: the outbound webhook models match their
// schemas (LAUN-312). The URL is writeOnly in the inputs and absent from every
// response; the secret is in the created answer only.
func TestOpenAPIWebhookSchemasMatchModels(t *testing.T) {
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
	check("Webhook", notify.WebhookView{}, true)
	check("WebhookCreated", notify.WebhookCreated{}, true)
	check("WebhookList", notify.WebhookList{}, true)
	check("WebhookDelivery", notify.WebhookDeliveryView{}, true)
	check("WebhookDeliveryList", notify.WebhookDeliveryList{}, true)
	check("WebhookCreate", notify.WebhookCreateInput{}, false)
	check("WebhookPatch", notify.WebhookPatchInput{}, false)
	for _, n := range []string{"Webhook", "WebhookList", "WebhookDelivery"} {
		if _, ok := s.Components.Schemas[n].Properties["secret"]; ok {
			t.Errorf("%s has a secret", n)
		}
	}
	for _, n := range []string{"Webhook", "WebhookCreated"} {
		if _, ok := s.Components.Schemas[n].Properties["url"]; ok {
			t.Errorf("%s (a response) has url", n)
		}
	}
	for _, n := range []string{"WebhookCreate", "WebhookPatch"} {
		p, _ := s.Components.Schemas[n].Properties["url"].(map[string]any)
		if p["writeOnly"] != true {
			t.Errorf("%s.url is not writeOnly", n)
		}
	}
	// The resource enums are the notify list.
	for _, n := range []string{"Webhook", "WebhookCreated", "WebhookCreate", "WebhookPatch"} {
		items, _ := s.Components.Schemas[n].Properties["resources"].(map[string]any)["items"].(map[string]any)
		var got []string
		for _, v := range items["enum"].([]any) {
			got = append(got, v.(string))
		}
		if !slices.Equal(got, notify.WebhookResources) {
			t.Errorf("%s.resources enum = %v, want %v", n, got, notify.WebhookResources)
		}
	}
}

// TestOpenAPIWebhookEventTypesMatch (LAUN-374, T124 #3): the eventTypes enums of
// Webhook, WebhookCreated, WebhookCreate and WebhookPatch equal
// notify.WebhookEventTypes. The web list is checked against the same enum by
// web/src/features/settings/webhooks.test.tsx (it reads openapi.yaml).
func TestOpenAPIWebhookEventTypesMatch(t *testing.T) {
	s := loadSpec(t)
	for _, name := range []string{"Webhook", "WebhookCreated", "WebhookCreate", "WebhookPatch"} {
		p, ok := s.Components.Schemas[name].Properties["eventTypes"].(map[string]any)
		if !ok {
			t.Fatalf("%s has no eventTypes", name)
		}
		items, _ := p["items"].(map[string]any)
		raw, _ := items["enum"].([]any)
		var got []string
		for _, e := range raw {
			got = append(got, e.(string))
		}
		if !slices.Equal(got, notify.WebhookEventTypes) {
			t.Errorf("%s eventTypes enum\n got  %v\n want %v", name, got, notify.WebhookEventTypes)
		}
	}
}
