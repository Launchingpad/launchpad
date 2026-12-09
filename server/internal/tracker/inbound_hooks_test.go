package tracker

import (
	"errors"
	"strings"
	"testing"
)

func TestMapGeneric(t *testing.T) {
	in, err := mapInboundBody(InboundKindGeneric, []byte(`{"title":"  Disk full ","description":"d","priority":"high","labels":["Bug","Bug"],"extra":1}`))
	if err != nil || in.title != "Disk full" || in.description != "d" || in.priority != 2 || len(in.labels) != 2 {
		t.Fatalf("got %+v, %v", in, err)
	}
	if in, err = mapInboundBody(InboundKindGeneric, []byte(`{"title":"x","priority":4}`)); err != nil || in.priority != 4 {
		t.Fatalf("numeric priority: %+v, %v", in, err)
	}
	for name, body := range map[string]string{
		"not json":       `nope`,
		"array":          `[1]`,
		"no title":       `{"description":"d"}`,
		"blank title":    `{"title":"   "}`,
		"priority range": `{"title":"x","priority":9}`,
		"priority name":  `{"title":"x","priority":"huge"}`,
		"priority type":  `{"title":"x","priority":true}`,
		"labels type":    `{"title":"x","labels":"Bug"}`,
	} {
		if _, err := mapInboundBody(InboundKindGeneric, []byte(body)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	long := strings.Repeat("é", 600)
	if in, _ := mapInboundBody(InboundKindGeneric, []byte(`{"title":"`+long+`"}`)); len([]rune(in.title)) != 500 {
		t.Errorf("title runes = %d, want 500", len([]rune(in.title)))
	}
	many := `{"title":"x","labels":[` + strings.Repeat(`"a",`, 40) + `"a"]}`
	if in, _ := mapInboundBody(InboundKindGeneric, []byte(many)); len(in.labels) != maxInboundLabels {
		t.Errorf("labels = %d, want %d", len(in.labels), maxInboundLabels)
	}
}

func TestMapSentry(t *testing.T) {
	alert := `{"action":"triggered","data":{"event":{"title":"ZeroDivisionError: division by zero","culprit":"app.views in index","level":"fatal","web_url":"https://sentry.example.com/organizations/o/issues/1/events/2/"},"triggered_rule":"High volume"}}`
	in, err := mapInboundBody(InboundKindSentry, []byte(alert))
	if err != nil || in.title != "ZeroDivisionError: division by zero" || in.priority != 1 {
		t.Fatalf("alert: %+v, %v", in, err)
	}
	for _, want := range []string{"Level: fatal", "Culprit: app.views in index", "Alert rule: High volume", "Link: https://sentry.example.com/"} {
		if !strings.Contains(in.description, want) {
			t.Errorf("description %q lacks %q", in.description, want)
		}
	}
	issue := `{"action":"created","data":{"issue":{"title":"Boom","level":"warning","permalink":"https://sentry.example.com/i/1/"}}}`
	if in, err = mapInboundBody(InboundKindSentry, []byte(issue)); err != nil || in.title != "Boom" || in.priority != 3 || !strings.Contains(in.description, "https://sentry.example.com/i/1/") {
		t.Fatalf("issue: %+v, %v", in, err)
	}
	legacy := `{"message":"Legacy","culprit":"x","level":"error","url":"https://sentry.example.com/l/"}`
	if in, err = mapInboundBody(InboundKindSentry, []byte(legacy)); err != nil || in.title != "Legacy" || in.priority != 2 {
		t.Fatalf("legacy: %+v, %v", in, err)
	}
	// A link that is not http(s) is dropped.
	bad := `{"data":{"event":{"title":"T","web_url":"javascript:alert(1)"}}}`
	if in, _ = mapInboundBody(InboundKindSentry, []byte(bad)); strings.Contains(in.description, "javascript") {
		t.Errorf("description kept a script link: %q", in.description)
	}
	if _, err = mapInboundBody(InboundKindSentry, []byte(`{"action":"resolved","data":{"issue":{"title":"T"}}}`)); !errors.Is(err, errInboundIgnored) {
		t.Errorf("resolved: err = %v, want ignored", err)
	}
	if _, err = mapInboundBody(InboundKindSentry, []byte(`{"action":"triggered","data":{}}`)); err == nil || errors.Is(err, errInboundIgnored) {
		t.Errorf("no title: err = %v, want a 400", err)
	}
}

func TestInboundSecretShape(t *testing.T) {
	a, err := newInboundSecret()
	b, _ := newInboundSecret()
	if err != nil || !strings.HasPrefix(a, inboundSecretPrefix) || a == b || len(a) > maxInboundSecretBytes {
		t.Fatalf("secrets %q %q, %v", a, b, err)
	}
	if len(hashInboundSecret(a)) != 32 {
		t.Fatal("hash is not 32 bytes")
	}
}
