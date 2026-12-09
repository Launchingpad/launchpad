# Decisions T47: edit and delete an agent (LAUN-334)

Settings, Agents gets two row actions: "Edit access" (the team access of the
agent) and "Delete". Extends `decisions-T10-agents.md` and
`decisions-T20-team-access.md`.

1. **Edit access reuses what exists.** The Agents page opens
   `TeamAccessDialog` (the Members page opens the same one) and calls
   `PUT /users/{user}/team-access` (T20 #48). Nothing changed on the server.
   The saved note shows on the Agents page. An agent is never an org admin,
   so the dry run, the open-issue choice and the webhook guard work as for a
   member.
2. **Route.** `DELETE /api/v1/orgs/{org}/agents/{user}` (`user` = id or
   username, like the team-access route). Admin scope; a web session needs the
   CSRF header as for any write. `204`, no body.
3. **Agents only, and a human is `404 not_found`.** A human, an unknown name
   and another org's user give the same answer, so the route never confirms
   that a human exists and never turns into a way to remove a person. (`400`
   would say "this user exists but is human".)
4. **An agent that is a member of another org is `409 conflict`.** The row
   is install-wide (`users`); the route would delete it in that org too.
   `POST /agents` never makes such an agent, so this is a guard only.
5. **No `Idempotency-Key`.** The route does not mount `s.idem`; a repeat is
   `404`, which is the true answer.
6. **What goes.** One `DELETE FROM users`. Every foreign key to `users` and
   `org_members` was read in `db/schema.sql`. CASCADE: `api_tokens` (the
   tokens), `org_members`, and through the membership `team_members`,
   `issue_subscriptions`, `team_follows`, notification settings, inbox rows
   (`notifications`, `notification_emails`), push devices, personal webhooks,
   git identities, view preferences; also `idempotency_keys`, `login_codes`,
   `user_preferences`. SET NULL: `issues.assignee_id` and `creator_id`,
   `comments.author_id`, `documents.creator_id`, `projects.lead_id`,
   `project_updates.author_id`, `attachments.creator_id`, `issue_activity`,
   `issue_state_changes`, `issue_relations`, `events` actors, notification
   actors, the `*_by` audit columns. No composite `(org_id, user_id)` FK is
   SET NULL (that would try to null `org_id`), so no migration was needed.
   `TestAgents_Delete` proves it with an agent that owns rows in these tables.
7. **Lock.** The transaction takes the team access lock (T20 #65) first, like
   the other member writes, and locks the member row. It does not run the
   webhook guard: removing a member cannot leave a restricted member beside
   an unmapped repository.
8. **No event.** There is no member event type (T10 #5), and the issues'
   assignee going to null is not an `issue.updated` (the FK does it). The web
   refetches after the call: members, tokens, issues, issue details, comments
   and projects (`useDeleteAgent`). Another open tab sees the change on its
   next refetch. Open event streams of the deleted agent end at their next
   page recheck.
9. **Audit line** `audit: agent deleted` with the org, the actor, the user id
   and the username. Never a token or any secret.
10. **Web confirm text** says: tokens are removed, issues and comments stay
    with no author or assignee, it cannot be undone. Cancel is the default
    focus. Errors: `403`, `404` and `409` have fixed texts.

## LAUN-417: rename and deactivate (PATCH)

11. **`PATCH /api/v1/orgs/{org}/agents/{user}`** (admin scope, JSON only, `200`
    with the `Member`). Body: `name` (trimmed, 1 to 200) and/or `active`
    (boolean); an absent field keeps its value, an empty body or an unknown
    field (`username`, `email`, `role`) is `400`. The target rules are the
    delete's (#3): a human, an unknown name and another org's user are `404`.
    An agent that is a member of another org is `409 conflict`, as in the
    delete (#4): the write is install-wide on the `users` row, so one org's
    admin must not rename or deactivate it for another org; nothing is
    written, no audit row. `POST /agents` never makes such an agent. No migration: `users.deactivated_at` exists (0001).
    - **Deactivate** sets `deactivated_at`; **reactivate** clears it. The auth
      check (`auth/middleware.go`, and `GetTokenAuthState` for streams) refuses
      every token of a deactivated user, so no token is usable while it is off.
      Tokens are NOT revoked: reactivation brings them back, and an admin who
      wants them gone revokes or deletes. Rows, team access and the membership
      stay; the lookups that skip deactivated users (delegate, assignee by
      name, recurring runs) already do.
    - **No event** (T10 #5, #8 above: there is no member event type). **No
      `Idempotency-Key`**: the PATCH sets a state, so a repeat is safe.
    - **Audit**: `agent.updated` in `audit_log` in the same transaction, subject
      the user id, detail one word (`renamed`, `deactivated`, `reactivated`,
      `changed` for a rename with a state change). A request that changes
      nothing is `200` and writes no row. Log line `audit: agent updated` has
      the ids, the username and the new deactivated flag, never a name or token.
    - **No MCP tool** (T47 deletes none; no agent-management MCP tool exists).
      The web needs no change for the call; the audit page has a label for
      `agent.updated`.
