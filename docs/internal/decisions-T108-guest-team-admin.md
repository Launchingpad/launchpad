# T108 decisions (LAUN-323): guest role and per-team admin

The ticket asked whether T20 `selected` equals Linear's Guest, and if not, to write down the gap for a team-level admin.
No migration, no route, no API change.

## Guest

1. **`selected` is a guest.** A member (or agent) with `teamAccess: selected` sees only the ticked teams: their
   issues, comments, cycles, projects, files, events and notifications; a hidden row is `404` (T20 #10). That is
   Linear's Guest boundary. It is not a new role and not a new column.
2. **The one difference.** T20 #7 keeps org-level things visible to a guest: the member roster (names, usernames,
   roles; emails stay admin-only), org-wide labels (team labels follow team access, T20 #8), the org row and org-level documents (no parent). Linear limits what guests see of
   members. We keep T20 #7 (names appear on every comment and assignment; the assignee picker needs them).
   Hiding the roster would be a new visibility rule and a change to a decision record; it is not done here. If wanted,
   it is a separate ticket.
3. **Naming only.** The web access hint for "Selected teams" now starts with "Guest:". The radio labels, the members
   table cell and the API are unchanged. A whatsnew entry and one line in `docs/architecture.md` say it.

## Per-team admin: gap, not built

4. **The gap.** Every team settings write is `admin` scope, and `auth.RequireScope(admin)` demands the org `admin`
   role: `PATCH/DELETE /teams/{team}`, `PUT /teams/{team}/git-workflow`, workflow states, cycle settings, team
   automations. A person who may edit one team's settings but not the org's does not exist.
5. **Why it is not built.** A team admin needs a new per-team privilege on `team_members` (or a new column), and a
   new rule in `RequireScope`/`teamrules.go` that grants a write route to a non-admin. That changes T20 #2 and #3
   ("write rights stay with the token scope", "only org admins change access", admin routes need the org role) and
   adds a privilege-escalation surface (a team admin must not edit access, webhooks, chat services or other teams,
   and a PAT must not exceed its owner). This needs the owner's decision, so it is not built.
6. **If approved, the shape would be:** `team_members.role` (`member` | `admin`, default `member`); `RequireTeamAdmin`
   on the team settings routes only (states, git workflow, cycles, automations, team PATCH without key/delete),
   checking the target team in the same statement as the lookup (T20 #11); org admins still pass; access routes,
   team create/delete, integrations and chat services stay org-admin only; a `team.updated` event as today; new
   migration, openapi and teamrules entries, cross-team and cross-org tests.
