# T135 decisions (LAUN-382): documents attach to initiatives

Follow-up of T100 (LAUN-302, document parents) after T99 (LAUN-271, initiatives).
A document may now belong to ONE initiative, as well as to a project, a team, an
issue or a cycle. Migration 0212. T100 #4 said this would come; this note is that
change.

## Model

1. **One column, the CHECK widened.** `documents.initiative_id` with a composite
   `(org_id, initiative_id)` foreign key to `initiatives (org_id, id)`, a partial
   index, and `documents_one_parent` now counts five parents (at most one). The
   down drops the column and restores the four-parent CHECK. Its comment says the
   link is lost and those documents become org-level (a document of a team-led
   initiative then becomes visible to the whole org): run it only where that is
   acceptable, as T100 #1.
2. **Wire.** `Document.initiativeId`; `initiativeId` on `POST /documents` and
   `PATCH /documents/{id}` (null clears; two parents after a change is `400`);
   `?initiative=` on the list.
3. **Initiative delete.** The foreign key is `NO ACTION`. `DELETE /initiatives/{id}`
   answers `409 conflict` ("move them to another parent first") while a document
   hangs on it, before the delete. SET NULL would publish a team-led initiative's
   document org-wide; CASCADE would delete text, which T99 #11 says an initiative
   delete never does. No new error code.

## Visibility (T20, T99 #12)

4. **The initiative decides.** A document with an initiative parent is visible when
   the initiative has no lead team, or the caller sees the lead team (the T99 #12
   rule, `initiativeScope`). It is read live, so a change of the lead team moves the
   document's visibility at once; stored events keep the scope they were emitted
   with. The rule is in `documentScope` (hand-written SQL), in the five sqlc queries
   that carry it (`GetDocument`, `GetDocumentBySlug`, `LockDocument`, `GetComment`,
   `GetCommentForUpdate`) and in the notification inbox queries that check a
   document row (nine copies in `notifications.sql`). Search and the T99 resource
   read call `documentScope`, so they follow with no edit.
5. **Hidden is 400 in a body or a query, 404 for the document.** A hidden or other-org
   initiative in `initiativeId` (POST, PATCH) or `?initiative=` is `400
   validation_failed`, like a made-up id (`InitiativeExists`). A hidden document is
   `404`.
6. **Org-level detach needs all teams** (T100 #16) now also covers a document that
   had an initiative parent. The rule is conservative: it applies to an initiative
   with no lead team too, although such a document was visible to everyone anyway.
7. **Consistency with T99 #23 (document resources).** An initiative resource may
   still point at ANY visible document; that pointer is unrelated to the parent. A
   document attached to an initiative is not listed as a resource automatically, and
   a resource does not make a document a child. Both reads call `documentScope`, so
   the same caller sees the same documents in both. A document whose parent is a
   hidden initiative is hidden in a resource list too.

## Events, notifications

8. **Events.** `document.created` carries `initiativeId` (ids only) next to the other
   parent ids; `document.updated` names `initiativeId` in `changes`. The scope is the
   initiative's lead team (`events.ScopeTeams`), org when it has none; a move
   between parents uses `eitherScope`. `BackfillDocumentProjects` and
   `GetDocumentParentSystem` return `initiative_team_id`.
9. **Document subscribers** (LAUN-395): the eligibility check resolves an initiative
   parent to its lead team like the other parents, or every active human member when
   it has none.

## Web

10. **Initiative page.** A Documents list (`DocumentList`, parent kind `initiative`)
    under Resources, with New document. The document page links back to the
    initiative.

## Not built

11. **No MCP tool change.** `save_document` and `list_documents` have no initiative
    parameter yet; a follow-up if wanted.
12. **No move bundle change**: `documents` is `ModeCopy`, the column travels with it.
13. **Known gap, pre-existing.** The document search `?team=` filter (`teamDoc` in
    `tracker/search.go`) ignores team, issue, cycle and initiative parents; it is a
    filter only, never a visibility rule (`documentScope` still applies). Follow-up.
