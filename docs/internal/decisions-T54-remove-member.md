# Decisions T54: remove a member (LAUN-332)

Settings, Members gets a "Remove" row action for a human member. Extends
`decisions-T47-agent-edit-delete.md` (agents), `decisions-T12-signups-invites.md`
(#24, the last platform admin) and `decisions-T20-team-access.md`.

1. **Route.** `DELETE /api/v1/orgs/{org}/users/{user}` (`user` = id or
   username). Admin scope; a web session needs the CSRF header. `204`, no
   body. Agent tokens fail the admin check (`403`).
2. **Membership first.** It removes the person from THIS org. An account is
   install-wide and may belong to other orgs, so the `users` row is deleted
   only when the removal leaves no membership (the person's last org). The
   email and username are then free again. A person in another org keeps the
   account, and a new invite re-adds them.
3. **Refusals.** `404 not_found` for an agent (it has its own route, T47), an
   unknown name and another org's user. `409 conflict` for the caller itself
   (no self-removal), a platform admin (remove the role first, T12 #24) and
   the org's last admin. Texts name nobody else.
4. **Lock.** The transaction takes the team access lock first (T20 #65), then
   re-reads the caller's own membership (gone: `404`; no longer admin: `403`),
   then locks the target's membership AND user row, so removals of one person
   from two orgs serialise (no ghost account) and a platform admin grant
   cannot slip in. Order: advisory guard, caller, target.
5. **Content stays.** In this org the person's issues (assignee, creator),
   comments, documents, project leads and updates, attachments, activity,
   state changes, relations, events and notification actors are set to null
   by explicit statements (a membership-only removal has no foreign key that
   does it). The web shows no name. Nothing is deleted or copied.
6. **Tokens.** Every token pinned to this org is revoked (`revoked_at`, the
   row stays as the record) in the transaction. Install-wide session tokens
   stay when the person is in another org (they grant nothing here without a
   membership); on the last org the user delete cascades them.
7. **Cascade.** The member foreign keys remove team access, subscriptions,
   follows, notification settings, inbox rows, push devices, personal
   webhooks, git identities (T34), view preferences and reactions. Invites and
   sign-up requests for the email are untouched.
8. **No event, no notification, no `Idempotency-Key`.** As T47 #8, #5: there
   is no member event type; a repeat is `404`. The web refetches members,
   tokens, issues, details, comments, inbox and projects (`useRemoveMember`).
9. **Audit line** `audit: member removed` with the org, the actor, the user id,
   the username and whether the account went. Never an email or a secret.
10. **No migration.** Every needed foreign key already exists.
11. **Web.** A "Remove" button per human row of the Members page for org
    admins, none on the caller's row or an agent row. The confirm text says
    tokens end, per-member data goes, the account goes with the last org,
    work stays with no author, and it cannot be undone. Cancel has focus.
    `403`, `404`, `409` and network errors have fixed texts.

## Change a member's role (LAUN-405)

12. **Route.** `PUT /api/v1/orgs/{org}/users/{user}/role`, body `{"role":
    "admin"|"member"}` (the only two roles, `org_members_role_check`; any other
    word is `400`). Admin scope, CSRF header for a web session. `200` with
    `{userId, username, role, teamAccess, changed}`. Agent tokens fail the
    admin check (`403`).
13. **Refusals.** `404 not_found` for an agent, an unknown name and another
    org's user (as #3). `409 conflict` when the change is a demotion of a
    platform admin (T12 #24 stays: remove the platform admin role first) or of
    the org's last admin. A caller MAY demote themself when another admin
    remains. A repeat is a `200` with `changed: false` and writes nothing, so
    there is no `Idempotency-Key`.
14. **Lock.** As #4: team access lock, the caller's membership re-read (gone
    `404`, no longer admin `403`), then the target's membership and user row
    locked, so two admins cannot demote each other to zero.
15. **Team access.** An admin always sees every team (T20 #2). A promotion sets
    `team_access = 'all'` and deletes the member's `team_members` rows. A
    demotion keeps `all`; an admin narrows it later with the team access route.
16. **Tokens.** No token changes. The `admin` scope is checked against the live
    org role on every request (`auth.RequireScope`), so a demoted person's
    admin-scope token gets `403` at once, and a PAT never exceeds its owner. A
    team-limited token (T67) stays limited after a promotion.
17. **No event, one audit row.** There is no member role event. The row
    `member.role_changed` (subject user, detail the new role word, via word)
    commits with the change (`audit.Write`, T89 #6); the log line holds ids and
    the role, never an email. No migration, no MCP tool, no web control (the
    Members page has no role control yet).
