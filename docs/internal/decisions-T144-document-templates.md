# T144 decisions (LAUN-383): document templates and links to headings

First slice of the LAUN-302 follow-up. A document template is named DATA: a
title and a body that the New document dialog starts from, and that
`POST /documents` applies to an empty body. Folders and @-links are NOT built
(see 12 and 13). The wire shapes are in `server/api/openapi.yaml`. Choices the
ticket left open are marked (choice). Migration 0216 (0215 is the head on
develop when this is written; renumber at merge if another migration lands
first: the up and down files, this note and `db/schema.sql`).

## Model

1. **One table.** `document_templates` (`org_id`, `team_id` NULL for an org
   template, `name` 1 to 100, `title` at most 255, `content` at most 20000
   characters). A deleted team deletes its templates (composite `(org_id,
   team_id)` foreign key, `ON DELETE CASCADE`, as T79 #1). The down drops the
   table and says every template is lost. (choice) No default flag, no labels, no
   parent, no sub-templates: a document has none of those fields, and a default
   would need a "which parent" rule that T100 does not give.
2. **Scope and names.** An org template is read by every member; a team
   template by the members who see its team. Names are unique per scope, ignoring
   case (`409 conflict`); the same name may exist in two scopes. A scope holds at
   most 50 templates (`400`), counted under one advisory lock per scope, so two
   concurrent creates cannot pass the cap together. (choice, as T79 #2)
3. **Content limit.** Template content is capped at 20000 characters, not the
   200000 of a document (`POST /documents`): the list returns the text of up to 50
   templates per scope. (choice)

## Create from a template

4. **`templateId` on `POST /documents`**, applied in `Service.CreateDocument`
   inside the create transaction, after the parent check. The template fills
   `content` only when the request leaves it empty (an explicit body always wins).
   The title is never taken on the server (choice, as T79 #8): the `title` of a
   template is the text the web dialog starts the title field with. An unknown,
   hidden or other-org template is `400 validation_failed`, as a made-up id. A
   template is not linked from the document: the document keeps its own text and
   a template delete changes no document. The applied text is checked like any
   other content (NUL, length) and is the first row of the document's history
   (T117).

## Access

5. **Members read, admin scope writes** (as T79 #5). POST, PATCH and DELETE are
   admin routes (an agent token with `admin` scope can write, as for labels; no
   `refuseAgents`: a template is data, never a permission). A template of a team
   the caller cannot see is not listed and is `404 not_found` by id; `?team=` names
   a team as the label list does (hidden or unknown: `404`). Another org's id is
   `404` in a path and `400` in a body (`templateId`, `team`). Every query has a
   `-- scope:` tag (`team` for list, get and lock; `admin` for the writes); the
   routes have rules in `teamrules.go` and Test B samples (`GET
   /document-templates`, `?team=`, the get, and `POST /documents templateId`),
   with a hidden team template as a mark.
6. **Lock order.** Create, update and delete take the scope advisory lock first,
   then the row lock (a peek read finds the scope), as T79 #16.

## Events and data

7. **Events** `document_template.created`, `.updated` and `.deleted` (entity type
   `document_template`), the LAST statement of the transaction. The payload holds
   the template id and its team id only (null for an org template): never the
   name, title or text. Scope: the team for a team template, org for an org
   template. Nothing notifies. The backfill treats them as always scoped, like
   the issue templates.
8. **Move.** `document_templates` is `ModeCopy` in `internal/move/registry.go`.

## Web

9. **Settings page** `Settings > Document templates` (admin only): the list by
   scope, a dialog to make and change one (scope on create only, name, title,
   content), delete with a confirm. Error sentences are fixed by status and code;
   no server text reaches the screen.
10. **Picker in the New document dialog:** a `Template` select, shown only when
    at least one template exists. On a team's page it lists that team's templates
    and the org's (`?team=`); elsewhere it lists every template the caller can
    read. The web fills the form itself and omits `templateId` (choice, as T79
    #14): a field is free while it is empty or still holds the template's text,
    so a typed title or body is never overwritten by another template or by "No
    template".
11. **Copy link to heading** (web only, no server change). On the document page
    every heading has an anchor id (`headingAnchors` in `lib/markdown.tsx`: lower
    case words joined by `-`, at most 60 characters, a repeat becomes `-2`, `-3`
    in document order, computed from the source so a repeated render gives the
    same ids) and a `#` button, visible on hover and on keyboard focus (always on
    touch), that copies this page's address with the anchor and shows a toast. A
    link with an anchor scrolls to the heading once the text is shown. Issue and
    comment markdown is unchanged: the anchors are on only where a caller passes
    `onCopyHeading`.

## Not built

12. **Folders.** T100 #10 decided a parent (project, team, issue, cycle,
    initiative) already organises a document, and Linear has none. A tree would
    add `parent_doc_id`, a depth rule, a move rule, and a decision on what a
    folder's visibility is when its children sit under different teams (T100 #5
    resolves ONE team per document). That is an owner decision, so it is not
    built here. The ticket says "decide if wanted".
13. **@-links and backlinks.** T100 #9: a stored backlink needs the editor
    (LAUN-290). A table of links with no editor to write them would have no
    writer, and parsing markdown on every save to fill it is a second source of
    truth. Not built; LAUN-290 comes first.
14. **MCP tools** for document templates are not added (no `list_document_templates`
    or `save_document_template`). The routes are admin scope and the API shape is
    final, so tools can follow without a migration. Add a read tool to the
    `readonly` profile through its `ReadOnly` flag and update the golden files
    when it is built.
15. **Document template from a document** ("save as template", as T142 does for
    projects) and a default template per team are follow-ups.
