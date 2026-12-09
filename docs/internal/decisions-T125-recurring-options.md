# T125 decisions (LAUN-392): recurring issues, options and the web

This extends `decisions-T103-recurring-issues.md` (LAUN-263). Migration
`0198_recurring_issue_options` (renumbered from 0124; it follows
0197_recurring_issues). This work is stacked
on the branch of LAUN-263 (`claude/laun-263-recurring-issues-schedule-an-issue-from`),
which is not on develop yet. It follows the standing rule: where the ticket
asks, the recommended option is taken.

## What the ticket asked, and what was done

1. **A Repeat field in the create dialog.** A "Repeat" chip next to "More
   options" opens a popover (does not repeat, every N days, weeks or months,
   weekdays, time of day). Create makes the issue first, then a schedule FROM
   that issue (`POST .../recurring-issues` with `issue`), so the title,
   description, priority, estimate, assignee and labels are copied by the same
   server path as "Make recurring". The first copy comes at the next due time,
   so nothing doubles now. If the issue is made and the schedule is refused,
   the issue stays and an error toast (12 seconds) says the repeat "may not have
   been saved" (no Idempotency-Key on that call, so the outcome is unknown) and names "Make recurring" as the retry.
   "Create more" resets the repeat: a repeat belongs to one issue. A due date
   in the form becomes `dueInDays` when it is 0 to 365 days ahead.
2. **Edit in the web.** Each schedule in Settings, Teams, Recurring issues has
   an Edit button. The form edits title, repeat, weekdays, time, start date,
   due offset, labels and the wait option, and sends ONLY changed fields (so a
   title edit never moves the next due time). Description, priority, estimate
   and assignee stay API-only (the form would need pickers; follow-up).
3. **Labels.** A schedule has a label set (`recurring_issue_labels`, composite
   foreign keys to the schedule and to `labels`, cascade). `labels` in the body
   are names or ids, resolved like an issue's (an unknown or other-org label is
   `400`, never a copy). With `issue` and no `labels`, the source issue's labels
   are copied. At run time a label that is archived, deleted or no longer fits
   the team is dropped; the run goes on (it never fails or pauses a schedule).
4. **Templates.** NOT built. Templates (LAUN-255) are not on this branch; the
   schedule already owns its fields (T103 #1). "Pick a template" only fills
   those fields and waits for LAUN-255.
5. **Wait until done** (`waitForDone`). Linear waits for the previous issue's
   due date; this server waits for the previous issue to be DONE: while the
   last issue made is not `completed` or `canceled`, a due time makes nothing
   and the schedule moves on to its next due time (no catch-up when it is done
   later). A skip moves only `next_run_at`: `last_run_at` stays the time of the
   last issue made. A deleted last issue means "not waiting".
6. **Link to the last issue made** (`lastIssueId`, `lastIssueIdentifier`). The
   column has a composite foreign key with `ON DELETE SET NULL (last_issue_id)`
   (Postgres 15 or newer, as required). The job sets it in the run's
   transaction before the event, so `issue.created` stays the last statement.
   The identifier is team key plus number, read in one query per list. The
   answer names the issue only when that identifier resolves (same team): an
   issue moved to another team leaks neither id nor identifier.
7. **Per-org cap: 200 schedules** (`400 validation_failed`), next to the 50 per
   team. It is exact: a create takes a transaction-scoped advisory lock on the
   org (`LockOrgRecurring`) BEFORE the count. LOCK ORDER: the org advisory lock
   first, then the team row lock (`LockTeam`). No other path takes the org
   lock, so the order cannot deadlock; a PATCH, a DELETE and the job never take
   it. A test runs six concurrent creates at 198 of 200 and expects exactly two.
8. **Run time** (`runTime`, "HH:MM", default 00:01) in the team's time zone;
   stored as minutes after midnight. A schedule made before the migration keeps
   00:01. A change reschedules the next due time like any schedule change. A
   time that does not exist on a DST day moves by Go's `time.Date` rule.
9. **Weekday sets** (`weekdays`, ISO 1 Monday to 7 Sunday; weekly only, else
   `400`; empty means the weekday of the start date). Stored as a bit mask. A
   set is due on its weekdays in every N-th week, weeks counted Monday to Sunday
   from the week of the start date, and never before the start date.
   Switching a schedule away from weekly drops the set.

## MCP

10. **Tools `list_recurring_issues`, `save_recurring_issue`,
    `delete_recurring_issue`** call the REST routes only. The routes still
    refuse agents (`403`, T103 #4): a schedule runs with no one watching and an
    agent token must expire. So the tools work with a human token (a personal
    access token) and give an agent the same `403` text. The refusal was NOT
    relaxed. If agents should manage schedules, that needs its own decision
    (who owns a schedule that outlives the token). `weekdays` are given as
    `mon`..`sun` and sent as numbers. The goldens changed by additions only.

## Not built (follow-ups)

- Pick a template (LAUN-255).
- Edit of description, priority, estimate and assignee in the web form.
- A "skip next run" action; an "every weekday" shortcut (use the weekday set).
