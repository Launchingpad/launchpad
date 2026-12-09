package mail

import (
	"os"
	"strings"
	"testing"
)

// The digest is pure: golden files pin it (LAUN-295). -update rewrites them.

func digestGolden(t *testing.T, name, got string) {
	t.Helper()
	path := "testdata/" + name
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Fatalf("%s differs:\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func sampleDigest() DigestInput {
	return DigestInput{
		Items: []DigestItem{
			{Kind: KindStateChange, Identifier: "ORB-3", Title: "Update <b>docs</b>", TeamKey: "ORB", URL: "https://launchpad.example.com/orbit/issue/ORB-3", Actor: "Bob", FromState: "Todo", ToState: "In Review"},
			{Kind: KindComment, Identifier: "ORB-2", Title: "A comment thread", TeamKey: "ORB", URL: "https://launchpad.example.com/orbit/issue/ORB-2", Actor: "Carol"},
			{Kind: KindAssigned, Identifier: "ORB-1", Title: "First issue", TeamKey: "ORB", URL: "https://launchpad.example.com/orbit/issue/ORB-1", Actor: "Alice"},
			{Kind: KindProjectUpdateDue, Project: "Apollo", URL: "https://launchpad.example.com/orbit/projects/p1"},
		},
		More: 2, NotEmailed: 1,
		SettingsURL:    "https://launchpad.example.com/orbit/settings/notifications",
		UnsubscribeURL: "https://launchpad.example.com/unsubscribe/TOKEN",
	}
}

func TestBuildDigestGolden(t *testing.T) {
	out, err := BuildDigest(sampleDigest())
	if err != nil {
		t.Fatal(err)
	}
	digestGolden(t, "digest.subject.golden", out.Subject+"\n")
	digestGolden(t, "digest.txt.golden", out.Text)
	digestGolden(t, "digest.html.golden", out.HTML)
}

func TestBuildDigestSections(t *testing.T) {
	out, _ := BuildDigest(sampleDigest())
	a := strings.Index(out.Text, "Needs your attention")
	b := strings.Index(out.Text, "Conversations")
	c := strings.Index(out.Text, "Updates\n")
	if !(a > 0 && a < b && b < c) {
		t.Fatalf("sections out of order:\n%s", out.Text)
	}
	// Within "Needs your attention" the assignment comes before the project reminder (input order).
	if strings.Index(out.Text, "First issue") > strings.Index(out.Text, "Apollo") {
		t.Fatalf("order:\n%s", out.Text)
	}
}

func TestBuildDigestNeverEmptyAndEscapes(t *testing.T) {
	if _, err := BuildDigest(DigestInput{}); err == nil {
		t.Fatal("an empty digest was built")
	}
	out, _ := BuildDigest(sampleDigest())
	if strings.Contains(out.HTML, "<b>docs</b>") || !strings.Contains(out.HTML, "&lt;b&gt;docs&lt;/b&gt;") {
		t.Fatalf("html is not escaped:\n%s", out.HTML)
	}
	one, _ := BuildDigest(DigestInput{Items: sampleDigest().Items[2:3], SettingsURL: "s", UnsubscribeURL: "u"})
	if one.Subject != "Your Launchpad digest: 1 update" {
		t.Fatalf("subject %q", one.Subject)
	}
	// A newline in a title never makes a new line of the body.
	nl, _ := BuildDigest(DigestInput{Items: []DigestItem{{Kind: KindAssigned, Identifier: "A-1", Title: "x\nBcc: evil", URL: "u"}}, SettingsURL: "s", UnsubscribeURL: "u"})
	if strings.Contains(nl.Text, "\nBcc:") {
		t.Fatalf("text:\n%s", nl.Text)
	}
}

func TestCapDigestKeepsNeedsAttentionAndCountsChanges(t *testing.T) {
	var items []DigestItem
	// 60 plain updates first in the input, then 3 mentions (one with 4 changes) and a comment.
	for range 60 {
		items = append(items, DigestItem{Kind: KindNewIssue, Identifier: "A-1", Title: "t", URL: "u"})
	}
	items = append(items,
		DigestItem{Kind: KindMention, Identifier: "B-1", Title: "m1", URL: "u", Count: 4},
		DigestItem{Kind: KindMention, Identifier: "B-2", Title: "m2", URL: "u"},
		DigestItem{Kind: KindAssigned, Identifier: "B-3", Title: "a", URL: "u"},
		DigestItem{Kind: KindComment, Identifier: "B-4", Title: "c", URL: "u", Count: 10})
	shown, more := CapDigest(items)
	if len(shown) != MaxDigestItems {
		t.Fatalf("shown %d", len(shown))
	}
	// 3 needs-attention items, then the comment, then 46 updates; 60-46 = 14 updates are left out.
	for i := range 3 {
		if DigestSection(shown[i].Kind) != 0 {
			t.Fatalf("item %d is %s", i, shown[i].Kind)
		}
	}
	if shown[3].Kind != KindComment || more != 14 {
		t.Fatalf("shown[3] %s, more %d, want comment and 14", shown[3].Kind, more)
	}
	out, err := BuildDigest(DigestInput{Items: shown, More: more, SettingsURL: "s", UnsubscribeURL: "u"})
	if err != nil {
		t.Fatal(err)
	}
	// changes: 4 + 1 + 1 + 10 + 46 shown + 14 more = 76
	if out.Subject != "Your Launchpad digest: 76 updates" {
		t.Fatalf("subject %q", out.Subject)
	}
	for _, want := range []string{"You were mentioned 4 times", "10 new comments", "And 14 more updates."} {
		if !strings.Contains(out.Text, want) {
			t.Errorf("text lacks %q", want)
		}
	}
}

func TestDigestCollapsedLines(t *testing.T) {
	got := digestLine(DigestItem{Kind: KindStateChange, Count: 3, FromState: "Todo", ToState: "Done"})
	if got != "State changed 3 times: Todo to Done" {
		t.Fatal(got)
	}
	if got := digestLine(DigestItem{Kind: KindAssigned, Count: 2}); got != "Assigned to you 2 times" {
		t.Fatal(got)
	}
	if got := digestLine(DigestItem{Kind: KindComment, Count: 1, Actor: "Bo"}); got != "New comment (Bo)" {
		t.Fatal(got)
	}
}

// A project_follow item (LAUN-402): the project name, an optional issue
// identifier and a fixed sentence; never a title. It sits in "Updates".
func TestBuildDigestProjectFollowGolden(t *testing.T) {
	out, err := BuildDigest(DigestInput{
		Items: []DigestItem{
			{Kind: KindProjectFollow, Project: "Apollo <i>", Identifier: "ORB-7", What: "issue_closed", StateType: "canceled", URL: "https://launchpad.example.com/orbit/issue/ORB-7"},
			{Kind: KindProjectFollow, Project: "Apollo <i>", What: "update", URL: "https://launchpad.example.com/orbit/projects/p1"},
			{Kind: KindProjectFollow, Project: "Apollo <i>", Identifier: "ORB-8", What: "new_issue", Count: 3, URL: "https://launchpad.example.com/orbit/issue/ORB-8"},
			{Kind: KindAssigned, Identifier: "ORB-1", Title: "First issue", TeamKey: "ORB", URL: "https://launchpad.example.com/orbit/issue/ORB-1", Actor: "Alice"},
		},
		SettingsURL:    "https://launchpad.example.com/orbit/settings/notifications",
		UnsubscribeURL: "https://launchpad.example.com/unsubscribe/TOKEN",
	})
	if err != nil {
		t.Fatal(err)
	}
	digestGolden(t, "digest_follow.txt.golden", out.Text)
	digestGolden(t, "digest_follow.html.golden", out.HTML)
	if DigestSection(KindProjectFollow) != 2 || strings.Contains(out.HTML, "<i>") {
		t.Fatalf("section or escaping:\n%s", out.HTML)
	}
}
