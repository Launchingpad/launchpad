# Decisions T140: Pulse follow-ups (LAUN-367)

Status: built (a slice). Migration `0214_pulse_due_hour`. Extends
`decisions-T87-pulse.md`; reads T136 (initiative updates), T99 #12 (initiative
visibility), T114 (project members), T20.

The project owner did not choose; the builder took the option marked for each
point. Each can be reversed in a follow-up.

## Built

1. **Initiative updates in the feed.** `GET /pulse` returns project updates and
   initiative updates in one keyset order (`created_at DESC, id DESC`). An item
   has `kind` (`project` or `initiative`). A project item has `projectId` and
   `project`; an initiative item has `initiativeId` and `initiative`
   (`{id, name}`) and an empty `reactions`. Both tabs `recent` and `for_me`
   carry both kinds; `popular` holds project updates only (an initiative update
   has no reactions, T136 #13).
2. **Access (T99 #12, T20).** An initiative update shows only when the
   initiative has no lead team or the caller sees the lead team
   (`initiativeScope`, a `-- scope: team` branch). A hidden initiative adds no
   row, no name, no health, no body and no count (the unseen badge counts with
   the same predicate). An archived initiative has no items in the feed (as an
   archived project). Another org's rows never join (every branch filters
   `org_id`). The row carries ids, the initiative name (visible to the caller),
   the health word and the body, as a project update does; nothing new is
   stored, logged or emitted.
3. **"Projects I am in".** `for_me` adds updates of projects where the caller is
   a project member (`project_members`, T114). Membership never grants access:
   the project scope runs first. The unseen count (`GET /me/pulse`) uses the same
   set. For me also adds the initiatives the caller OWNS (`initiatives.owner_id`);
   the owner is the only person tie an initiative has (there are no initiative
   follows).
4. **Unseen count.** `PulseSettings.unseen` = project updates (leads, follows,
   memberships) plus initiative updates (owned), by other people, since the
   seen mark. A second query (`CountPulseUnseenInitiatives`) adds the second
   part.
5. **Summary hour.** `orgs.pulse_due_hour` (smallint, default 8, CHECK 0 to 23)
   is the wall-clock hour of the due time in the org time zone; the days stay
   Monday to Friday. It is per ORG, not per person: the job emits one
   org-scope `pulse.due` event per due time (T87 #8), so a per-person hour would
   need an hourly fan-out and a per-person cursor, which is not built. It is set
   with `PUT /pulse/default` (`dueHour`, admin scope, `cadence` and `dueHour` both
   optional, at least one; `org.updated` with `changes` naming `pulseCadence`
   and/or `pulseDueHour`; a repeat writes and emits nothing).
   `PulseSettings.dueHour` shows it. The job keeps the injected clock. Known
   effect, in both directions: the dedupe key is per due time, so a change of
   the hour can tell a person of the same update twice, once. Moving the hour
   LATER after today's summary went out makes the job emit again at the new
   hour the same day, and that window overlaps the last one by 24 hours minus the
   shift (about 22 hours for a shift of 2). Moving it EARLIER makes the next
   run emit at the new hour, and that window overlaps the last one by the
   difference between the two hours. Accepted.
6. **Summary content is unchanged.** The summary still counts project updates of
   projects the person leads or follows with `updates` on (T87 #10). A project
   member made by T114 already has the follow row the membership made, so
   members are counted. Initiative updates are NOT in the summary: an initiative
   has no follow choice, so there is no opt-out to honour.
7. **Web.** The Pulse page links an initiative item to `/:org/initiatives/{id}` and
   shows no reaction bar for it. Settings, Notifications, Pulse has a "Summary
   hour" select for an admin. A `whatsnew` entry.

## Not built (on purpose)

- **Summary days** (other than Monday to Friday): not built; the `mondays`
  cadence already covers a weekly summary. Needs a days column and a decision
  for the weekly window.
- **A per-person hour**: see #5.
- **Naming the top projects in the summary** (ticket item 4): needs a privacy
  review for access lost between the due time and the send (T87 known limits).
  The summary stays counts and links.
- **The summary to chat services and personal webhooks** (item 5): changes the
  `ChatEvents` list and the chat sender (T36, T40, T73 #11 keeps `pulse_summary`
  out of chat); a separate ticket with its own decision.
- **A read-only MCP tool for Pulse** (item 6): MCP changes are owned by LAUN-380.
- **Job catch-up after a long outage** (item 7): only the latest due time is
  handled, as in T87 #8.
- **Reactions on an initiative update**, and initiative updates in the summary.
