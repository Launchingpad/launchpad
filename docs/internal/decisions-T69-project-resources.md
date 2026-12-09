# T69: project resources (LAUN-276)

External links on a project: a design, a spec in another tool, a dashboard.
Documents already attach to a project through `projectId`; this adds only links.

The ticket fixed the shape (URL, label, order; http(s) only; length caps; plain
links with `rel=noopener noreferrer`; never fetched; API and MCP; ids-only
event). The choices below were open; each was decided on the builder's
recommendation and can be reversed in a follow-up.

## Decisions

1. **Table.** `project_resources` (migration 0163): `id`, `org_id`, `project_id`,
   `label`, `url`, `sort_order`, `created_by`, `created_at`, `updated_at`. The
   foreign key `(org_id, project_id)` to `projects` is composite and cascades,
   so a project delete removes its links and a row cannot sit in another org.
   `created_by` is a plain user FK that nulls on user delete (a link outlives its
   author). Merge order: develop was at 0162 and no open MR held a higher number, so this one is 0163 (it was 0060, then 0097, then 0142) and
   merges after them.
2. **No fetch.** The server stores the URL and never requests it. No preview, no
   favicon, no title lookup, no `netguard` call. A preview is LAUN-319 and must go
   through `internal/netguard` there.
3. **URL rule.** The link attachment rule (`validateLinkURL`): absolute `http` or
   `https`, a host, no user info (so a link cannot carry a password), no control
   character, at most 2048 bytes. On top of it (`validateResourceURL`): the
   hostname must not be empty (`http://:80/` fails), no whitespace anywhere, no
   invisible formatting character (see 4). `javascript:` in any case, a scheme
   with a newline, `data:`, `ftp:` and a scheme-less value are
   `400 validation_failed`. The URL is trimmed, not normalised or rewritten. A
   database CHECK backs the scheme and the length.
4. **Label rule.** Trimmed, 1 to 100 characters, valid UTF-8, no control
   character (Cc) and no invisible formatting character: unicode category Cf
   (bidi overrides and isolates U+202A to U+202E and U+2066 to U+2069, U+200E and
   U+200F, zero-width U+200B to U+200D and U+2060, the byte order mark U+FEFF, the
   soft hyphen) and the line and paragraph separators (Zl, Zp). A label such as
   "Design <RLO>gpj.exe" could otherwise mask where a link goes.
5. **Cap.** 20 per project. The create locks the project row, counts, then
   inserts, so two creates cannot pass the cap together. Over the cap is
   `409 conflict` (no new error code). Nobody can lower the cap by editing.
6. **Order.** `sort_order` is a dense integer from 0. A new link goes to the end.
   `PUT .../resources/order` takes `{ids}`, which must list every resource of the
   project exactly once (else `400`), and rewrites the order in one transaction.
   A PUT of the whole order is idempotent by shape, so it takes no
   `Idempotency-Key`; the create does. Lists read `ORDER BY sort_order,
   created_at, id`. A delete leaves a gap, which is harmless; the next reorder
   closes it.
7. **Who may change it.** Read scope lists. Write scope adds, edits, removes and
   reorders, for ANY member or agent who can see the project, not only the lead
   or an admin. This is a product call, comparable to posting a project update.
   There is no admin rule. A hidden or other-org project is
   `404` on every route (T20); a resource id of another project or org is `404`.
   A body never names another org's row, so there is no `400` case.
8. **Archived project.** The server does not refuse a write on an archived
   project (the project PATCH rules are unchanged). The web page hides the
   controls on an archived project, as it does for updates.
9. **Events.** `project_resource.created`, `.updated`, `.deleted` (entity type
   `project_resource`, payload `id` and `projectId`) and `project_resource.reordered`
   (entity type `project`, payload `projectId`). Never the label or the URL. Each
   is the LAST statement of its transaction and carries the project's scope
   (`projectEventScope`: its teams, org when it has none). Nothing notifies. The
   event backfill places them by the project (the payload `projectId`; a reorder's
   entity is the project), since a down and up of migration 0038 must restore them.
10. **List shape.** `GET` returns `{items, nextCursor}` with `nextCursor` always
    null: the cap makes paging pointless, and the shape matches every list.
11. **Move registry.** `project_resources` is `ModeCopy` in `internal/move`.
12. **Web.** A Resources section on the project page, under Milestones. A plain
    `<a target="_blank" rel="noopener noreferrer">`. Add and edit use one form;
    reorder uses Up and Down buttons (keyboard and screen reader friendly, no drag
    library); remove has no confirm (a link is cheap to add again). The change feed
    refetches the list. A busy button is `aria-disabled`, never `disabled`, so the
    focused button keeps focus; a click while busy is ignored. After a move focus
    stays on the moved row; after a remove it goes to the next row (else the
    previous, else the heading); after Edit it goes to the label field. A live
    region says "Moved <label> to position N of M". Button names hold the label,
    host and position. The error shows outside the form (the form is hidden at the
    cap) and clears when the next action starts. The PUT answer is written into
    the cache, and the mutation stays pending until the list is refetched.
13. **MCP.** Two tools: `list_project_resources` and `save_project_resource`
    (add, edit, `remove: true`, `order`). It follows the `save_*` pattern of the
    catalogue instead of one tool per verb.
14. **Initiatives.** The ticket says "the same for initiatives once they exist".
    They do not exist; nothing is built for them. A later migration can add a
    nullable `initiative_id` with a one-target CHECK, as T48 did for reactions.
15. **Link attachments are unchanged.** The stricter label and URL checks (4 and
    3) apply to project resources only. `validateLinkURL` and `hasControl`, shared
    with link attachments and filenames, were left as they were so no existing
    behaviour or test moves. Follow-up: give attachment titles and URLs the same
    invisible-character and empty-hostname checks.
