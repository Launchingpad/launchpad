# Decisions T134: rename, recolour and delete an issue label (LAUN-406)

Status: built. The native apps list and create issue labels (`GET`/`POST
/labels`, T21) but could not change or remove one. Neither route existed in
`router.go` or in the spec, so this is new code, not a spec-only change.
Precedent: project labels (T28). Code: `tracker.UpdateLabel` / `DeleteLabel`
(`internal/tracker/catalog.go`), `db/queries/labels.sql` (`LockLabel`,
`UpdateLabel`, `DeleteLabel`), `internal/api/label_edit_integration_test.go`.
No migration.

1. **Routes.** `PATCH /orgs/{org}/labels/{label}` (200, the `Label` with its
   `issueCount`) and `DELETE /orgs/{org}/labels/{label}` (204).
2. **Fields.** `name`, `color`, `description`; absent is unchanged, `null` is
   `400 validation_failed`. The name and colour rules are the ones of
   `POST /labels` (one function, `validateLabelName`). The team of a label
   never changes (a `team` key in the body is `400 bad_request`, an unknown field), and the
   group (`parentId`) is not editable here: issue labels have no group UI or API.
3. **Scope: admin**, as for project labels (a catalogue). An agent or a
   non-admin token is `403 insufficient_scope`. Org admins see every team, so a
   team label of a team the caller cannot see cannot arise; the rule in
   `teamrules.go` is `adminRule()`. Another org's label, an unknown id and a
   malformed id are `404 not_found` (every query carries `org_id`; a
   cross-org test is in the integration file). An archived label is `404`
   (`LockLabel` skips it).
4. **Conflicts.** A name already used in the label's own scope (the org
   labels, or that team's labels, ignoring case) is `409 conflict`, from the
   T21 unique indexes. A team label and an org label may still share a name.
5. **Delete.** The foreign keys cascade the label off issues, issue templates,
   recurring schedules, project templates and triage rules. Labels grouped
   under it keep no group (`ON DELETE SET NULL`). The issues are NOT touched:
   no `issue.updated`, no `version` or `updated_at` change, as a project is not
   touched when a project label goes (T28). A client that caches issues
   refreshes on the `label.deleted` event (the web does).
6. **Events.** `label.updated` (`id`, `changes` field names, `teamId` for a
   team label; never a value or the name) and `label.deleted` (`id`, `teamId`
   for a team label; no name), entity type `label`, scope as `label.created`
   (org for an org label, the team for a team label), the LAST statement of the
   transaction. A no-op PATCH emits nothing. Backfill places both like
   `label.created`. Webhooks do not deliver them (like `label.created`).
7. **No MCP tool** (admin-only route, T2). No idempotency key (a repeat PATCH
   is a no-op, a repeat DELETE is `404`, as T28). No web screen in this ticket.
8. **Name matching and stale writes.** Saved views, dashboard widgets and
   advanced filters match labels by NAME (`tracker/issuefilter.go`), so a
   rename or delete makes them match nothing, silently. This is inherent and
   deliberate. A stale write cannot bring a deleted label back, because every
   issue write re-resolves its labels against live rows (`resolveLabels`); this
   is why delete needs no issue version bump (unlike LAUN-412 and LAUN-414). A
   write that resolved the label just before the delete and inserts after it
   hits the foreign key; `database.Retryable` maps any `_label_fk` violation
   (`goneFKs`) to `400 validation_failed` "the label no longer exists", never a 500.
