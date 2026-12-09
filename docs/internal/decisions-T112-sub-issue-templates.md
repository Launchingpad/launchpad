# T112 decisions (LAUN-360): sub-issue templates and "new from template" shortcut

Follow-up to T79 #18 (both items there are now built; T79 stays the record for
the rest). Stacked on LAUN-255 (MR !307). Migration 0172. Choices the ticket
left open are marked (choice).

## Model

1. **Link table `issue_template_subs`** (`org_id`, `template_id`,
   `sub_template_id`, `position`). A sub-issue template is a normal template:
   it keeps every T79 rule and its own CRUD. The link holds composite foreign
   keys on `org_id` for both ends, both `ON DELETE CASCADE`: deleting a sub
   template drops the link (the parent stays), deleting the parent drops its
   links. No self link (CHECK). The down drops the table (every link is
   lost; the templates stay). (choice: references, not embedded drafts, so
   one validation and one editor serve both.)
2. **Rules, kept by the service** (400 `validation_failed`): at most 10 subs
   per template; each sub is a template the writer sees, an org template or a
   template of the parent's team (an org parent lists org templates only);
   each sub has a non-empty title (a sub-issue needs one and the server never
   invents it); one level: a template that lists subs cannot be a sub and a
   sub cannot list subs. The list is a set with an order (duplicates are
   dropped, the first place wins). (choice) A race between two admins that
   break the one-level rule at the same moment is not locked across scopes;
   create ignores a sub that has subs of its own, so it cannot recurse.
3. **API.** `subTemplateIds` (ordered uuid array) on the template, on `POST`
   (optional) and on `PATCH` (absent stays, null or `[]` clears). Writes are
   admin scope as before. Another org's id is `400` in a body. An update that
   does not touch `subTemplateIds` does not re-check them. A template change
   emits the usual `issue_template.updated` (ids only); nothing new is emitted.

## Create

4. **`subIssueTemplateId` on `POST /issues`** is separate from `templateId`
   (choice): the web fills the form itself and omits `templateId` (T79 #14),
   so the sub-issue request needs its own field. The server never makes
   sub-issues on its own: no `subIssueTemplateId`, no sub-issues, so an API or
   MCP caller is never surprised. A template of another team, an unknown,
   hidden or other-org id is `400`, checked BEFORE anything is made.
5. **How the sub-issues are made** (choice): after the parent exists, one
   `CreateIssue` per listed template in order, with `parent` = the new issue,
   the sub template's title, and that template applied as `templateId` (so
   explicit fields do not exist and every template default applies, stale
   defaults dropped). Each is its own transaction and its own `issue.created`
   event, as if the caller made them. A sub-issue never gets sub-issues, and a request that sets `parent` together with
   `subIssueTemplateId` is `400 validation_failed` (it would make grandchildren; refused as
   the safer choice). A failure of one sub-issue after the checks (a race) leaves the parent and the
   other sub-issues, and the response is the parent (choice: atomic create
   would need a larger change in `CreateIssue`; the inputs are checked first,
   so a partial result needs a concurrent change). A sub whose title went empty
   or that was deleted since is skipped. The sub-issues do not take the
   parent's project, cycle or milestone. A failed sub-issue is logged with ids and counts only
   (`sub_issue_create_failed`: org, issue and template ids, failed and total); the response has
   no count field (choice: it would widen the `Issue` schema for a rare race).
   An `Idempotency-Key` replay returns the stored parent and makes no second set of
   sub-issues. The sub-issue creates run without the request's idempotency claim (the
   parent's transaction already marked it committed; a second mark would roll the
   sub-issue back). A crash between the parent and the sub-issues leaves a parent
   without them, and a replay does not add them (choice, same race as above).
6. **Web.** A template with subs shows "Also create N sub-issues" (a checkbox,
   on when the template is picked, off to skip); the request sends
   `subIssueTemplateId` only while it is on. Settings, Issue templates has a
   "Sub-issue templates" fieldset (ticks, in tick order) listing the valid
   candidates; a stale one shows as "Unavailable template" that can be
   unticked. The server text never reaches the screen (a fixed sentence).
7. **MCP.** `save_issue_template` takes `subTemplates` (names or ids, replaces
   the list); `save_issue` takes `subIssues` (boolean, create only, needs
   `template`) and sends both `templateId` and `subIssueTemplateId`. The tool
   count does not change.

## Shortcut

8. **Shift C** (key `C`) opens the New issue dialog with the Template picker
   open and NO default template applied (the person is choosing). The command
   palette has "New issue from template". It acts on the page's team as `c`
   does. With no template to pick the dialog is a plain one. The shortcut
   help lists it. `c` is unchanged. (choice: Shift C, no clash with any
   existing key.)

## Numbering

9. **No collision with the other stacked branches.** The base (T79) takes
   0171 and this change must apply after it, so it takes 0172 (renumbered from 0114, 0154). Decision record T111 belongs to
   LAUN-359 (no migration); this record is T112.
