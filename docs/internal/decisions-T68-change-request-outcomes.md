# T68 decisions (LAUN-311): change request outcomes tell the assignee

An issue's assignee hears when a change request linked to the issue is
approved, gets changes requested, is merged or is closed. The owner chose this
scope on 2026-11-19 (option B). The other half of the ticket, "a review is
requested from me", is NOT built here (#1).

## Scope

1. **No "review requested of me".** That notification would pick its
   recipient by the git handle claim (T34 #2, T57 #1: a claim is never read for
   a notification). Nobody proves a handle, so a squatter would receive a
   colleague's review requests. It needs proof of the handle first and is a
   separate ticket. T34 #2 and T57 #1 are unchanged.
2. **Recipient: the issue's assignee only.** The assignee comes from the
   event (`assigneeId`), as for an assignment. No author, no reviewer, no
   follower, no member found by handle. An agent assignee gets nothing (T13).
   The usual filters apply: an active human member who sees the issue's team
   (T20 #61), a muted issue gives nothing, the actor is skipped.
3. **Draft change requests.** T44 already has the `ready` event and moves an
   issue only when a draft becomes ready. Nothing to build. Review outcomes of
   a draft are notified like any other.

## Event

4. **No new event kind.** The webhook hooks already emit `issue.updated` with
   `changes: ["changeRequests"]` when a link changes (T57 #6). That event now
   also carries `mrOutcome`, one fixed word: `merged` or `closed` when the link
   state changed to it, else `approved` or `changes_requested` when the stored
   review changed to it. A merge wins over a review in the same event. It is set
   only when the stored value CHANGED, so a repeated delivery of the same review
   makes no second notification (the dedupe). A new link, a reopen, a check
   result and a reviewer-list change carry no word. The word is ids-free text
   from a closed list: no handle, no title, no host text. The webhook paths
   emit it as the last statement of their transaction, as before. The backfill
   (`applyStandalone`) strips the word: it reads old links, so it must not give
   stale one-time notifications. A review that flaps (approve, dismiss, approve)
   notifies each real flip: that is bounded by stored changes, goes to the inbox
   only by default, and gets no cooldown.
5. **Merge or close that moved the issue.** The move event has `"state"` in
   `changes`, and the state change notification (T13, T44 #8) already reaches
   the creator, the assignee and the subscribers. The assignee also gets a
   `change_request` candidate for the same event. Precedence puts the state
   change first and a recipient gets one kind per event, so: state change on,
   one state change; state change off and change_request on, one
   change_request; both off, nothing. Never two. A merge or close that moved
   nothing (no rule, the issue is already in the target state) notifies the
   assignee as `change_request`.

## Notification

6. **New notification kind `change_request`** (migration 0190: the CHECK of
   `notifications.kind` and `notification_settings.event`). It is one kind with
   four outcomes in `data.outcome`; one setting covers all four. Precedence is
   last (below `new_issue`): one kind per recipient per event.
7. **Defaults: inbox on, email off, push off**, as `state_change` (T13 #11).
   A person opts in to mail. Per-team overrides work as for the other kinds.
8. **Channels.** Inbox, email and push follow the person's own settings. The
   mail is the existing issue mail: the issue title (as every issue mail), one
   fixed sentence per outcome, and the usual links. The inbox row holds the
   outcome word and no text. Push is the bare wake.
9. **Chat services are unchanged.** They do not offer `change_request`
   (`notify.ChatEvents` is the old list; the chat CHECKs and the API enum stay).
   Personal webhooks (T40) already post "a change on an issue I own"
   (`issue_updated`) for any `issue.updated` that is not a board move, so a
   review outcome is covered there already.
10. **Web.** Settings > Notifications shows a "Change requests" row; the inbox
    row reads one fixed sentence per outcome. A what's new entry (T52).

## Merge order

11. Migration 0190 (renumbered from 0059, then 0099, as `develop` moved on)
    builds each new CHECK list from the live constraint
    (`pg_get_constraintdef` and `regexp_replace`), so it keeps every kind
    another migration added. Migration 0177 (LAUN-293) already wrote
    `change_request` into the `notifications.kind` list, so for that table the
    up changes nothing when the word is present; the
    `notification_settings.event` list gets it here. The down removes
    `change_request` from the settings list and its settings rows only: the
    notifications list keeps the word, because it did before 0190.
    `TestMigration0190_ChangeRequestKindOrderIndependent` proves it.
