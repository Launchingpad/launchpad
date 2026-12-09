# Decisions T66: milestones, delete, reorder, progress, group, filter, convert (LAUN-279)

Request: the Linear gap list of LAUN-279. The ticket left these choices open. The builder chose the
smallest safe option for each. Change any of them with a new record. No migration: every rule below
uses the tables as they are (`issues_milestone_fk` is `ON DELETE SET NULL (milestone_id)`).

## Delete and convert (server)

1. **`DELETE /milestones/{milestone}`: `204`, write scope.** The same scope as the milestone PATCH. It
   is not admin scope (T26, T27, T32 use admin for rows that hold data): a milestone is a planning
   label, its issues are kept, and a project lead who made it must be able to remove it. No
   `Idempotency-Key`: a repeat is `404`. A hidden, unknown or other-org milestone is `404` (T20 #38).
2. **Issues keep the project and lose the milestone.** The delete runs `DetachMilestoneIssues` first
   (LAUN-412): it clears `milestone_id` and bumps `version` and `updated_at` on every issue of the
   milestone, then the row goes (the foreign key stays as a backstop). Nothing else is removed. A
   PROJECT delete (T26 #3) now bumps the same way (LAUN-414, `DetachProjectIssues`).
3. **`POST /milestones/{milestone}/convert`: `201` with the new `Project`, write scope,
   `Idempotency-Key` after the scope check, no body.** It makes a project with the milestone's name,
   description and target date, the lead and the teams of the old project, and the default status
   (kind `planned`). Labels, logo, emoji and start date are not copied. Then every issue of the
   milestone (archived ones too) moves to the new project, loses the milestone, and gets
   `version + 1` and a new `updated_at`. The milestone is deleted. All in one transaction under the
   milestone row lock.
4. **Convert is refused unless the caller sees every team involved.** A caller with all-team access
   (an org admin, or a member set to `all`) converts as before. A restricted caller gets
   `400 validation_failed`, with ONE fixed text that names no team and no issue, when ANY of these
   holds: the project has a team the caller cannot see; the project has no team (the new project
   would be org-wide, T20 #39); or the milestone holds an issue of a team the caller cannot see
   (`CountMilestoneIssuesOutsideTeams`, archived issues included). Reason: convert writes every issue
   of the milestone, and a restricted member could never PATCH a hidden issue (it is `404`). Convert
   also copies ALL the project's teams, so with this rule no hidden team is ever added to a project
   the caller sees. The check runs in the same transaction, after `LockMilestone` and before the move.
   The lock makes it exact: a concurrent issue create or PATCH into this milestone share-locks the
   milestone row for its foreign key, so it waits, and then fails (see #18); no hidden issue can
   enter between the count and the move. Nothing is changed on a refusal.
5. **Events, ids and the name only, never an issue count** (a count would include issues of hidden
   teams, T20 #37). Delete: `milestone.deleted` `{id, projectId, name}`. Convert: `project.created`
   (as `POST /projects`), then `milestone.converted` `{id, projectId, newProjectId, name}`, the LAST
   statement. Both milestone events carry the project's team scope (as `milestone.updated`); the
   backfill reads the project from the payload when the row is gone. The moved issues emit no
   `issue.updated` (as the issues of a deleted project emit none): the web refetches on the milestone
   event.

## Reorder, progress

6. **No reorder route.** `PATCH /milestones/{id}` already takes `sortOrder`. The web numbers the whole
   list 1000, 2000, ... after a move and sends a PATCH for each milestone whose number changed (a
   `sortOrder` of 0 for every new milestone makes a midpoint useless). Each is a `milestone.updated`
   with `"sortOrder"` in `changes`. The list order is `sortOrder`, then `createdAt`, then id. A
   keyboard user moves a row with the Up and Down buttons; a pointer user drags the handle.
7. **`Milestone.issueCounts`**, the shape of `Project.issueCounts` (total, scope, done, started,
   canceled; archived issues out, canceled out of scope, only issues of teams the caller sees). One
   grouped query for a page (`MilestoneIssueCounts`, scope `team`).
8. **Status and "current" are computed in the web.** Complete: scope above 0 and done equals scope.
   Started: any issue done or started. Else not started. The current milestone is the first one in
   list order that is not complete (none when all are complete). The glyph is the shared status icon
   (type `unstarted`, `started`, `completed`), so the Paper and Terminal looks draw their own; the
   Linear look uses the default workflow colours. No new colour token.

## Filter, group, suggest

9. **`GET /issues?milestone=<id>|none`.** An id only (milestone names repeat across projects). A value
   that is neither an id nor `none` is `400 validation_failed`. The id of a milestone the caller
   cannot see, of another org or of none is the SAME empty list (as `project`, T20 #40). `none`
   counts a milestone of a hidden project as none, as the redacted `milestoneId` does.
10. **Project page only.** The project page gets a Milestone filter chip and a Group select (Status or
    Milestone) for the list; the board's Group select gains Milestone. Elsewhere the milestone group
    falls back to Status. `?milestone=` in the address filters, so an issue's "Open project filtered
    by this milestone" link and a milestone row's "Issues" link are plain links. A milestone group
    on the board has no drag (as project and label): the card's own page changes the milestone. In
    the list, empty milestone groups are not shown, and the manual drag is off (it moves by state).
11. **The group is not saved on the server.** `user_view_preferences.group_by` has a CHECK without
    `milestone` (migration 0025). A migration for one word was not worth it, so the web keeps the
    milestone group on this device and sends `state` to the server.
12. **Suggest the milestone.** The Create issue dialog shows a Milestone chip once a project with
    milestones is chosen and pre-selects the current milestone. The person can change it or clear it;
    once they choose, the suggestion stops. The issue page has a Milestone picker next to Project.

## Other

13. **MCP is not changed** (another MR edits `internal/mcp`). The REST routes are ready for it:
    `DELETE /milestones/{id}`, `POST /milestones/{id}/convert`, `milestone` in `GET /issues`, and
    `issueCounts` in the milestone answers.
14. **Team access (T20).** Both new routes carry rules in `teamrules.go` (`pathRule`, `5`, enforced)
    and samples; `milestone` is a filter of the `GET /issues` rule. Cross-org: `404` on the paths,
    the empty list on the filter.

## Fix round (review of f4c3405e)

15. **Write scope stays for delete and convert.** Reasons: PATCH on a milestone is write scope, so a
    write token can already rename it or empty it by moving issues; the issues are never deleted; the
    convert guard (#4) stops a restricted caller from touching rows it cannot see; and delete,
    convert and project create are one kind of planning change. An admin-only rule would stop a
    project lead from tidying their own plan.
16. **No undo.** A delete or convert is not reversible in the API. The web dialogs say what happens
    first. (A project delete is the same; "Recently deleted" is LAUN-258.)
17. **An empty milestone is "not started"** (scope 0 is never "complete"), so it can be the current
    milestone, and a milestone with only canceled issues is not complete either.
18. **A writer that loses a race with a delete or convert is a clean `400` (a body reference) or
    `404` (a path), never `500`.** `issues_milestone_fk` is in `database.goneFKs`. The tests force the
    loss (`TestMilestone_LostRaceIsClean`) and race the writers against both routes.
19. **Web.** While a reorder is saving, the rows cannot be dragged and the Up and Down buttons are off.
    A reorder is a series of PATCHes, so on a failure the page says "The order may be partial" and
    refetches the real order.
