# T53 decisions (LAUN-252): favorites

A member can favorite a project or a team. A favorite is a shortcut in the
sidebar. This note lists the judgment calls. The wire shapes are in
`server/api/openapi.yaml`. The owner accepted the plan (items 1 to 9) on
2026-11-18.

## Model

1. **What a favorite is.** A "board" is not an object in Launchpad: it is the
   layout of a team's or project's issues. So the first cut has two kinds:
   `project` and `team`. The favorite opens the page; the page shows the layout
   the person used last (T14 to T24 view preferences).
2. **One table.** Migration 0132 adds `favorites` (`id`, `org_id`, `user_id`,
   `kind`, `project_id`, `team_id`, `position`, `created_at`). A CHECK ties the
   kind to its one column. A partial unique index per kind gives one favorite per
   (member, target). Every reference is a composite `(org_id, x_id)` foreign key
   (`org_members`, `projects`, `teams`). A later kind (views LAUN-253, documents,
   cycles, initiatives LAUN-271) is a follow-up migration that widens the CHECK
   and adds a column. The down drops the table (every favorite is lost).
3. **Deletes cascade.** A deleted project or team removes its favorites. A member
   who leaves the org, or a deleted agent, takes theirs with them.
4. **No folders.** The list is flat. A folder is a follow-up ticket.
5. **Order.** `position` is the member's own manual order. A new favorite goes
   last (`max + 1`). `PUT /me/favorites/order` takes the ids first to last, and
   renumbers; an id the caller does not own, or a repeat, is `400`. Rows the
   caller cannot see (rule 8) keep their old order after the listed ones. A read
   orders by `position`, then `created_at`, never by id alone.
6. **Cap.** At most 50 per member and org. The 51st is `409 conflict`. A repeat
   of a favorite that already exists is a no-op at any count (`200`, the same
   row). The cap counts rows of hidden targets too, so a restricted member may
   get `409` below 50 visible favorites; the message names nothing. Writes of one member are serialised on the `org_members` row, so the
   cap and the position hold under concurrent requests.

## Rules

7. **Private rows, no event.** Like preferences and personal webhooks: only the
   owner reads or writes a row; no route emits an event; no route takes an
   `Idempotency-Key` (a repeat POST is a no-op by shape, a repeat DELETE is
   `404`); an agent token is `403` on every route (`refuseAgents`). The table is
   in the move bundle (`ModeCopy`).
8. **Hidden targets (T20).** The list joins the project (project rule, T20 #36)
   or the team (team rule) with the caller's access, so a favorite of a hidden
   target is left out and names nothing. The row stays: access loss deletes
   nothing, and the favorite comes back with the access. A POST of a hidden,
   unknown or other-org target is `400 validation_failed` with ONE message
   (`unknown project` or `unknown team`): the id is a body field, so the T20 body
   rule applies, not the path rule. (The plan said 404; the body rule of T20 and
   AGENTS.md wins, and Test B checks that hidden and made-up answer the same.)
   A DELETE or order of another member's row, or another org's, is `404` / `400`.
9. **Team rules.** `GET` is an own rule (filtered list); `POST` is a body rule
   (Test B samples for a hidden project and a hidden team); `PUT .../order` and
   `DELETE .../{favorite}` are none rules (the caller's own ids; the order
   answer is the filtered list).

## Web

10. **Where.** A star in the project header and the team issues header
    (`FavoriteStar`, `Alt+F` toggles it, matched on the physical key because
    Option+F types another character on a Mac). A Favorites section above Teams
    in the sidebar, hidden when empty, with an X on hover or focus. Drag a row to
    reorder; Alt+Shift+Up or Down on a row's link is the keyboard way. The
    command palette has an "Open favorite" group. The list key is under
    `['org', o]`, so the T20 `access` event refetches it.

## Order of migrations

Migration 0132 (first numbered 0051, then 0092). golang-migrate skips a version below the
database's current one, so the number must be above develop's head at merge. Develop ended at
0106 and open MRs held up to 0130 when this was numbered. If develop moves past 0132 first, renumber at merge.
