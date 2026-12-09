# T73 decisions (LAUN-277): follow a project

A member can follow a project and choose what they hear about it: a new issue,
a completed or canceled issue, a new project update, a changed description. The
notifications reuse the T13 consumer. This note lists the judgment calls the
ticket left open. The wire shapes are in `server/api/openapi.yaml`.

## Model

1. **One private table.** Migration 0191 adds `project_follows`
   (`org_id`, `user_id`, `project_id`, four booleans, timestamps). Composite keys
   to `org_members` and `projects`, both `ON DELETE CASCADE`: a member who leaves
   or a deleted project takes the rows. It is a per-user private row: no event,
   as for `team_follows` (T13 #4). It is in the move registry (`ModeCopy`).
2. **Four choices per follow.** `newIssues`, `closedIssues`, `updates` default
   on; `descriptionChanges` defaults off (a description edit is the noisiest of
   the four). A `PUT` names the choices it changes; a choice left out keeps its
   value, and a new follow takes the defaults. The body is optional.
3. **Optional project members are NOT built, and LAUN-277 is NOT complete
   without them.** The ticket names them (opt-in, a member follows by default);
   its acceptance list does not. They need their own design (roles, who may add
   whom, access). They are filed as LAUN-357. The follow is the unit; a lead is
   not a follower by default.
4. **One setting event, no team level.** The new kind is `project_follow`: one
   row in `notification_settings` (email, inbox, push), global level only,
   because a project has no single team (like `project_update_due`). Default:
   inbox on, email off, push off (like `new_issue`). A team `PUT` naming it is
   `400`. The four choices are per follow, the channels are per kind.
5. **One notification kind, not four.** `notifications.kind = 'project_follow'`
   and `data.what` is `new_issue`, `issue_closed` (with `stateType`
   `completed` or `canceled`), `update` or `description`. A row is always about
   a project (`project_id` set). For an issue event it also sets `issue_id`, so
   the inbox and the mail check the issue's team as well as the project's teams,
   and an issue delete removes the row. The CHECKs: `project_follow` needs
   `project_id`; `issue_id` may be set only for it (and for nothing else with a
   project). `notification_emails` allows one or both ids.

## Consumer

6. **The consumer reads the change feed, nothing else.** `process` runs
   `processCore` (the T13 kinds) and then `processProjectFollows`. No write path
   imports `internal/notify` (`TestNoWritePathImportsNotify`). The follow code
   never poisons an event: what it cannot read it skips, because `processCore`
   may have written rows by then.
7. **Triggers.** `issue.created` in a project: new issue. `issue.updated` with
   `projectId` in `changes` (moved in): new issue; a move out gives nothing.
   `issue.updated` with `state` in `changes` and a `toStateId` of type
   `completed` or `canceled`: closed issue. `project_update.created`: update.
   `project.updated` with `description` in `changes`: description. The issue's
   project is read from the issue as it is when the consumer runs (the event
   payload has no project id).
8. **Who gets nothing.** The actor; an agent; a member who muted the issue
   (issue events); a member who cannot see the project (T20 #36) or, for an
   issue event, the issue's team (T20 #61); an archived project, issue or team;
   a follower whose choice for this kind is off; a person this event already
   notified (one notification per person per event, so an assignee who follows
   gets `assigned` only). A follow row is kept when access is lost (hidden at
   read time, T20 #51), not deleted.
9. **Send time.** The mail sender re-checks the project's visibility and, when
   the row names an issue, the issue's team: access lost gives `access_removed`
   (T20 #63). The inbox queries already filter both ids. Push is a bare wake as
   for every kind.
10. **Email.** The existing project mail path (`sendProjectGroup`) with a second
    template, `BuildProjectFollow`: fixed sentences built from the project name
    and, for an issue event, the issue identifier and a link. No issue title, no
    description or update text, no address. The group key separates a follow
    from a reminder. The unsubscribe link targets the `project_follow` event.
11. **Chat services and personal webhooks are not touched.** The ticket puts a
    per-project channel out of scope (T38: chat is per team).

## Known limits

- One notification per follower per fact, no digest: a bulk create of 50 issues
  is 50 inbox rows per follower (email is off by default; bulk create is LAUN-267).
- Fan-out cost: 10 000 followers of one project is 10 000 or more inserts per
  event, in the one consumer transaction. No cap is set; a cap that drops
  followers would silently lose notifications. Recorded, not limited.
- No per-user cap on follows; it is bounded by the projects the person sees.
- The consumer reads the project and the project of an issue as they are when
  it runs, not as at the event, so a late run can differ (see #7).
- A move into the project and a close in one update are two facts and make two
  rows (one per `what`), not one.

## API

12. `GET /me/project-follows` lists the caller's follows of projects the caller
    sees (a hidden project is not listed). `PUT /me/projects/{project}/follow`
    (200, the follow) and `DELETE` (204) are idempotent. A hidden, unknown or
    other-org project is `404`, never `403`. All three sit behind `refuseAgents`
    (an agent token is `403`), so they take every later rule of it. `s.idem` is
    mounted after the scope check; the routes are replay-safe by shape.
    Rules in `internal/api/teamrules.go` (ticket `LAUN-277`).

## Web

13. A Follow button on the project page opens, once following, a panel with the
    four checkboxes and Unfollow. Settings, Notifications lists the followed
    projects with the same four switches. The inbox line is fixed text per
    `what`. Both controls vanish when the server answers `403` (an agent token).

## Migration number

14. The migration is `0191` (first 0063, then 0095, then 0135): develop's head
    was 0190 and golang-migrate skips a lower number. Develop's migration 0177
    (LAUN-293) already put `project_follow` (and `reminder`, `change_request`)
    into `notifications_kind_check`, `notifications_kind_target` and
    `notifications_one_target`, so 0191 does not touch those three.
15. What 0191 changes: `notification_settings_event_check` gets
    `'project_follow'`, written from the LIVE constraint (a DO block that reads
    `pg_get_constraintdef`, only when the word is missing), so every kind
    another migration added stays and `change_request` is neither added nor
    removed. `notification_emails_one_target` becomes "at least one" of issue
    and project, because a follow of an issue event names both. The down
    removes only that: it deletes the `project_follow` settings rows, takes the
    word out of the settings list, deletes email rows that name two targets,
    restores "exactly one" and drops `project_follows`. Notification rows of
    the kind stay valid (0177 lists the kind). A LATER migration that rewrites
    these constraints MUST keep `project_follow`.
