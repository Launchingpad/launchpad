# Decisions T71: project update edit and delete, overdue mark, copy (LAUN-280)

Status: built. Migration 0162 (renumbered from 0062, 0098, then 0143, when develop passed each; the number sits
above every open migration MR).

This note **amends T30 Part A point 1** ("No edit, no delete; a post is a
record"). The ticket asked for the change, so T30 gets this amendment and not
a stop. The decisions below were made by the builder (the project owner was
not asked) and go into the MR description.

## Edit and delete

1. **Edit is the author only.** `PATCH /projects/{project}/updates/{update}`,
   write scope, body `{health?, body?}` (one is required). Anyone else, an org
   admin and an agent that is not the author included, gets `403 forbidden`.
   An admin may not rewrite another person's words; an admin can delete them.
   There is no time window (the ticket named "N minutes" as an option; the
   "(edited)" mark is the honesty guard instead, so no clock rule is needed).
2. **Delete is the author, or an org admin with an admin-scoped token** (the
   comment rule, `DeleteComment`). `DELETE .../updates/{update}`, write scope,
   `204`, hard delete. The reactions of the update go with it (T48 #2 foreign
   key cascade; no `reaction.removed` events, as for a project delete). Anyone
   else is `403 forbidden`. A project that is hidden by team access (T20) or in
   another org, and an unknown update, are `404`; the project is checked first.
3. **`editedAt` and `editedHealthChanged`.** Migration 0162 adds
   `project_updates.edited_at timestamptz` (null: never edited) and
   `edited_health_changed boolean NOT NULL DEFAULT false` (set once an edit
   changed the health word, never cleared, so a later flip from off track to on
   track cannot hide behind a bare "(edited)"). `createdAt` and the list order do
   not change on an edit. An edit that changes nothing writes nothing and emits
   nothing. The web shows "edited <relative time>" (the full time in the title and
   in screen-reader text) and ", health changed" when the flag is set. The old
   text is not kept (no history). The down drops both columns (the edited text
   stays). There is no edit time window: the owner was not asked, and a window is
   easy to add (a check in `EditProjectUpdate` against `created_at`).
4. **No `Idempotency-Key`** on PATCH and DELETE (a repeat edit is a no-op, a
   repeat delete is `404`), as for comments.
5. **Events.** `project_update.updated` carries `{id, projectId, changes}`
   where `changes` lists `health` and/or `body` (names, never values);
   `project_update.deleted` carries `{id, projectId}`. Both have entity type
   `project_update`, the project's scope (any team, or org when it has none),
   and are the LAST statement of the transaction. A deleted update's event is
   placed by `projectId` in the backfill. Nothing notifies (the consumer ignores
   both); chat services and personal webhooks never post them. The web refetches
   the update list on either type.

## Overdue mark and filter

6. **`Project.updateOverdue`** (always present, computed, never stored): true
   when the project has a schedule, is not archived, completed or canceled,
   and no update was posted since the PREVIOUS due time (the rule the T30
   reminder job uses; the org time zone). A project with a schedule and no
   update at all is overdue from the first due time on, also right after the
   schedule was set (it does not wait for the next reminder). A change of the
   schedule or the zone moves the flag at once. It costs one grouped query per
   list page (only scheduled, open projects are asked). That a scheduled project
   with no update is overdue at once (before its first reminder) is DELIBERATE and
   differs from the reminder job, which waits for the next due time after a
   schedule is set; the owner is asked to confirm this in the MR notes.
7. **Filter.** `GET /projects?staleUpdates=true` keeps only overdue projects.
   The test needs the org zone and the last update, so the server reads keyset
   batches and filters in Go until the page is full (the cursor stays the
   normal projects cursor). The scan is bounded: at most `StaleScanBatches`
   (10) batches of `limit` projects per request. When the budget runs out the
   page holds what was kept so far (it may be empty) and `nextCursor` comes
   from the LAST SCANNED project, so the client continues; `nextCursor` is null
   only at the real end of the list. The web list does not use this parameter:
   it loads every page (its own cap) and filters on `updateOverdue` itself, so
   it needs no cursor follow-up. The web list filters on `updateOverdue` on the
   client like its other filters, with a "Stale updates" toggle (not
   remembered), and shows a "!" mark with the title "Update overdue" by the
   project name.

## Copy

8. **Copy as Markdown and copy link are web only.** The Markdown is
   `### <project>: <Health>`, an italic author and date line (the viewer's local
   date), then the body as written (nothing is escaped). The link is the project
   page with `#update-<id>`; each update has that element id. Once the updates
   have loaded (the query follows every page up to its cap of 20) the page
   scrolls to the element, focuses it and outlines it for 2.5 seconds (an
   outline, not colour alone; smooth scroll only without `prefers-reduced-motion`),
   and again on a hash change; a target that is not loaded is ignored quietly.
   No server route, no MCP tool.

## Web behaviour

9. **Archived project.** The web hides Edit (the server would allow it for the
   author) and shows Delete only to org admins, so a clean-up is possible. The
   composer is hidden as before.
10. **Focus.** Save and Cancel return the focus to Edit. The delete confirm
    opens with the focus on Keep, Escape closes it (focus back on Delete), and
    after a confirmed delete the focus goes to the next update, else the one
    before, else the section heading. The confirm says "This cannot be
    undone". The edit form says "Editing this update". Cancel with unsaved
    changes drops them without a confirm (kept simple).
11. **Nobody is notified of an edit or a delete** (the consumer ignores both
    events).

## Not done

- No MCP tool for edit or delete (the ticket did not ask for one).
- Comments on updates stay a separate question (the ticket says so).
