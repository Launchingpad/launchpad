package mail

import (
	"fmt"
	htmltemplate "html/template"
	"sort"
	"strings"
)

// The digest mail (LAUN-295, docs/internal/decisions-T97-email-digest-quiet-hours.md
// #14, #18, #19). One mail for the updates of many issues, in three sections
// by urgency. It holds the same data class as the single mail and no more:
// the identifier, the title, the actor's name, state names, a fixed sentence
// and a link. NEVER an excerpt. It is pure: golden files pin its output.

// MaxDigestItems is the most items a digest lists; the rest is one line.
const MaxDigestItems = 50

// DigestItem is one change in a digest.
type DigestItem struct {
	Kind       string
	Identifier string // issue identifier; empty for a project reminder
	Title      string // issue title
	TeamKey    string
	Project    string // project name, for a project reminder
	URL        string
	Actor      string
	FromState  string
	ToState    string
	// What and StateType describe a project_follow item (LAUN-402): new_issue,
	// issue_closed, update or description; completed or canceled. Identifier
	// is then the issue's identifier (no title), Project the project name.
	What      string
	StateType string
	// Count is how many changes of one kind on one issue this item stands for
	// (T97 #10). 0 or 1: one change. For a state change FromState is the first
	// and ToState the last.
	Count int
}

func (it DigestItem) n() int { return max(it.Count, 1) }

// DigestInput is everything a digest needs. Items are in the order to show
// within a section (the caller sorts by time).
type DigestInput struct {
	Items          []DigestItem
	SettingsURL    string
	UnsubscribeURL string
	// More is how many included updates are not listed (over MaxDigestItems).
	More int
	// NotEmailed is how many updates the rate cap kept out of earlier mails.
	NotEmailed int
}

// Section titles, in the order they are shown.
var digestSections = []string{"Needs your attention", "Conversations", "Updates"}

// DigestSection is the urgency section of a kind: 0 needs the person, 1 is a
// conversation, 2 is a plain update (and every kind added later).
func DigestSection(kind string) int {
	switch kind {
	case KindMention, KindAssigned, KindProjectUpdateDue:
		return 0
	case KindComment:
		return 1
	}
	return 2
}

func digestLine(it DigestItem) string {
	if it.Kind == KindProjectUpdateDue {
		return "A project update is due"
	}
	if it.Kind == KindProjectFollow && it.n() == 1 {
		sentence, _ := followSentence(ProjectFollowEvent{What: it.What, StateType: it.StateType}, Cut(OneLine(it.Project), MaxTitle))
		return sentence
	}
	if n := it.n(); n > 1 {
		switch it.Kind {
		case KindComment:
			return fmt.Sprintf("%d new comments", n)
		case KindMention:
			return fmt.Sprintf("You were mentioned %d times", n)
		case KindAssigned:
			return fmt.Sprintf("Assigned to you %d times", n)
		case KindStateChange:
			from, to := OneLine(it.FromState), OneLine(it.ToState)
			if from != "" && to != "" {
				return fmt.Sprintf("State changed %d times: %s to %s", n, from, to)
			}
			return fmt.Sprintf("State changed %d times", n)
		}
		return fmt.Sprintf("%d updates", n)
	}
	return line(Item{Kind: it.Kind, Actor: it.Actor, FromState: it.FromState, ToState: it.ToState}, OneLine(it.TeamKey))
}

func digestLabel(it DigestItem) string {
	if it.Kind == KindProjectFollow {
		l := Cut(OneLine(it.Project), MaxTitle)
		if it.Identifier != "" {
			l += " [" + OneLine(it.Identifier) + "]"
		}
		return l
	}
	if it.Kind == KindProjectUpdateDue {
		return Cut(OneLine(it.Project), MaxTitle)
	}
	return "[" + OneLine(it.Identifier) + "] " + Cut(OneLine(it.Title), MaxTitle)
}

// CapDigest cuts items to MaxDigestItems by section priority: the sort is by
// section first, so "Needs your attention" is never pushed into the "more"
// count by a lower section. more counts the changes (not items) left out.
func CapDigest(items []DigestItem) (shown []DigestItem, more int) {
	sorted := append([]DigestItem(nil), items...)
	sort.SliceStable(sorted, func(i, j int) bool { return DigestSection(sorted[i].Kind) < DigestSection(sorted[j].Kind) })
	if len(sorted) <= MaxDigestItems {
		return sorted, 0
	}
	for _, it := range sorted[MaxDigestItems:] {
		more += it.n()
	}
	return sorted[:MaxDigestItems], more
}

// BuildDigest renders the digest. It returns an error only for an input with
// no items: an empty digest is never sent (T97 #15).
func BuildDigest(in DigestInput) (Rendered, error) {
	if len(in.Items) == 0 {
		return Rendered{}, fmt.Errorf("mail: no items")
	}
	total := in.More
	for _, it := range in.Items {
		total += it.n()
	}
	subject := fmt.Sprintf("Your Launchpad digest: %d updates", total)
	if total == 1 {
		subject = "Your Launchpad digest: 1 update"
	}
	items := append([]DigestItem(nil), in.Items...)
	sort.SliceStable(items, func(i, j int) bool { return DigestSection(items[i].Kind) < DigestSection(items[j].Kind) })

	var tb, hb strings.Builder
	esc := htmltemplate.HTMLEscapeString
	tb.WriteString(subject + "\n")
	cur := -1
	open := false
	for _, it := range items {
		sec := DigestSection(it.Kind)
		if sec != cur {
			if open {
				hb.WriteString("</ul>\n")
			}
			cur, open = sec, true
			tb.WriteString("\n" + digestSections[sec] + "\n")
			hb.WriteString("<p><strong>" + esc(digestSections[sec]) + "</strong></p>\n<ul>\n")
		}
		label, sentence := digestLabel(it), digestLine(it)
		tb.WriteString("- " + label + ": " + sentence + "\n  " + it.URL + "\n")
		hb.WriteString("<li><a href=\"" + esc(it.URL) + "\">" + esc(label) + "</a>: " + esc(sentence) + "</li>\n")
	}
	if open {
		hb.WriteString("</ul>\n")
	}
	var more []string
	switch {
	case in.More == 1:
		more = append(more, "And 1 more update. See your inbox.")
	case in.More > 1:
		more = append(more, fmt.Sprintf("And %d more updates. See your inbox.", in.More))
	}
	switch {
	case in.NotEmailed == 1:
		more = append(more, "1 more update was not emailed. See your inbox.")
	case in.NotEmailed > 1:
		more = append(more, fmt.Sprintf("%d more updates were not emailed. See your inbox.", in.NotEmailed))
	}
	for _, m := range more {
		tb.WriteString("\n" + m + "\n")
		hb.WriteString("<p>" + esc(m) + "</p>\n")
	}
	const why = "You get this email because your delivery or quiet hours setting groups updates into a digest. The stop link turns off email only for the kinds of update listed here. Your digest and quiet hours settings stay."
	tb.WriteString("\n--\n" + why + "\nNotification settings: " + in.SettingsURL + "\nStop these kinds of email: " + in.UnsubscribeURL + "\n")
	hb.WriteString("<hr>\n<p style=\"color: #555; font-size: 12px;\">" + esc(why) + "<br>\n" +
		"<a href=\"" + esc(in.SettingsURL) + "\">Notification settings</a> &middot; " +
		"<a href=\"" + esc(in.UnsubscribeURL) + "\">Stop these kinds of email</a></p>\n")
	return Rendered{Subject: subject, Text: tb.String(), HTML: hb.String()}, nil
}
