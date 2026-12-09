# T148 decisions: features the owner chose not to build

Owner decisions (2026-12-08), one per ticket. Nothing is built. Each item stays as it is today. To reopen
one, write a new decision record that amends the rule named here.

1. **No single sign-on, no SCIM (LAUN-322).** Login stays the email one-time code (T6a). No OIDC, no SAML, no
   SCIM provisioning. Invites stay the way to add people (T12).
2. **No automation rule engine (LAUN-316).** Agents stay external and work through MCP. Launchpad adds no
   scheduled or event-triggered rule runner.
3. **No write-back to git hosts (LAUN-310).** Launchpad makes no approve, request-changes or merge call, and it
   adds no new write credential for one. Change request state is read (T5, T55, T57); the hook management that
   exists today stays as T17 describes it.
4. **Delete stays hard (LAUN-258).** T32 holds: an issue delete is final. There is no "recently deleted" period
   and no restore.
5. **No passkeys (LAUN-299).** The email code is the only login (T6a).
6. **No email intake and no public request forms (LAUN-284, LAUN-285).** Every writer is a signed-in member or an
   agent. Launchpad receives no email and has no public form route.
7. **No Slack Asks, no reviewer notification by git handle, no Jira live import (LAUN-286, LAUN-355,
   LAUN-386).** Launchpad adds no Slack app, no slash command and no inbound Slack route (T33, T36). A git handle stays a claim and never drives a
   notification (T34 #2, T57 #1). Jira stays a file import (T102); no Jira API key is stored.
8. **No per-pipeline release key, no org-wide webhook (LAUN-397, LAUN-400).** CI keeps using an ordinary write
   token for `POST .../releases/sync` (T119 #14). Webhooks stay per team, with the T90 #1, #11 and #12 rules and the
   T20 boundary.

Left open on purpose: LAUN-347 (needs the apps team and the website) and LAUN-212 (a plan that needs the owner's
brand and audience answers).
