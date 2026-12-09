# Decisions T50: Hourly cap per chat service (LAUN-210)

The project owner asked on 2026-11-01 for "an hourly cap option on the UI". This
amends `decisions-T36-chat-services.md` #14 (the fixed rate cap) and keeps
T37 and T38. The two open questions of the ticket were decided by the project
owner on 2026-11-18, and the answers replace the ticket text.

## Decisions

1. **A cap per service, a safety default of 60.** `chat_services.hourly_cap`
   is a nullable integer, `CHECK (hourly_cap IS NULL OR hourly_cap BETWEEN 1
   AND 10000)`, default 60. NULL means no cap. This REPLACES the ticket line
   "default no cap": with every ticked event posting (T37), a script that
   creates many issues could post about 40 messages a minute to a channel, and
   rows queue FIFO per service, so a real post would wait behind the backlog
   and expire after 24 hours. A new service starts at 60 an hour. An admin can
   raise it (up to 10000) or clear it.
2. **Existing services keep 60.** Migration 0047 adds the column with default
   60, so every service that exists keeps the fixed cap it had. The release
   note says: "A chat service now has its own hourly cap. Existing services keep
   60 an hour; set a higher number or clear the field in Settings, Chat
   services." The down drops the column (the previous release has its fixed 60).
3. **The sender.** A row is skipped `rate_cap` when the service's SENT rows in
   the last rolling hour (`ChatRateWindow`) are at least its cap; with a NULL
   cap the count is not read. Skipped silently: no "N posts skipped" notice, no
   retry. The count of drops in the last 24 hours and the time of the last one
   stay on the service (`rateCappedCount`, `lastRateCappedAt`) and show in the
   service's status. The cap is per service, not per org.
4. **Fairness is unchanged.** At most 10 rows per org per pass, 200 per pass,
   one pass every 15 seconds. The constant `ChatRateCap` (60) stays for the
   personal webhooks (T40) and as `ChatDefaultHourlyCap`.
5. **API.** No new route. `ChatService` has `hourlyCap` (integer or null,
   always present). `POST`: absent is 60, null is no cap, 1 to 10000 is the
   value. `PATCH`: absent keeps it, null clears it, a number sets it. A number
   out of range is `400 validation_failed`; a value that is not an integer is
   `400 bad_request` (the decoder). The query `UpdateChatService` changes the
   column only when `set_hourly_cap` is true (COALESCE cannot clear a column).
6. **Events and secrets.** `chat_service.updated` does not carry the cap (ids,
   kind, team, enabled and event kinds only, as in T36). The webhook URL stays
   write-only: no response, log or event holds it. Admin scope, agents `403`,
   no `Idempotency-Key` (T36 #12, unchanged).
7. **Web.** The Add and Edit dialogs have a number field "Hourly cap (empty = no
   cap)", prefilled with 60 on Add. Empty on Add or Edit sends null.

## Tests

`TestChat_HourlyCapNullMeansNoCap`, `TestChat_HourlyCapOfNSendsNThenSkips`,
`TestChat_HourlyCapIsPerService` (also the per-pass limit),
`TestChat_HourlyCapValidationAndSecret` (notify); `TestChat_HourlyCap` (API:
default, null, range, PATCH, cross-org 404, no URL, no cap in the event);
`TestMigration0047_ChatServicesHourlyCap` and `TestMigrateUpDownUp`.
