package notify_test

import (
	"encoding/json"
	"strings"
	"testing"

	"devops/internal/notify"
)

// Microsoft Teams (LAUN-317, decisions-T63): the URL forms are written from the
// Microsoft documentation (Workflows "When a Teams webhook request is received",
// and the retiring Office 365 connector), with fake ids and signatures.
func TestParseTeamsWebhook(t *testing.T) {
	for _, ok := range []string{
		"https://prod-12.westus.logic.azure.com:443/workflows/0123abcd/triggers/manual/paths/invoke?api-version=2016-06-01&sp=%2Ftriggers%2Fmanual%2Frun&sv=1.0&sig=FAKE",
		"https://prod-12.westus.logic.azure.com/workflows/0123abcd/triggers/manual/paths/invoke?sig=FAKE",
		"https://0123abcd.12.environment.api.powerplatform.com:443/powerautomate/automations/direct/workflows/0123abcd/triggers/manual/paths/invoke?api-version=1&sig=FAKE",
		"https://example.webhook.office.com/webhookb2/aaaa@bbbb/IncomingWebhook/cccc/dddd",
	} {
		if _, err := notify.ParseTeamsWebhook(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
		if _, err := notify.ParseChatWebhook(notify.ChatTeams, ok); err != nil {
			t.Errorf("ParseChatWebhook refused %q: %v", ok, err)
		}
	}
	for name, u := range map[string]string{
		"http":         "http://prod-1.westus.logic.azure.com/workflows/a/triggers/manual",
		"userinfo":     "https://u:p@prod-1.westus.logic.azure.com/workflows/a/b",
		"other host":   "https://chat.example.com/workflows/a/b",
		"suffix trick": "https://evil-logic.azure.com/workflows/a/b",
		"suffix tail":  "https://prod-1.logic.azure.com.evil.example/workflows/a/b",
		"bare suffix":  "https://logic.azure.com/workflows/a/b",
		"upper case":   "https://PROD-1.Logic.Azure.com/workflows/a/b",
		"port":         "https://prod-1.westus.logic.azure.com:8443/workflows/a/b",
		"wrong path":   "https://prod-1.westus.logic.azure.com/hooks/a/b",
		"empty path":   "https://prod-1.westus.logic.azure.com/workflows/",
		"office path":  "https://x.webhook.office.com/workflows/a",
		"fragment":     "https://prod-1.westus.logic.azure.com/workflows/a/b#x",
		"encoded path": "https://prod-1.westus.logic.azure.com/workflows/%61/b",
		"private ip":   "https://10.0.0.5/workflows/a/b",
		"slack":        "https://hooks.slack.com/services/T1/B1/abc",
		"empty":        "",
		"space":        "https://prod-1.westus.logic.azure.com/workflows/a b",
		"too long":     "https://prod-1.westus.logic.azure.com/workflows/" + strings.Repeat("a", 1100),
	} {
		if _, err := notify.ParseTeamsWebhook(u); err == nil {
			t.Errorf("%s: %q was accepted", name, u)
		} else if u != "" && strings.Contains(err.Error(), u) {
			t.Errorf("%s: the error repeats the value: %v", name, err)
		}
	}
	// The other kinds do not take a Teams URL, and Teams does not take theirs.
	teams := "https://prod-1.westus.logic.azure.com/workflows/a/triggers/manual?sig=FAKE"
	for _, k := range []string{notify.ChatSlack, notify.ChatDiscord, notify.ChatFluxer} {
		if _, err := notify.ParseChatWebhook(k, teams); err == nil {
			t.Errorf("%s accepted a Teams URL", k)
		}
	}
	if _, err := notify.ParseChatWebhook(notify.ChatTeams, "https://chat.example.com/hooks/abc"); err == nil {
		t.Error("teams accepted a custom URL")
	}
}

// The body is a message with one Adaptive Card attachment, one TextBlock: a
// fixed sentence, an identifier and a link, nothing else.
func TestChatBody_Teams(t *testing.T) {
	m := notify.ChatMessage{Event: notify.EventNewIssue, Identifier: "ORB-1", Link: "https://x.example/o/issue/ORB-1"}
	b, err := notify.ChatBodyForTest(notify.ChatTeams, m)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Type        string `json:"type"`
		Attachments []struct {
			ContentType string  `json:"contentType"`
			ContentURL  *string `json:"contentUrl"`
			Content     struct {
				Schema  string `json:"$schema"`
				Type    string `json:"type"`
				Version string `json:"version"`
				Body    []struct {
					Type string `json:"type"`
					Text string `json:"text"`
					Wrap bool   `json:"wrap"`
				} `json:"body"`
			} `json:"content"`
		} `json:"attachments"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	if v.Type != "message" || len(v.Attachments) != 1 {
		t.Fatalf("shape: %s", b)
	}
	a := v.Attachments[0]
	if a.ContentType != "application/vnd.microsoft.card.adaptive" || a.ContentURL != nil ||
		a.Content.Type != "AdaptiveCard" || a.Content.Version == "" || a.Content.Schema == "" ||
		len(a.Content.Body) != 1 || a.Content.Body[0].Type != "TextBlock" || !a.Content.Body[0].Wrap {
		t.Fatalf("card: %s", b)
	}
	if got, want := a.Content.Body[0].Text, `\[ORB-1\] New issue: [open in Launchpad](https://x.example/o/issue/ORB-1)`; got != want {
		t.Fatalf("text %q, want %q", got, want)
	}
	// The test message is the one fixed sentence.
	tb, _ := notify.ChatBodyForTest(notify.ChatTeams, notify.ChatMessage{Event: notify.EventTest})
	if !strings.Contains(string(tb), notify.ChatTestText) || strings.Contains(string(tb), "open in Launchpad") {
		t.Fatalf("test body %s", tb)
	}
}

// Markdown marks in an identifier or a state name are plain text, a "@" or a
// "://" in a name is broken, and the link cannot end early.
func TestChatText_TeamsEscaping(t *testing.T) {
	m := notify.ChatMessage{Event: notify.EventStateChange, Identifier: "A*_[x](y)", Link: "https://x.example/a(b)",
		FromState: "[click](https://evil.example) @everyone", ToState: "**Done**"}
	got := notify.ChatText(notify.ChatTeams, m)
	for _, bad := range []string{"[click](", "](https://evil", "**Done**", "A*_[x](y)", "a(b)"} {
		if strings.Contains(got, bad) {
			t.Errorf("text holds %q: %q", bad, got)
		}
	}
	if !strings.HasSuffix(got, "[open in Launchpad](https://x.example/a%28b%29)") || !strings.Contains(got, `\*\*Done\*\*`) {
		t.Errorf("text %q", got)
	}
}

// The state-name rules of T39 for Teams (the all-kinds loops in chat_unit_test.go
// skip it because its markdown marks differ): the same properties, its own
// escapes. A name cannot make a mention, a link, an emphasis or a break.
func TestChatText_TeamsStateNames(t *testing.T) {
	const link = "https://x.example.com/a"
	const z = "\u200b"
	wrap := func(from string) string {
		return `\[A-1\] Issue changed state: ` + from + ` → Done - [open in Launchpad](` + link + `)`
	}
	for _, c := range []struct{ name, want string }{
		{"@everyone", "@" + z + "everyone"},
		{"<@U123>", `\<@` + z + `U123\>`},
		{"<!channel>", `\<!channel\>`},
		{"`x`", "\\`x\\`"},
		{"*bold* _it_ ~s~", `\*bold\* \_it\_ \~s\~`},
		{"[a](https://evil.example.com)", `\[a\]\(https:` + z + `//evil.example.com\)`},
		{"# head | cell", `\# head \| cell`},
		{"line\nbreak\r\n", "line break"},
		{"http:*//evil.example.com/x", `http:\*//evil.example.com/x`},
		{"🚀 Ship it", "🚀 Ship it"},
		{"a\u202Eb\u202Ac", "abc"},
		{"in\u200Bvi\u200Dsi\u2060ble\ufeff", "invisible"},
	} {
		got := notify.ChatText(notify.ChatTeams, notify.ChatMessage{Event: notify.EventStateChange, Identifier: "A-1", Link: link,
			FromState: c.name, ToState: "Done"})
		if want := wrap(c.want); got != want {
			t.Errorf("%q:\n got  %q\n want %q", c.name, got, want)
		}
	}
	long := strings.Repeat("é", 500)
	got := notify.ChatText(notify.ChatTeams, notify.ChatMessage{Event: notify.EventStateChange, Identifier: "A-1", Link: link, FromState: long, ToState: "Done"})
	if want := wrap(strings.Repeat("é", notify.MaxStateNameRunes-1) + "…"); got != want {
		t.Errorf("long name: got %q want %q", got, want)
	}
	// A name that cleans to nothing counts as missing: the fixed sentence.
	got = notify.ChatText(notify.ChatTeams, notify.ChatMessage{Event: notify.EventStateChange, Identifier: "A-1", Link: link, FromState: "\u202E\u200B", ToState: "Done"})
	if strings.Contains(got, "→") {
		t.Errorf("empty name: %q", got)
	}
}
