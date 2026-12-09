# T100 decisions (LAUN-302): documents attach to a team, an issue or a cycle

A document may belong to ONE parent: a project (as before), a team, an issue or
a cycle. This note lists the judgment calls. The wire shapes are in
`server/api/openapi.yaml`. Migration 0188 (0054 to 0187 are
taken on develop).

## Model

1. **Three new nullable columns.** `documents.team_id`, `issue_id` and
   `cycle_id`, next to `project_id`. A CHECK `documents_one_parent` says at most
   one of the four is set (a document with none is org-level, as before). Each
   column is a composite `(org_id, x_id)` foreign key. A partial index per
   column serves the list filters. The down drops the columns and the CHECK
   (a team, issue or cycle link is lost; the documents stay, org-level, so
   run the down only on an install where this is acceptable: it makes a hidden
   document visible to the whole org).
2. **Parent deletes.** An issue delete cascades its documents (they were
   written about that issue, like its comments; `SET NULL` would publish them
   org-wide). A team and a cycle are never deleted while a document hangs on
   them: the foreign keys use `NO ACTION`, and the service answers
   `409 team_in_use` (a team: its own documents and its cycles' documents) or
   `409 cycle_in_use` (a cycle) before the delete, like the chat-service guard.
   A project delete still detaches (`SET NULL`, T3, T26).
3. **One parent in a request.** A create or a PATCH that leaves two parents set
   is `400 validation_failed`. To move a document from a project to a team a
   client sends `{"teamId": X, "projectId": null}`. No parent switches by
   itself.
4. **Initiatives are a follow-up.** The initiatives table (LAUN-271) is not on
   `develop`. Attaching to an initiative is a new migration (a fifth column and
   the same CHECK widened) after it lands.

## Visibility (T20)

5. **One team decides.** A document with a team, an issue or a cycle parent
   resolves to ONE team: the team itself, the issue's team, the cycle's team. A
   viewer sees the document when `all_teams` or that team is in the viewer's
   set. A project parent keeps the T20 #38 rule; no parent is org-level. The
   rule is in `documentScope` (hand-written SQL) and in the five sqlc queries
   that carry it (`GetDocument`, `GetDocumentBySlug`, `LockDocument`,
   `GetComment`, `GetCommentForUpdate`: a document comment follows its
   document). The team is read live LAUN-256 (!327, migration
   0080) moves an issue between teams: the document scope is read live, so the
   document follows the issue to the new team at once; events already stored keep
   the scope they were emitted with.
6. **A hidden parent in a body or a query is `400` unknown**, as a made-up id
   (`teamId`, `issueId`, `cycleId` in POST and PATCH; `?team=`, `?issue=`,
   `?cycle=` on the list). A hidden document is `404`.
7. **Events.** `document.created` and `document.updated` carry `teamId`,
   `issueId`, `cycleId` (ids only, null when unset) next to `projectId`; the
   scope is the resolved team (`events.ScopeTeams`), the project's teams for a
   project parent, org for none. An update that changes the parent emits for the
   readers before AND after (`eitherScope`). The backfill of legacy events reads
   the resolved team in `BackfillDocumentProjects`.
8. **Search.** The documents search (LAUN-291) calls `documentScope`; with this
   change it filters by the new rule with no edit, because the helper is the
   one place. A search that does not call it must add the same predicate.

## Not built (decided)

9. **@-links.** A link between documents and issues is a URL or an issue
   identifier in the markdown, as today. A stored backlink needs the editor
   (LAUN-290); no table is added now, so nothing blocks it.
10. **Folders.** Linear has none, and a parent already organises a document
    (team, project, issue, cycle). Not built. If wanted later: a `parent_doc_id`
    column on `documents` (a tree) fits next to these columns.
11. **Templates.** Not small (a table, CRUD routes, a picker): a follow-up
    ticket, like the issue templates of LAUN-255.
12. **History and inline comments (LAUN-303)** and the **rich editor
    (LAUN-290)** are not touched. The columns here do not conflict with a
    revisions table keyed by `(org_id, document_id)`.
13. **No web page yet.** The web app has no documents screen at all (documents
    are API and MCP only today), so this change adds none: it regenerates the
    API types and adds a what's-new line. Showing a team's, issue's and cycle's
    documents is a follow-up with the documents screen.
14. **Parent ids are ids.** `teamId`, `issueId` and `cycleId` take UUIDs (the
    list filters `?team=`, `?issue=`, `?cycle=` too). The MCP tools take a team
    key, name or id, an issue identifier or id, and a cycle id, and resolve them.
15. **Move bundle.** No new table: `documents` is already `ModeCopy`, and the
    new columns travel with it. No registry change is needed.
16. **Org-level detach needs all teams.** A PATCH that leaves a document with no
    parent, when it had a team, issue or cycle parent, is `403 forbidden`
    ("only a member who sees all teams can make a document org-level") unless the
    caller sees all teams (`all_teams`, which every org admin has). No new code,
    and the text names nothing hidden. A move between visible parents is
    allowed. A project parent keeps today's parity (T20 #38): a member who sees
    one team of a multi-team project may still detach its document; accepted.
17. **Merge order.** Migration 0188 must merge after the lower-numbered open MRs,
    or be renumbered at merge (the up and down files, this note and
    `db/schema.sql` too).
