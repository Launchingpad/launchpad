# T94: the Triage inbox (LAUN-281)

Addendum to `decisions-T19-triage.md`. T19 gave every team a `Triage` state
and nothing else. This note is the judgment calls for the page that works the
queue: accept, decline, mark as duplicate, snooze, and a count in the sidebar.
Code: `server/internal/tracker/triage.go`, `server/internal/api/triage.go`,
`server/db/queries/triage.sql`, migration 0183 (written as 0081, renumbered after
0182 shipped), `web/src/features/triage/`.

Migration 0183 also adds the `triage` kind to the `issue_activity_kind_check`
CHECK. It rebuilds the CHECK from the live definition (a DO block), not from a
fixed list, so another merge request that adds an activity kind before this
one lands keeps its kind. The down removes `triage` rows and the kind.

Words. The **triage snooze** here is a person's private "hide this Triage
issue for now". It is not the notification snooze of the notification inbox
(LAUN-317 and the inbox page): that one hides an inbox row. They share no
table, route or word in the UI. The page is called "Triage", never "Inbox".

## The actions

1. **One route for the three decisions.** `POST /issues/{issue}/triage` with
   `{"action": "accept" | "decline" | "duplicate", "comment"?, "duplicateOf"?,
   "version"?}`, answer `200` with the issue. One route is one team rule, one
   OpenAPI path and one MCP tool, and the three share their checks. Member
   (`write`) scope; `s.idem` is mounted AFTER the scope check (the answer holds
   no secret).
2. **Only an issue in a `triage`-type state, and not archived.** Any other
   state is `409 conflict` ("the issue is not in Triage"); an archived issue is
   `409` as in `PATCH` (restore it first). A hidden or other-org issue is
   `404`. A repeat of an action is therefore a `409`, not a second write.
3. **Accept** moves the issue to the team's default state. When the team's
   default is missing, archived or itself a Triage state (T19 #5: an admin may
   point it there), the target is the team's first `backlog`-type state by
   position, else its first `unstarted` one. No such state is `409`.
4. **Decline** moves it to the team's canceled state: the active state named
   "Canceled" (any case), else the first `canceled`-type state by position that
   is NOT named "Duplicate" (a decline never lands in Duplicate by position).
   None is `409`.
5. **The decline reason is the comment.** No fixed list of words and no new
   column: an optional `comment` (1 to 100000 characters, the comment rule) is
   posted as a normal comment on the issue by the person who acted, in the same
   transaction, BEFORE the move. It is a normal `comment.created`, so people
   who follow the issue are told through the existing consumer (no write path
   imports `internal/notify`). The activity row never holds the comment text.
   Accept and duplicate take the same optional comment.
6. **Duplicate** (`duplicateOf` is required: an identifier or id). The issue
   gets a `duplicate_of` relation to the target (the existing relation row and
   `relation.created` event) and moves to the team's state named "Duplicate",
   else to the first canceled state (the Duplicate state is not skipped here). The target must be visible to the caller
   (a hidden or other-org one is `400 validation_failed`, the body-reference
   rule), not the issue itself, not archived, and not itself a duplicate of
   another issue, and the issue itself must have no duplicates of its own
   (`400`, "name the original of its duplicates first"), so a chain A to B to C
   forms in neither order. A pair that already has a
   `duplicate_of` row either way is `409`. The target may be in another team.
7. **Nothing moves.** Comments, attachments, relations and followers stay on
   the duplicate. Reasons: nothing is deleted or rewritten, so a wrong merge
   is undone by hand (move the issue back, delete the relation); an attachment
   row owns its object key, and a copy would let one delete break the other;
   authorship and times of comments stay true; and moving followers needs a
   team-access check per person. The ticket asked to "decide how"; the
   decision is: link, close, keep. A carry-over option is a follow-up ticket.
8. **One transaction, the team's locks.** Order: the team rank lock (T14 #10),
   then the issue row lock (for a duplicate, BOTH rows, the issue and the
   original, in id order, so A to B and B to A cannot deadlock each other and
   the chain checks of #6 read rows nobody else can change), then the checks,
   the relation, the comment, the activity row, and last the state move
   (`updateIssueTx`, the body of `PATCH`, so the state history, the rank on top
   of the new column and the `issue.updated` event are the same). The last
   statement is that event. A deadlock with some other write is mapped by
   `database.InTx` to `503 overloaded` (retry), never `500`.
9. **Activity.** A new kind `triage`, `to = {"action": "accepted" | "declined"
   | "duplicate", "of": {id, identifier, title}}` (`of` only for a duplicate),
   source `api`, actor the caller. `of` is redacted like any snapshot that
   names an issue (T20 #43): a team-restricted viewer who cannot see the
   original reads `of: null` (the action stays); the web then says "marked the
   issue as a duplicate of another issue". The web timeline says "accepted the issue
   from Triage", "declined the issue" or "marked the issue as a duplicate of
   X".
10. **Who may triage.** Any caller with write scope who sees the team, human
    or agent. LAUN-282 routes intake to an agent that triages by MCP, so
    agents are not refused here. A read-only token is `403 insufficient_scope`.
11. **No new event types.** The state move is `issue.updated`
    (`changes` holds `state` and `sortOrder`), the comment `comment.created`,
    the link `relation.created`. Payloads are the existing ones: ids only.

## The triage snooze

12. **Per person, private.** Table `triage_snoozes` (migration 0183): one row
    per (member, issue), `snoozed_at`, `until` (nullable) and `until_activity`
    (bool); a CHECK needs one of the two. Composite foreign keys
    `(org_id, user_id)` to `org_members` and `(org_id, issue_id)` to `issues`,
    both `ON DELETE CASCADE`. Linear also snoozes per person. A shared team
    snooze would hide work from people who did not choose it.
13. **Routes.** `PUT /issues/{issue}/triage/snooze` with `{"until"?: time,
    "untilActivity"?: bool}`, answer `200` with the snooze; `DELETE` the same
    path, `204` (a repeat is `204`). A PUT replaces the row (it restarts
    `snoozed_at`). Both emit NO event and refuse agents with `403 forbidden`
    (`refuseAgentsWith`); the agent has no private rows. A hidden or other-org
    issue is `404`. The issue must be in a Triage-type state, else `409`.
    `until` must be in the future and at most 366 days ahead; a body with
    neither field is `400`. At most 500 snoozes per member and org (`400`).
14. **When a snooze is active.** `(until IS NULL OR until > now) AND
    (NOT until_activity OR no activity since snoozed_at)`. With both fields it
    ends at whichever comes first. Activity is any comment, or any
    `issue_activity` row, made after `snoozed_at` by someone other than the
    snoozer (a git event has no actor and counts). A reaction is not
    activity. Only an issue in a Triage state counts: a row of an issue that
    left Triage is ignored by the list and not counted toward the cap. The web
    sends `untilActivity` with every time option, so "whichever comes first" is
    true for all three choices. Nothing runs in the background: the list reads
    `until` against the service clock (`s.now()`, injected in tests);
    `snoozed_at` is the database clock.
15. **Cleanup.** Any state change that takes an issue out of a Triage state
    (a decision here, or a plain `PATCH`, one hook in `updateIssueTx`) deletes
    every person's snooze rows of that issue. A row that survives some other
    way is inert (see #14) and goes with the issue or the member. No sweep job.
16. **The list.** The page reads `GET /issues?team=KEY&stateType=triage
    &triageSnoozed=hide&orderBy=updatedAt`. `triageSnoozed` is new:
    `hide` leaves out the caller's active snoozes, `only` lists just those.
    An agent token with the parameter is `403`. The order is the usual
    `updatedAt` (newest first), so an activity that ended a snooze also brings
    the issue to the top; an issue woken by the clock returns in its place (a
    deliberate gap, a follow-up).

## The count and the rest

17. **Sidebar badge.** `GET /triage/counts` answers
    `{"items": [{"teamId", "count", "snoozed"}]}`, one row per visible team
    that has an open Triage issue: the non-archived issues in Triage-type
    states, `count` without the caller's active snoozes, `snoozed` with. Team
    access applies as for any list (a hidden team has no row). Read scope;
    an agent may read it (`snoozed` is 0). The web refetches it on any
    `issue.*` event and after a snooze or an action.
18. **No notification, no responsibility.** "Notify the people on triage duty"
    needs the duty list of LAUN-283 and is NOT built here. The consumer is
    unchanged.
19. **Not blocking the related tickets.** LAUN-283 (a team switch, required
    priority, duty): `triageResolve` is the one place an accept passes
    through, so a required-priority check is one `if` there; a switch only
    hides the page. LAUN-282 (rules): a rule calls the same helpers inside the
    move into Triage. LAUN-314 (suggestions): the row component takes extra
    content.
20. **Existing rules kept.** Triage issues stay out of the default lists and
    the saved "Backlog" view (T19 #11). No change to defaults (T19 #5).
21. **MCP.** One new tool, `triage_issue` (`issue`, `action`, `comment`,
    `duplicateOf`), calls the route. No snooze tool: it is private and agents
    are refused. `save_issue` is unchanged.
22. **Web.** Page `/:org/team/:team/triage`, link "Triage" under each team with
    the badge. Keys (when no text field has focus): `j`/`k` or the arrows move
    the row, `a` accept, `d` decline, `m` mark as duplicate (opens a picker),
    `s` snooze (a small menu: tomorrow, next week, until new activity), `Enter`
    opens the issue (shown in the page footer). Decline, duplicate and accept
    open a dialog with the optional comment. After an action the focus goes to
    the next row and a polite live region says "Accepted ORB-12. 5 left." A 409
    shows the server's own message (archived, no canceled state, not in Triage
    and a duplicate that exists are different problems).

## Not built (follow-ups)

- Carry over comments, attachments, relations and followers on a duplicate.
- Woken snoozes sorted to the top by the clock.
- Triage-duty notification, required priority, per-team switch (LAUN-283).
- Undo of a triage action.
