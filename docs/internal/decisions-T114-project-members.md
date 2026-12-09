# T114 decisions (LAUN-357): project members (opt-in)

A project has a lead. It can now also have members: a named set of people. This
note lists the judgment calls the ticket left open. It builds on T73 (follow a
project) and does not change a T20 rule. The wire shapes are in
`server/api/openapi.yaml`. It follows LAUN-277 (T73, merged): migration
0201 needs the `project_follows` table of 0191.

## Model

1. **One table, no roles.** Migration 0201 adds `project_members` (`org_id`,
   `project_id`, `user_id`, `created_at`; primary key on all three ids). Both
   references are composite `(org_id, x_id)` foreign keys, to `projects` and to
   `org_members`, both `ON DELETE CASCADE`: a deleted project, or a member who
   leaves the org or is deleted (T47), takes the rows. There is one level, "member".
   No "can edit" level: a project is edited by any writer today, so a second
   level would grant nothing and would need a new permission. The lead stays the
   lead; it is not copied into the members.
2. **Membership grants no access.** Team access (T20) alone decides what a
   person sees. Every route resolves the project with the caller's own access
   first (a hidden or other-org project is `404`, like a missing one). A member
   can be added to a project whose teams they cannot see: the row exists, and
   they get nothing from it (the project is not in their lists, "my projects"
   does not show it, the follow is hidden at read time by T73, the consumer skips
   them). The member list is org-visible data like the user list, so a person who
   sees the project sees all its members. No visibility rule is weakened.
3. **Humans only.** An agent cannot be a member (`400`). Agents get no follows
   or notifications (T73) and a member is a person to inform.

## Who may change the set

4. **Org admin, the project lead, or the person themself.** An org admin or the
   lead adds or removes anyone; anyone who sees the project adds or removes
   themself (`user: "me"`). Any other change of another person is `403`. A
   project edit needs only write scope today, but a member list names people and
   drives follows, so changing another person is narrower than "any writer". An
   agent token follows the same rule (an agent has no admin role; it can be the
   lead only if a human made it so).

5a. **No username oracle.** For a caller who is not an org admin or the lead, a
   request that does not name themself (`me`, their own id or their own username)
   is `403` BEFORE the target is looked up, so a known and an unknown username
   answer the same, on add and on remove.
5b. **Archived projects take no member change.** Add and remove answer
   `409 conflict` ("the project is archived: restore it first", as an archived
   issue does), also from an org admin and also for leaving. Reading the list
   still works. The web hides the controls.
5c. **Deactivated people** are not listed (the list joins `users` with
   `deactivated_at IS NULL`); the row stays and returns if the person is
   reactivated.
5d. `project_member` is in the `Event.entityType` enum of `openapi.yaml`;
   `TestOpenAPIEventEntityTypesListed` fails when a non-test file emits an
   entityType the enum lacks.

## Default follow

5. **Adding follows; removing unfollows only what the membership made.**
   `project_follows.from_membership` (new column, default false) marks a follow
   the membership created. Adding a member inserts a follow with the T73 default
   choices when none exists (`ON CONFLICT DO NOTHING`; an existing follow keeps
   its choices and stays unmarked). Removing the member deletes the follow only
   if `from_membership` is still true. A `PUT` on the follow by the member
   (`UpsertProjectFollow`) clears the marker: the follow is then the member's own.
   An explicit unfollow deletes the row as before; the membership stays. The
   follow and the member row are written in one transaction, by the tracker
   (it writes the table through `dbq`; it does not import `internal/notify`).

## API

6. **Routes.** `GET /projects/{project}/members` (read), `POST` with
   `{"user": "<username or me>"}` (write, `Idempotency-Key` after the scope
   check) and `DELETE /projects/{project}/members/{user}` (write; `{user}` is a
   user id, a username or `me`). A new member answers `201`, a repeat `200`; a
   removal answers `204`, also for a person who is not a member or does not exist
   (so a username does not tell whether it exists). Each route has a `pathRule`
   in `teamrules.go` with a hidden-team sample.
7. **Events.** `project.member_added` and `project.member_removed`: entityType
   `project_member`, entityId the project id, payload `projectId` and `userId`
   only, scope the project's (any with its teams, org with none), the LAST
   statement of the transaction. A repeat and a removal of a non-member emit
   nothing. Nothing notifies (the consumer ignores both).
8. **Where members show.** The project page has a Members section (the list, add
   yourself or, for an admin or the lead, add anyone; remove). The project list
   has a "My projects" toggle: `GET /projects?member=<username|me>`. The project
   JSON does not change (no `members` field): the list is its own route.
9. **MCP.** `list_projects` takes `member`; `list_project_members` (read-only) and
   `save_project_member` (`project`, `user`, `remove`) are new tools. Both call REST.

## Known limits

- No cap on members per project; the list is one page.
- The member list shows every member of a project the caller sees, also a
  person who cannot see the project's teams (see #2).
