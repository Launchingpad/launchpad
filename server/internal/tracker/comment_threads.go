package tracker

import (
	"context"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/httpx"
)

// Make an issue or sub-issue from a comment (LAUN-261,
// decisions-T60-comment-threads.md). Resolving a thread is ResolveComment in
// document_versions.go (T117).

// FromCommentInput is the POST /comments/{comment}/issues body. Title and
// Description replace the generated ones when set.
type FromCommentInput struct {
	AsSubIssue  bool    `json:"asSubIssue"`
	Title       *string `json:"title"`
	Description *string `json:"description"`
}

const fromCommentTitleRunes = 120

// titleMarker is a Markdown line marker: a heading (#), a quote (>), a list
// bullet or a number. Only a marker (a heading, bullet or number needs a space
// after it) is dropped from a title: "+1 for this", "#123 broke" and
// "**Bold** start" keep their first characters.
var titleMarker = regexp.MustCompile(`^(?:#{1,6}[ \t]+|>[ \t]*|(?:[-*+]|\d+[.)])[ \t]+)+`)

// imageOnly matches a line that is only a Markdown image.
var imageOnly = regexp.MustCompile(`^!\[[^\]]*\]\([^)]*\)$`)

// commentTitle is the first line of a comment that has text, with its Markdown
// line marker dropped, at most 120 characters (cut on a rune boundary, never
// after a dangling joiner or selector). An image-only or code-fence line is
// skipped; fallback is used when no line is left.
func commentTitle(body, fallback string) string {
	for _, line := range strings.Split(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n"), "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimSpace(titleMarker.ReplaceAllString(line, ""))
		if line == "" || strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") || imageOnly.MatchString(line) {
			continue
		}
		if r := []rune(line); len(r) > fromCommentTitleRunes {
			r = r[:fromCommentTitleRunes-1]
			for len(r) > 0 && (r[len(r)-1] == 0x200D || unicode.Is(unicode.Mn, r[len(r)-1]) || unicode.Is(unicode.Me, r[len(r)-1])) {
				r = r[:len(r)-1] // a joiner or mark with no base left behind it
			}
			line = strings.TrimSpace(string(r)) + "…"
		}
		return line
	}
	return fallback
}

// quoteBody makes body a Markdown blockquote of at most max runes (an ellipsis
// line ends a cut one). Every line break form (\n, \r\n, \r) starts a quoted line.
func quoteBody(body string, max int) string {
	body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight("> "+l, " ")
	}
	out := strings.Join(lines, "\n")
	if r := []rune(out); len(r) > max {
		out = strings.TrimRight(string(r[:max-4]), " \n") + "\n> …"
	}
	return out
}

// CreateIssueFromComment makes an issue (or, with AsSubIssue, a sub-issue of
// the comment's issue) from a comment on an issue. The new issue is in the
// comment's team and project, has no assignee or labels, quotes the comment,
// links back to it and keeps source_comment_id. The comment is not changed
// (T60 #6, #7). A comment on a document is 400.
func (s *Service) CreateIssueFromComment(ctx context.Context, org *auth.Org, p *auth.Principal, commentID uuid.UUID, in FromCommentInput) (Issue, error) {
	scopeAll, scopeIDs := org.Access.Args()
	cm, err := s.q.GetComment(ctx, dbq.GetCommentParams{OrgID: org.ID, ID: commentID, AllTeams: scopeAll, TeamIds: scopeIDs})
	if err != nil {
		return Issue{}, notFound(err, "comment")
	}
	if cm.IssueID == nil {
		return Issue{}, httpx.Invalid("only a comment on an issue can become an issue")
	}
	src, err := s.getIssueByID(ctx, org, p, *cm.IssueID, Includes{})
	if err != nil {
		return Issue{}, err
	}
	who := ""
	if cm.AuthorID != nil {
		if rows, err := s.q.GetUserRefs(ctx, []uuid.UUID{*cm.AuthorID}); err == nil && len(rows) > 0 {
			// No "@": the notify consumer reads the description of issue.created for
			// mentions and this line is not quoted, so "@name" would notify the
			// comment's author (decisions-T60 #5).
			who = " by " + rows[0].Username
		}
	}
	link := "/" + org.Slug + "/issue/" + src.Identifier + "#comment-" + cm.ID.String()
	if base := strings.TrimRight(s.publicBaseURL, "/"); base != "" {
		link = base + link
	}
	title := commentTitle(cm.Body, "Comment on "+src.Identifier)
	if in.Title != nil {
		title = *in.Title
	}
	footer := "\n\nFrom [a comment" + who + " on " + src.Identifier + "](" + link + ")"
	desc := quoteBody(cm.Body, maxDescriptionRunes-utf8.RuneCountInString(footer)) + footer
	if in.Description != nil {
		desc = *in.Description
	}
	ci := CreateIssueInput{Team: src.Team.Key, Title: title, Description: desc, ProjectID: src.ProjectID, sourceCommentID: &cm.ID}
	if in.AsSubIssue {
		ci.Parent = src.Identifier
	}
	return s.CreateIssue(ctx, org, p, ci)
}
