# T107 decisions (LAUN-319): link attachment cards

A link attachment (title and URL) shows as a card in the issue's Attachments
area. No migration, no API change. The owner's standing rule applied: the builder
took the ticket's recommended option.

1. **Host label and mark only, no fetch.** The card shows the stored title, a
   label for known hosts (Figma, Notion, Google Docs, Sheets, Slides, Drive,
   Atlassian, GitHub, GitLab, Linear, Slack, Loom, Miro, YouTube) or the plain
   host, and a one-letter mark. The server fetches nothing, so no
   `internal/netguard` path is added, and the browser loads no page, favicon
   or image (the CSP `img-src` stays as it is).
2. **Web only.** The card is computed from `url` in `web/src/features/issues/linkHost.ts`.
   The table is a short fixed list; an unknown host shows its host name.
3. **Safe links.** Only http(s) URLs make a card (`linkHost` calls
   `safeHttpUrl`); the link opens in a new tab with `noreferrer noopener`, and
   the card has a visually hidden "(opens in a new tab)", a hover style and the global keyboard focus ring.
4. **Delete.** A link card reuses `DeleteAttachmentButton` like a file (T49).
5. **No title fetch later without a new record.** A fetch of a user URL needs
   `internal/netguard` and a new decision.
6. **Change-request link rows get no card.** The server writes a link row with
   the same URL next to each change request. The issue page passes the URLs of
   `changeRequests` and of the `mrLinked` activity rows (as `activityModel.ts`
   does) as `hiddenUrls`; a row with one of those URLs gets no card. A title is
   never used, so a user link titled "PR #12 design" still shows.
7. **The label is not a trust signal.** Any subdomain of `atlassian.net`,
   `notion.site`, `slack.com` and the like gets the vendor label (a user can
   own such a subdomain). The real host always shows beside the label. A host
   such as `figma.com.evil.com` or `evilfigma.com` is not known and shows its
   own name. A host that gives no letter or digit (an IPv6 literal) gets a
   link glyph as its mark.
