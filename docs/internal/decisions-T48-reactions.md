# T48 decisions (LAUN-260): emoji reactions

A member can react with one emoji to an issue, a comment and a project update,
and remove their own reaction. This note lists the judgment calls. The wire
shapes are in `server/api/openapi.yaml`.

## Model

1. **One table, three targets.** Migration 0046 adds `reactions` (`id`,
   `org_id`, `user_id`, `emoji`, and exactly one of `issue_id`, `comment_id`,
   `project_update_id`; a CHECK says exactly one). Every reference is a
   composite `(org_id, x_id)` foreign key, so a reaction cannot point at another
   org's row. A partial unique index per target gives one reaction per (member,
   target, emoji). The down drops the table (every reaction is lost).
2. **Deletes cascade.** The target's delete removes its reactions (an issue, a
   comment and its replies, a project through its updates). The member is the
   `(org_id, user_id)` foreign key to `org_members`: a member who leaves the org,
   or a deleted agent (T47), takes their reactions with them. A comment on a
   document is a comment: it takes reactions through the comment routes.
3. **Validation is the T41 rule.** `normalizeReactionEmoji` calls
   `normalizeProjectEmoji` (one emoji sequence, at most 32 bytes, no control
   character) and refuses an empty value. No custom emoji. The database CHECK
   (1 to 32 bytes) is only the backstop.
4. **One stored form per emoji.** After the T41 check, the server removes every
   variation selector (U+FE0E text, U+FE0F emoji). So `❤`, `❤️` and `❤︎` are one
   reaction and use one place of the cap; a skin tone, a ZWJ sequence, a flag and
   a keycap keep their other code points (`1️⃣` is stored as `1` and U+20E3).
   The web shows the stored form with U+FE0F added after a text-default
   pictograph (and inside a keycap), so it draws as an emoji, and it compares by
   the stored form. The T41 project emoji keeps its selector; only reactions
   change.
5. **At most 20 different emoji on one target.** An add takes a transaction
   advisory lock on the target (`pg_advisory_xact_lock`), inserts, then counts the
   distinct emoji; over 20 is `400 validation_failed` and the rollback undoes the
   row. The lock makes the cap hold when two members add different new emoji at
   the same time. An emoji already on the target still takes more members. The
   count and the delete use one query per target kind, so each partial unique
   index serves its own.

## API

6. **Routes.** `POST` and `DELETE` on `/issues/{issue}/reactions`,
   `/comments/{comment}/reactions` and
   `/projects/{project}/updates/{update}/reactions`. A POST takes `{"emoji"}`
   and an `Idempotency-Key` (mounted after the scope check, as always); a DELETE
   takes `?emoji=` and no key (a repeat is a no-op). Both are write scope and
   answer `200` with the target's reaction groups. A repeated add, or removing a
   reaction that is not there, changes nothing and emits no event.
7. **Reads carry the groups.** `reactions` is on every `Comment` and
   `ProjectUpdate` (never null) and on `GET /issues/{issue}` (not on an issue
   list). A group is `{emoji, count, users}`: the users are who reacted, oldest
   first; groups are ordered by the first reaction. There is no separate GET
   route and no list endpoint.
8. **Team access (T20).** A reaction follows its target. The target is resolved
   with the caller's access first (an issue by reference, a comment with
   `GetComment`, a project update through its project): a hidden or other-org
   target is `404`, like a missing one. Users are org-wide, so a restricted member who reads
   a visible target sees every reactor, also one of a team they cannot see (a test
   checks). Every `reactions` query is tagged
   `-- scope: resolved`; every route has a `pathRule` in `teamrules.go`.

## Events and notifications

9. **Events.** `reaction.added` and `reaction.removed`, entity type `reaction`,
   the reaction id as the entity id, `events.Emit` as the LAST statement of the
   transaction. The payload is `{id, targetType, targetId, emoji}`: ids and the
   emoji, never text. The scope is the target's: an issue's team, a comment's
   issue or document, a project update's project (org when it has no team). The
   web refetches the issue, the comments and the project updates on either type.
10. **Nothing notifies.** The notify consumer reads the feed and ignores both
   types (`process` has no case for them, so they fall to `default`); no write
   path imports `internal/notify` (`TestNoWritePathImportsNotify`).
   `TestReactions_NoNotification` runs the consumer over reaction events and
   checks that it makes no notification, email or push. Chat services and
   personal webhooks never post a reaction (they post only the events they list).
11. **Backfill.** `TestBackfillCoversEveryType` lists both types as never placed:
    Emit always gave them a scope. After a down past 0038 and up again, a reaction
    event is legacy, which a restricted viewer never reads (fail closed).
12. **Move.** The `reactions` table is `ModeCopy` in `move.Registry`.

## Agents and MCP

13. **Agents may react.** An agent token with write scope can add and remove its
    own reaction through the same routes. It gets no notification (agents never do,
    T13). A reviewer-profile MCP client cannot (it is read only).
14. **One MCP tool, `react`.** `emoji` (required), one target (`issueId` or
    `issue`, `commentId`, or `project` with `projectUpdateId`), and `remove`
    (boolean). It calls the routes above; `get_issue` and `list_comments` already
    show the groups because they pass the REST body through. The tool golden
    changed by one tool.

## Web

15. **`ReactionBar`** (`web/src/ui/ReactionBar.tsx`) sits under the issue
    description, under each comment and under each project update. A pill per
    emoji with its count; yours is `aria-pressed` and a click removes it; the
    names of those who reacted are the button title and part of its label. "Add
    reaction" opens a small picker (eight quick emoji, and a field for any one
    emoji, checked with `looksLikeOneEmoji` before the call; a server refusal
    shows a fixed sentence). The picker takes focus when it opens; Escape or a pick returns focus to "Add
    reaction"; focus that leaves it, or a click outside, closes it. The "Other"
    field toggles like a pill (an emoji you used is taken off). The styles use
    colour tokens only, so every theme (T42) covers them; no existing element
    changed, so the Linear theme is pixel-identical elsewhere.
