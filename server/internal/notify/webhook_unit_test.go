package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/events"
)

// LAUN-312 (decisions-T90): the signature, the payload allowlist, the resource
// map and the scope rule, without a database.

func TestWebhookSignatureScheme(t *testing.T) {
	at := time.Unix(1700000000, 0)
	body := []byte(`{"id":"x"}`)
	got := WebhookSignature([]string{"whsec_current", "whsec_previous"}, at, body)
	parts := strings.Split(got, ",")
	if len(parts) != 3 || parts[0] != "t=1700000000" {
		t.Fatalf("header = %q", got)
	}
	for i, secret := range []string{"whsec_current", "whsec_previous"} {
		m := hmac.New(sha256.New, []byte(secret))
		m.Write([]byte("1700000000." + string(body)))
		if want := "v1=" + hex.EncodeToString(m.Sum(nil)); parts[i+1] != want {
			t.Errorf("v1 #%d = %q, want %q", i, parts[i+1], want)
		}
	}
	// A different body or time changes the signature (the timestamp is signed).
	if WebhookSignature([]string{"whsec_current"}, at.Add(time.Second), body) == WebhookSignature([]string{"whsec_current"}, at, body) {
		t.Error("the timestamp is not part of the signature")
	}
}

func TestWebhookSecretFormat(t *testing.T) {
	a, err := NewWebhookSecret()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewWebhookSecret()
	if a == b || !regexp.MustCompile(`^whsec_[A-Za-z0-9_-]{43}$`).MatchString(a) {
		t.Errorf("secret %q", a)
	}
}

func TestWebhookResourceOf(t *testing.T) {
	for typ, want := range map[string]string{
		events.IssueCreated: "issue", events.IssueDeleted: "issue", events.CommentUpdated: "comment",
		events.RelationCreated: "relation", events.AttachmentDeleted: "attachment", events.ReactionAdded: "reaction",
		events.ProjectUpdateDue: "project", events.ProjectUpdateCreated: "project_update", events.MilestoneUpdated: "milestone",
		events.DocumentCreated: "document", events.CycleCompleted: "cycle",
		// Never delivered: org settings, admin data, team events, the webhook's own change.
		events.TeamUpdated: "", events.LabelCreated: "", events.OrgUpdated: "", events.ChatServiceUpdated: "",
		events.PushUpdated: "", events.MemberAccessChanged: "", events.WebhookUpdated: "", events.ViewCreated: "",
		events.ProductUpdated: "", events.ProjectStatusCreated: "", events.AgentGuidanceUpdated: "", "nonsense": "",
	} {
		if got := WebhookResourceOf(typ); got != want {
			t.Errorf("%s -> %q, want %q", typ, got, want)
		}
	}
	// Every resource type of the CHECK is reachable from some event type.
	for _, r := range WebhookResources {
		found := false
		for typ := range events.KindScopes() {
			if WebhookResourceOf(typ) == r {
				found = true
			}
		}
		if !found {
			t.Errorf("no event type maps to resource %s", r)
		}
	}
}

func TestWebhookMatchesScope(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	for _, c := range []struct {
		name  string
		scope string
		teams []uuid.UUID
		want  bool
	}{
		{"any with the team", events.ScopeKindAny, []uuid.UUID{a, b}, true},
		{"any without the team", events.ScopeKindAny, []uuid.UUID{b}, false},
		{"all, the team alone", events.ScopeKindAll, []uuid.UUID{a}, true},
		{"all, two teams", events.ScopeKindAll, []uuid.UUID{a, b}, false},
		{"org", events.ScopeKindOrg, nil, false},
		{"admin", events.ScopeKindAdmin, nil, false},
		{"legacy", events.ScopeKindLegacy, []uuid.UUID{a}, false},
	} {
		if got := webhookMatchesScope(c.scope, c.teams, a); got != c.want {
			t.Errorf("%s = %v, want %v", c.name, got, c.want)
		}
	}
}

// The payload is filtered through an allowlist: ids, field names and fixed
// words stay, every name, title and text goes (decisions-T90 #10).
func TestWebhookDataAllowlist(t *testing.T) {
	id := uuid.New().String()
	raw := `{"id":"` + id + `","identifier":"ORB-12","teamId":"` + id + `","assigneeId":null,"stateId":"` + id + `",
		"changes":["stateId","sortOrder"],"reason":"rollover","action":"created","emoji":"👍","targetType":"issue",
		"title":"SECRETTITLE","name":"SECRETNAME","body":"SECRETBODY","description":"SECRETDESC","text":"SECRETTEXT",
		"email":"a@example.com","sortOrder":1234,"count":3,"labelIds":["` + id + `"],"badId":"not-a-uuid",
		"badIds":["x"],"newKey":"added later","changesBad":"x","identifierX":"ORB-1"}`
	got := webhookData(json.RawMessage(raw))
	b, _ := json.Marshal(got)
	for _, leak := range []string{"SECRETTITLE", "SECRETNAME", "SECRETBODY", "SECRETDESC", "SECRETTEXT", "a@example.com", "added later", "not-a-uuid"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("data holds %q: %s", leak, b)
		}
	}
	for _, key := range []string{"id", "identifier", "teamId", "assigneeId", "stateId", "changes", "reason", "action", "emoji", "targetType", "labelIds"} {
		if _, ok := got[key]; !ok {
			t.Errorf("data lost %q: %s", key, b)
		}
	}
	for _, key := range []string{"title", "name", "body", "description", "text", "email", "sortOrder", "count", "badId", "badIds", "newKey", "changesBad", "identifierX"} {
		if _, ok := got[key]; ok {
			t.Errorf("data kept %q: %s", key, b)
		}
	}
	// A bad shape drops the key, never the delivery.
	if d := webhookData(json.RawMessage(`[1,2]`)); len(d) != 0 {
		t.Errorf("a non-object payload gave %v", d)
	}
	if d := webhookData(json.RawMessage(`{"reason":"Has Spaces And Text","changes":["a b"],"emoji":"text"}`)); len(d) != 0 {
		t.Errorf("free text passed: %v", d)
	}
}

// The known-answer vector of docs/features.md ("Webhooks"). The expected hex is
// a literal made by an independent HMAC-SHA256 (python hmac), so a change to the
// scheme fails here and in the receiver samples of the docs.
func TestWebhookSignatureKnownAnswer(t *testing.T) {
	const body = `{"id":"6f1c2f0e-2a53-4c1e-9d6b-0a1b2c3d4e5f","type":"ping","seq":0}`
	got := WebhookSignature([]string{"whsec_testsecret0123456789", "whsec_oldsecret_value"},
		time.Unix(1700000000, 0), []byte(body))
	want := "t=1700000000" +
		",v1=984d52de4acb2959008716d3f5c12dabef3ecf6c4ba76eedfe3ec1e88d37a309" +
		",v1=6ccb0798612ed1d66229cf26f5e55e21b5a816fc2dbd87fadbf921f029b31152"
	if got != want {
		t.Fatalf("signature = %q, want %q", got, want)
	}
}

// A realistic payload of each of the ten delivered resources, with the keys
// the emitters in internal/tracker write today (copied from their Emit calls),
// goes through webhookData and the output is exact: names, titles, text,
// counts, versions, sort ranks and health words are gone; ids, the identifier,
// change lists and fixed words stay. A key an emitter adds later fails here
// until someone decides to send it.
func TestWebhookDataPerResourceExact(t *testing.T) {
	const (
		a = "0192a8e4-0000-7000-8000-00000000000a"
		b = "0192a8e4-0000-7000-8000-00000000000b"
		c = "0192a8e4-0000-7000-8000-00000000000c"
		d = "0192a8e4-0000-7000-8000-00000000000d"
	)
	cases := []struct{ name, event, payload, want string }{
		{"issue created", "issue.created",
			`{"id":"` + a + `","identifier":"ORB-12","stateId":"` + b + `","sortOrder":"0|hzzzzz:","teamId":"` + c + `","assigneeId":"` + d + `"}`,
			`{"id":"` + a + `","identifier":"ORB-12","stateId":"` + b + `","teamId":"` + c + `","assigneeId":"` + d + `"}`},
		{"issue updated", "issue.updated",
			`{"id":"` + a + `","changes":["stateId","sortOrder"],"version":7,"sortOrder":"0|i00000:","stateId":"` + b + `","rebalanced":true,"fromStateId":"` + c + `","toStateId":"` + b + `","identifier":"ORB-12","teamId":"` + c + `","assigneeId":null,"fromAssigneeId":"` + d + `"}`,
			`{"id":"` + a + `","changes":["stateId","sortOrder"],"stateId":"` + b + `","fromStateId":"` + c + `","toStateId":"` + b + `","identifier":"ORB-12","teamId":"` + c + `","assigneeId":null,"fromAssigneeId":"` + d + `"}`},
		{"issue deleted", "issue.deleted",
			`{"id":"` + a + `","identifier":"ORB-12","teamId":"` + c + `"}`,
			`{"id":"` + a + `","identifier":"ORB-12","teamId":"` + c + `"}`},
		{"comment created", "comment.created",
			`{"id":"` + a + `","issueId":"` + b + `","documentId":null}`,
			`{"id":"` + a + `","issueId":"` + b + `","documentId":null}`},
		{"relation created", "relation.created",
			`{"id":"` + a + `","type":"blocks","issueId":"` + b + `","relatedIssueId":"` + c + `"}`,
			`{"id":"` + a + `","issueId":"` + b + `","relatedIssueId":"` + c + `"}`},
		{"attachment created", "attachment.created",
			`{"id":"` + a + `","issueId":"` + b + `","kind":"file"}`,
			`{"id":"` + a + `","issueId":"` + b + `","kind":"file"}`},
		{"reaction added", "reaction.added",
			`{"id":"` + a + `","targetType":"comment","targetId":"` + b + `","emoji":"👍"}`,
			`{"id":"` + a + `","targetType":"comment","targetId":"` + b + `","emoji":"👍"}`},
		{"project created", "project.created",
			`{"id":"` + a + `","name":"Secret roadmap"}`,
			`{"id":"` + a + `"}`},
		{"project updated", "project.updated",
			`{"id":"` + a + `","changes":["name","leadId"],"version":3}`,
			`{"id":"` + a + `","changes":["name","leadId"]}`},
		{"project update due", "project.update_due",
			`{"projectId":"` + a + `","leadId":"` + b + `","dueAt":"2026-11-19T10:00:00Z"}`,
			`{"projectId":"` + a + `","leadId":"` + b + `"}`},
		{"project update created", "project_update.created",
			`{"id":"` + a + `","projectId":"` + b + `","health":"on_track"}`,
			`{"id":"` + a + `","projectId":"` + b + `"}`},
		{"milestone created", "milestone.created",
			`{"id":"` + a + `","projectId":"` + b + `","name":"Beta launch"}`,
			`{"id":"` + a + `","projectId":"` + b + `"}`},
		{"milestone updated", "milestone.updated",
			`{"id":"` + a + `","projectId":"` + b + `","changes":["targetDate"]}`,
			`{"id":"` + a + `","projectId":"` + b + `","changes":["targetDate"]}`},
		{"document created", "document.created",
			`{"id":"` + a + `","slug":"launch-plan","projectId":"` + b + `"}`,
			`{"id":"` + a + `","projectId":"` + b + `"}`},
		{"document updated", "document.updated",
			`{"id":"` + a + `","changes":["title","content"],"version":4}`,
			`{"id":"` + a + `","changes":["title","content"]}`},
		{"cycle created", "cycle.created",
			`{"id":"` + a + `","teamId":"` + b + `","number":5,"startsAt":"2026-11-23T00:00:00Z","endsAt":"2026-12-07T00:00:00Z"}`,
			`{"id":"` + a + `","teamId":"` + b + `"}`},
		{"cycle updated", "cycle.updated",
			`{"id":"` + a + `","changes":["startsAt"]}`,
			`{"id":"` + a + `","changes":["startsAt"]}`},
		{"cycle completed", "cycle.completed",
			`{"id":"` + a + `","teamId":"` + b + `","number":5,"rolledOverTo":"` + c + `","rolledOver":3,"reason":"manual"}`,
			`{"id":"` + a + `","teamId":"` + b + `","reason":"manual"}`},
		{"cycle deleted", "cycle.deleted",
			`{"id":"` + a + `","teamId":"` + b + `","number":5}`,
			`{"id":"` + a + `","teamId":"` + b + `"}`},
	}
	seen := map[string]bool{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seen[WebhookResourceOf(tc.event)] = true
			got, err := json.Marshal(webhookData(json.RawMessage(tc.payload)))
			if err != nil {
				t.Fatal(err)
			}
			var gotV, wantV any
			_ = json.Unmarshal(got, &gotV)
			if err := json.Unmarshal([]byte(tc.want), &wantV); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gotV, wantV) {
				t.Errorf("data = %s\nwant   %s", got, tc.want)
			}
		})
	}
	for _, r := range WebhookResources {
		if !seen[r] {
			t.Errorf("no fixture for resource %q", r)
		}
	}
}

// TestWebhookEventTypesCoverEveryEventConstant (LAUN-374, T124 #3): every
// string constant of internal/events whose resource (the part before the dot)
// is a webhook resource is in WebhookEventTypes, and the list holds nothing else.
// A new event type fails here until it is added (and to the OpenAPI enums and
// web/src/features/settings/webhooksText.ts, which their own tests check).
func TestWebhookEventTypesCoverEveryEventConstant(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "../events/events.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var consts []string
	ast.Inspect(f, func(n ast.Node) bool {
		vs, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for _, v := range vs.Values {
			if bl, ok := v.(*ast.BasicLit); ok && bl.Kind == token.STRING {
				s, _ := strconv.Unquote(bl.Value)
				if WebhookResourceOf(s) != "" {
					consts = append(consts, s)
				}
			}
		}
		return true
	})
	got, want := slices.Clone(WebhookEventTypes), slices.Clone(consts)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("WebhookEventTypes %v\n events constants of webhook resources %v", got, want)
	}
}
