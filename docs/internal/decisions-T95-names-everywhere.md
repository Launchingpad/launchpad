# T95 - Names or usernames on the remaining surfaces (LAUN-352)

Follow-up to `decisions-T65-account-preferences.md` #5 and #13. Web only: no migration, no server or API change.
This branch is based on the LAUN-297 branch, because `personName`, `PersonName` and `useMyPrefs` live there.

1. **One helper.** Every person name in the web app goes through `personName(person, nameDisplay)` (text) or
   `PersonName` (JSX). Both fall back to the other form when one is empty, and to a fixed word (`Someone`,
   `Deleted user`) when there is no person.
2. **Added here.** The reaction names (tooltip and screen reader text of `ReactionBar`), the linked member of a
   change request ("by ..."), the project lead picker of the project dialog (label, hint, chip text) and the lead
   filter of the project list, and the undo and redo toast ("assigned ORB-1 to ...", read through a ref because
   the words object of `useIssueUndo` is memoised once). A stray lead the member list lacks shows no hint when it
   equals the label, and the avatar keeps the full name. Tests: `features/issues/nameSurfaces.test.tsx` and `undoNames.test.tsx`.
3. **Already done by T65** (not touched): issue rows, board cards and group headings, sub-issue and inbox avatars,
   inbox summary, comments, activity actors, pickers, filter bar, create dialog, project lead and updates, sidebar.
4. **Avatar initials stay as they are** in pickers (the avatar is decoration; the colour is per username).
5. **Admin pages keep full names** (members, agents, tokens, team access, connected accounts, sign-ups, platform
   admins, the import mapper).
6. **The command palette shows no person names** (it lists commands, issues, projects and teams), so it needs no change.
7. **Not changed, and why.** Server text that holds a name (activity sentences such as "assigned to ...", notification
   mail, chat posts) is written by the server; the web cannot restyle it. The project list sort by lead still orders
   by full name. Host logins of change requests and reviews are host text, not members.
