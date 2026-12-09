# Decisions T52: the "What's new" button (LAUN-213)

Request (project owner, 2026-11-01): on every deploy, a small button like the inbox button that
tells the person what is new. The ticket left three questions open. The builder chose the smallest
option for each. Change any of them with a new record.

## Where the text comes from

1. **A file in the repo.** `web/src/whatsnew/entries.json`, newest first, built into the web app.
   No new server route for the text, no fetch from outside (no SSRF or privacy surface), and the
   text is reviewed in the same MR as the change. An entry: `id`, `date`, `title`, `lines` (a few
   short plain lines) and an optional `link` to the docs. Text is rendered as text, never as HTML.
2. **The id is the version.** An entry id is a date and a slug (`2026-11-18-whats-new`; `a-z 0-9 . _ -`,
   1 to 64 characters). The list order is the order of deploys. The build needs no version string
   (judgment call: a release tag or commit does not exist for every deploy of this install). A deploy
   with no new entry changes nothing, so it shows no dot.
3. **Unseen** means the entries before the person's seen id in the list. No seen id, or one that is
   not in the list, means all entries are unseen (a new person sees one dot once).

## Seen state

4. **Server side, on the existing row.** Migration 0048 adds a nullable `whats_new_seen` column to
   `user_preferences` (decisions-T42), with a CHECK on the id pattern. No new table and no new route:
   `GET` and `PUT /api/v1/me/preferences` carry `whatsNewSeen`. The PUT is now partial: `theme`,
   `whatsNewSeen` or both; a body with neither is `400 validation_failed`; a bad value is the same.
   A theme write never changes the mark and the other way round.
5. **Same rules as the theme.** Own row only, no event, agents `403 forbidden` on both methods
   (`refuseAgentsPrefs`), team rule `noneRule`, `Idempotency-Key` after the scope check. The mark is
   an id from a public file, not a secret. No IP, no User-Agent.

## The web app

6. **Button and popover.** `WhatsNewButton` sits next to `InboxBell` in both shell headers. A real
   button, name "What's new" or "What's new, N unseen", `aria-haspopup="dialog"`, `aria-expanded`.
   A dot (not a count) while N > 0. The popover uses `Floating` (Esc and Tab close, focus returns to
   the button, a click outside closes). It lists the latest 5 entries; "See older" shows the rest in
   the same popover (no page, no docs URL to keep). Entries unseen at open time carry a "New" mark
   while the popover stays open.
7. **Opening marks seen.** Opening with N > 0 sends one PUT with the newest entry id, optimistic: the
   dot clears at once, a failed write puts the old mark back. Opening with N = 0 sends nothing.
8. **No dot, and no button for an agent.** While the preference GET is pending the button shows no dot.
   When the GET fails (an agent token gets `403`) the whole button is hidden.
9. **No motion.** The dot and the popover have no animation.

## Contributor rule

10. Every user-visible change adds an entry at the top of `web/src/whatsnew/entries.json` in the same
    MR. A unit test keeps the ids unique, in the server pattern, and the dates newest first (the cheap
    check; a check against a version is not possible, see #2).

## Merge order

11. This change needs migration 0047 (LAUN-210, MR !273) to merge first: 0048 follows it.
12. LAUN-242 (`adoptOtherTabTheme`) writes the preference cache as `{ theme }`, which drops
    `whatsNewSeen`. Whichever MR lands second must use a spread there (`{ ...old, theme }`) and reset
    the mark with the other preference state on sign-out.
