# Decisions T127: Names setting follow-ups (LAUN-375)

Follow-up to `decisions-T95-names-everywhere.md` #4 and #7 and `decisions-T65-account-preferences.md` #5. This
branch is stacked on the LAUN-352 branch (it holds T65 and T95; neither is in `develop` yet). No migration (the
reserved number 0125 is not used) and no API shape change: see #1.

1. **Server-written text with names is the notification mail only.** The activity sentences are built by the web app
   from the structured `actor` of each event (T65 #5 already applies the setting there), the inbox summary is built by
   the web, and chat and push posts hold no person name by rule (T36: a fixed sentence, an identifier and a link; T35:
   a bare wake). So the one server-written place is the mail line "NAME assigned this to you", "NAME mentioned you" and
   "(NAME)" after a comment, state change or new issue. The sender reads the RECIPIENT's `name_display`
   (`GetUserPreferences`, no row means `full`) and writes the actor as the full name or the username, each falling back
   to the other when empty (`actorLabel`, same rule as the web `personName`). `ListUserNamesByIDs` also returns the
   username. The words object of the API did not need to change, so the ticket's "API shape change" is not needed.
   The setting is the recipient's, not the actor's: the mail is read by the recipient. A mail that was already sent is
   not rewritten. An agent recipient gets no mail.
2. **Project list sort by lead** orders by the name the viewer sees (`sortBy(..., nameDisplay)`, default `full`, so
   other callers are unchanged). Projects with no lead stay last in both directions; the tie falls back to the project
   name as before. The sort is in the web app, on the loaded list, so no server sort changes.
3. **Avatar initials follow the setting** (this reverses T95 #4 and the "avatar keeps the full name" note of T95 #2).
   Every avatar of a person that the web draws from a member or user object uses `PersonAvatar`: the pickers, the
   filter bars, the create dialog, the issue detail assignee, the comments, the activity, the change request author
   and the sidebar user. The colour stays per username, so a person keeps one colour in both modes. An initial of a
   username is its first letter (a username has no space). Not changed: the board column glyph (its name is the group
   heading text the board already made), and the admin pages, which keep full names (T95 #5).
4. **Tests.** `server/internal/notify/sender_integration_test.go` (mail in `full`, `username` and no row) and
   `web/src/features/projects/leadSortNames.test.ts`. The existing avatar tests of `nameSurfaces.test.tsx` cover
   `PersonAvatar`.
