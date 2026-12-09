# T118 decisions (LAUN-314): triage suggestions, rule based

An issue can show hints: possible duplicates, labels and an assignee. The
hints come from fixed rules on the install. There is no model and no outside
service, and nothing leaves the install. A person accepts or dismisses each
hint; nothing is applied by itself. This note lists the judgment calls. The
wire shapes are in `server/api/openapi.yaml`. Code:
`server/internal/tracker/triage_suggestions.go`,
`server/db/queries/triage_suggestions.sql`, `server/internal/api/triage_suggestions.go`,
`web/src/features/triage/TriageSuggestions.tsx`, migration 0156.

The ticket also names team and project hints. They are NOT built: see #10.

## Model

1. **Computed on read, nothing stored for a hint.** `GET .../issues/{issue}/suggestions`
   runs the queries and answers `{duplicates, labels, assignees}`. The only
   stored rows are the decisions (#8). A hint therefore follows the data: a
   label that is added by hand, an assignee that is set, or a duplicate relation
   that is made removes the hint at the next read.

## The rules

2. **Duplicates: title likeness.** Both titles become sets of English lexemes
   (`to_tsvector('english', title)`: stop words and stems handled by Postgres).
   A candidate must match at least TWO lexemes of the title (`@@` with an OR of
   lexeme pairs, served by the GIN index `issues_title_fts_idx` from 0156; a
   one-lexeme title matches that one). See #13 for the bounds. The score is
   `shared / union` of the two sets, 0 to 1. A hint needs a score of at least
   **0.4** and at least **2 shared lexemes** (1 when the issue has one lexeme).
   Candidates of every state count (a done twin is a useful hint), archived
   issues and the issue itself do not, and an issue already tied by a
   `duplicate_of` relation (either direction) is left out. At most 5 hints,
   best score first, then newest. The English configuration is fixed: a title in
   another language still matches on exact words. An all-stop-word title has no
   lexeme and gets no hint, not an error.
3. **Labels and assignee: two sources.** (a) The top 10 similar issues of #2
   (same threshold). (b) The reporter's latest 20 issues in the same team
   (`creator_id`, not archived, not the issue itself). A value is suggested
   when it is on at least one similar issue, or when it is the reporter's habit:
   on at least 3 of the reporter's rows and on at least half of them. The
   reasons are the fixed words `similar` and `reporter`; `support` is the number
   of source issues. Labels: at most 5, ordered by similar support, then total,
   then name. A label already on the issue, an archived label, or a label of
   another team (a team label is usable on its own team only) is left out.
4. **Assignee: only for an unassigned issue, only a member who can take it.**
   At most 3, same order. The candidate must be an active, human, current
   member who sees the issue's team (an org admin, an `all` member, or a
   `team_members` row: the rule of `ListNotifyEligibleUsers`). Agents are not
   suggested.
5. **Fixed thresholds in Go constants** (`suggestMinScore` and the others), not
   settings. A change is a code change with a test; a setting can come when a
   team asks.

## Access (T20)

6. **Hidden is absent.** The issue is resolved with the caller's scope first (a
   hidden or other-org issue is `404`, the same as a missing one). The two
   source queries (`SuggestSimilarIssues`, `SuggestReporterIssues`) carry the
   `-- scope: team` predicate on the issue rows they read, so an issue of a team
   the caller cannot see is never a source: it is never named as a duplicate and
   never lends a label or an assignee. The label and assignee lookups
   (`resolved` and `system` tags, in `scope_optouts.golden`) only receive ids
   that came from those scoped rows. A hidden duplicate cannot be accepted: the
   accept checks the value against the hints the caller gets (#7). Cross-org
   rows are never matched (every query filters `org_id`; the decision table has
   composite `(org_id, x_id)` keys). Test B has samples of the three routes; a
   cross-org test covers them too.

## Accept and dismiss

7. **Accept applies through the normal write.** `POST .../suggestions/accept`
   with `{kind, value}` (`duplicate`: identifier or id; `label`: label id;
   `assignee`: user id). The value must be a hint the rules give now (checked on
   a fresh computation, including hints the caller dismissed earlier), else `400
   validation_failed`. A label is added with `UpdateIssue` (`addLabels`), an
   assignee set with `UpdateIssue`, a duplicate made with `CreateRelation`
   (`duplicateOf`). So it needs write scope, honors the same checks and emits
   the same events (`issue.updated`, `relation.created`) as the hand edit. It
   does not move the issue out of Triage and does not cancel the duplicate; the
   person does that. The route takes `Idempotency-Key`, mounted after the scope
   check. The answer is the open hints.
8. **Decisions are recorded per issue and member.** `triage_suggestion_decisions`
   (0156): `(issue_id, user_id, kind, value_id)` is the key; `decision` is
   `accepted` or `dismissed`; a later decision replaces the first. It lists no
   title, name or text. `POST .../suggestions/dismiss` hides the hint for the
   caller only; a repeat changes nothing. The table travels in a move bundle
   (`ModeCopy`).
9. **A dismissal is a private row and emits no event.** It changes no issue and
   no one else's view, like the other per-member private rows (AGENTS: "per-user
   private rows emit none"). Another member still sees the hint. The accept emits
   through the write it calls (#7).
10. **Not built: team and project hints.** The ticket's "no-AI first step" lists
    duplicates, labels and assignee. A team hint needs a rule that does not give
    wrong answers (a title does not say a team); a project hint is the same.
    Both wait for a real signal (for example the reporter's team history) or for
    the AI decision.
11. **No MCP tool, no notification.** Agents can call the routes with a token
    (read, accept and dismiss; the member FK holds for an agent, and a test
    pins it);
    a tool would change the pinned golden files for little gain in v1. Nothing
    notifies on a hint.
12. **Web.** The block `TriageSuggestions` shows on an issue page whose state
    type is `triage`, above the sub-issues, and draws nothing when there are no
    hints. It is its own component so the triage inbox page (LAUN-281) can mount
    it on a row (`<TriageSuggestions identifier=... />`). Reasons are shown in
    words ("on a similar issue", "in the reporter's recent issues"); a score as
    "75% alike".

13. **Bounded work.** The similar-issue query is the only costly one. (a) The
    GIN scan needs two lexemes of the title (an OR of pairs over the first 10
    lexemes), so a common word alone matches nothing. (b) The scan carries the
    org and the caller's team predicate. (c) Only the 500 most recently updated
    matches (`suggestCandidateCap`, `cand_cap`) are scored; an older twin past
    the cap is not found. (d) Each candidate title becomes lexemes once. (e) The
    query runs under a 1.5 s deadline (`suggestQueryTimeout`): on a timeout the
    hints that need it are left out (no duplicates; labels and assignee from the
    reporter only), never an error. A test pins the cap and the quoting of odd
    lexemes. The measure on 200k issues (3.85 s worst case before this change)
    was not repeated here; the reviewer's number should be re-taken.
14. **An accepted hint stays hidden for good.** Accepting records the decision
    and the value is then present on the issue (or related), so it is no hint.
    If the person removes the label later, the hint does NOT come back for that
    member (the row says accepted); dismissals stay too. There is no "restore
    hints" control in v1.
15. **Limits of the rules.** The lexemes are English: a title in another language
    matches on exact words only (no stems, no stop words). Short generic titles
    ("Fix login bug", "Update docs") share two common lexemes with many issues
    and can give weak duplicate hints; the score threshold and the person's
    accept are the guard. The hints are suggestions, never applied alone.
16. **Follow-up, needs owner confirmation.** Team and project hints (in the
    ticket text) were cut (#10). Whether to build them, and from which signal,
    is a decision for the owner; LAUN-314's acceptance should be read as met
    for duplicates, labels and assignee only until the owner agrees.

## Privacy

13. **No customer data leaves the install.** The rules are SQL on the install's
    own database. No log line holds a title, a name or a hint; the decision row
    holds ids only.

## Checks

`go test ./internal/api -run Suggestions` (integration lane): the title rule and
its thresholds, labels and assignee from similar issues and the reporter,
accept of each kind, dismiss privacy, no event on a dismissal, team access
(restricted member, a member who cannot see the team), cross-org, the scope
tags, the route rules and the OpenAPI match. Web: `triage/suggestions.test.tsx`.
