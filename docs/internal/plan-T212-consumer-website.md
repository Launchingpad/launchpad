# Plan (draft): consumer website for the app (LAUN-212)

Status: DRAFT for the owner. This is a plan only. No site is built under LAUN-212. Every item marked
"(proposal)" is mine and needs the owner's yes or changes. Items marked "(decided)" come from the ticket.
Build tickets are filed only after the owner approves this plan.

## 1. Audience and goal
- (proposal) Two groups visit: people who self-host Launchpad and want the app and push, and people who only
  want the native app for a server someone else runs.
- (proposal) One main call to action: **Download the app**. Two quiet links: "Set up push" and "Read the docs".
- Open question for the owner: is the audience only self-hosters, or everyone? This changes the copy and the call
  to action. Until the owner answers, this plan assumes self-hosters first.

## 2. Pages (proposal)
Home, Features, Pricing and push setup (links to the purchase site, LAUN-211), Docs and help, Privacy, Terms,
Contact. Seven pages. No blog and no sign-in on the marketing pages.

## 3. Structure and stack (proposal)
- A static site generator: Astro. Plain pages with no script. Small "islands" only where motion needs them.
- Plain CSS with the same colour tokens as the app. No Tailwind, so there is one build step less.
- Deploy as static files behind the existing nginx. Cost to run: the server that already exists; no new service.
- Why: static files are fast, cheap and easy to cache, and they have no server code to attack.

## 4. Motion and graphics (proposal)
- Lottie through the dotLottie player. Load it lazily. Pause it when it is off screen.
- `prefers-reduced-motion` shows a still frame. No motion carries meaning alone.
- Budget: total page weight under 1 MB before images; each Lottie under 100 KB.
- Assets to draw: one hero, three or four feature loops, a push-notification demo, icons, and app screenshots in
  device frames.
- Who makes them: open question for the owner (the owner, a designer, or built from Figma or Penpot).

## 5. Accessibility and performance (proposal)
WCAG 2.2 AA, full keyboard use, alt text on every image, no layout shift. Lighthouse targets: performance 90 or
more, accessibility 100.

## 6. Domain and hosting (decided, 2026-11-01)
- The marketing site is `https://launchingpad.space`. Users learn, buy, get the secret, manage and rotate it
  there (LAUN-211).
- The push relay is a separate host, `https://push.launchingpad.space` (LAUN-207).
- (proposal) DNS and certificates for both names; the bare domain and `www` redirect to one canonical name.
- (proposal) The site uses a host-only `__Host-` cookie, so the relay never sees it.
- (proposal) Static pages are served by nginx; the purchase backend is a separate upstream under a fixed path
  prefix on the same host.

## 7. Content outline (proposal)
- Home: one sentence of value, the call to action, three feature loops.
- Features: issues, cycles, projects, push, agents through MCP. One short paragraph each.
- Pricing and push setup: what push costs, how to get the secret, a link to the purchase site.
- Docs and help: links into `docs/` of the repository.
- App Store and Google Play badges once the native apps are published (the native apps repository).

## 8. Legal and trust (proposal)
Privacy text must match what the apps and the relay store (LAUN-211 rule): the relay sees a device token and an
opaque id, never ticket text. The site stores no IP address (the marketing host's nginx uses the no-IP log format, as `deploy/nginx` does, and the purchase backend must also store none) and sets no tracking cookie. Terms and contact are
plain text.

## 9. Milestones, order and effort (proposal)
1. Brand tokens and page skeleton (static, no motion): about 2 days.
2. Copy for the seven pages, reviewed by the owner: about 2 days.
3. Domain, certificates, redirects and nginx: about 1 day.
4. Assets (hero, loops, push demo, icons, screenshots): about 5 days, depends on who draws them.
5. Motion layer and reduced-motion fallback: about 2 days.
6. Accessibility and performance pass, then privacy and terms text: about 2 days.

Build tickets to file after approval: one per milestone above.

## Open decisions for the owner
- Brand: name, logo, colours, tone. Does a brand exist yet?
- Audience: only self-hosters, or everyone?
- Who draws the Lotties and the graphics?
