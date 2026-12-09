# T131 decisions (LAUN-361): filter follow-ups

Follow-ups to T81 (LAUN-288). The owner's standing rule applied: where the ticket
left a choice open, the builder took the recommended option and lists it here.
The number T131 is the next free one in the open worktrees (T107 and T108 were
taken by LAUN-319 and LAUN-323 when this was written). Migration 0207.

## Added to cycle

1. **A recorded join time.** `issues.cycle_added_at timestamptz` (migration
   0207). It is NULL when the issue has no cycle.
2. **A trigger keeps it**, not each write path: `BEFORE INSERT OR UPDATE ON
   issues`. On INSERT with a cycle it keeps an explicit value and uses `now()`
   only when none is given (`COALESCE`), so a move import and a `pg_restore`
   carry the join times across. On UPDATE it sets `now()` when `cycle_id`
   changes to another cycle, NULL when it becomes NULL, and keeps the old value
   otherwise. An UPDATE cannot set the time itself. So the create, the update,
   the cycle rollover and the importer need no change. An unrelated update never
   moves it, and an `ON CONFLICT` re-import with the same cycle keeps the old
   value. A rollover to the next cycle counts as a new join (a new cycle).
3. **Older joins are unknown.** The migration does not backfill: a time is not
   guessed. Those rows are NULL, so `addedToCycleAt unset` matches them and
   every date operator does not. The importer gives a NEW issue the import time
   (no value on insert), and keeps the stored time on a re-import with the same
   cycle.
4. **The filter field** `addedToCycleAt` takes the date operators of T81 #6
   (`before`, `after`, `lastDays`, `month`, `quarter`, `set`, `unset`). It is
   not an API field of an issue: the column is read by the filter only, so no
   openapi schema or event changes. "Planned versus added after start" is the
   person's own rule: `addedToCycleAt after <cycle start>` with a `cycle` rule.

## Attachment links

5. **Two rules, `hasLink` and `hasFile`** (`is` true or false): an issue has an
   attachment of kind `link` or `file`. The sub-select carries `/* scope: team
   */` like `hasChangeRequest`; it reads no title, URL or name. `hasChangeRequest`
   is unchanged (merge request links).

## The list timeout

6. **15 seconds, for every issue list query** (`ListStatementTimeout`). The list
   runs in a read-only transaction with `SET LOCAL statement_timeout`, which ends
   with the transaction (nothing leaks to the pooled connection). SQLSTATE 57014
   answers `503 overloaded` with the text "the list took too long; narrow the
   filter and try again". No new error code (that would touch the `ErrorCode`
   enum of every open MR); `overloaded` already means "answered 503, try
   again". The text names no row. Other errors stay `500`.

## Value pickers in the web builder

7. **Chips plus one list, no new data call.** The Advanced dialog takes an
   optional `options` prop (by field name). The filter bar passes the lists it
   already loads: members (assignee, creator, with `me` and `none`), states,
   state kinds, teams (by key), products, projects (by id, with `none`), labels
   (by name, as T21 #4) and priorities. A field with no list keeps the comma
   text box (cycle, parent, milestone, text, numbers, dates). The filter value
   is the same as before: the picker only edits the draft text.
8. **Milestone by name is not built.** A name is not unique outside its project
   and the milestone list is per project; the builder still takes milestone ids.
   Left as a follow-up if wanted.
