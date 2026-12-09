# Decisions T63: Microsoft Teams chat kind (LAUN-317)

Gap from the Linear integration "Microsoft Teams". The ticket left the host question open. The
builder chose the answers below on its own recommendation; the project owner was not asked. Change
any of them with a new record. This extends `decisions-T36-chat-services.md` (kinds, URL checks,
the one sender and poster) and changes none of its rules.

## The kind

1. **`teams` is a chat service kind** (after `fluxer`, before `custom`). It posts to a Microsoft
   Teams channel through a Workflows webhook ("When a Teams webhook request is received"). The URL
   is sealed and write-only like every kind (`platform.SlackKeyring`, scope per service), never
   returned, logged or emitted. The kind never changes after creation. Migration 0106 widens the
   kind CHECK of `chat_services` and `personal_webhooks`; its down turns Teams rows into `custom`
   (same sealed URL; they then post the custom body, which Teams refuses, so re-create them).
   0106 merges after 0071 to 0105; if the order changes, renumber to the next free number. (golang-migrate
   applies only versions above the current one, so only the merge order matters, not gaps in the
   numbers.)

## The host: a fixed suffix allowlist (choice)

2. **Allowlist, not `custom` rules.** Microsoft documents the URL forms, so the Slack and Discord
   approach fits: the URL must be `https`, with port 443 or none, no user info, no fragment, no
   encoded path, at most 1024 bytes (the signed query is long; the sealed blob stays under its
   2048 byte CHECK), and a lower-case host that ends in one of, with the path prefix of that form:
   - `.logic.azure.com`, path `/workflows/...` (Workflows / Power Automate, the usual URL
     `https://prod-NN.<region>.logic.azure.com:443/workflows/<id>/triggers/manual/paths/invoke?...&sig=...`);
   - `.api.powerplatform.com`, path `/powerautomate/...` (the newer Power Platform form);
   - `.webhook.office.com`, path `/webhookb2/...` (the Office 365 connector URL, which Microsoft is
     retiring; kept so an existing one still works).
   At least one label must come before the suffix (`evil-logic.azure.com` and the bare suffix are
   refused). The query is allowed (it holds the signature); the whole URL is the secret. Rejected:
   "any public https host like custom" (a Teams service has no reason to post to a free host, and an
   allowlist is one more line before the dial guard). Known gap: sovereign-cloud hosts
   (for example `logic.azure.us`, `logic.azure.cn`, the GCC High and DoD `powerplatform` hosts) are
   not on the list: Microsoft's documentation could not be found for their URL forms (checked
   2026-11-19), and a guessed host or path prefix would be worse than a refusal. Add them with a new
   record when someone confirms a real URL.
   **Made without asking the project owner:** a fixed allowlist follows the existing pattern of the
   Slack and Discord kinds (T36 #4). `custom` cannot serve Teams at all, because Teams needs the
   Adaptive Card body that `custom` does not send. The URL also refuses a backslash.
3. **The dial guard is unchanged.** The same `netguard` client and dialer as every kind: public
   addresses only at dial time, no redirect, no proxy. A name that resolves to a private address is
   `chat_blocked`. No second HTTP client.

## The post

4. **Body.** A message with one Adaptive Card attachment, written from the Microsoft documentation
   (Workflows webhook, "Create incoming webhooks with Workflows for Microsoft Teams"):
   `{"type":"message","attachments":[{"contentType":"application/vnd.microsoft.card.adaptive",
   "contentUrl":null,"content":{"$schema":"http://adaptivecards.io/schemas/adaptive-card.json",
   "type":"AdaptiveCard","version":"1.4","body":[{"type":"TextBlock","text":"...","wrap":true}]}}]}`.
   One TextBlock, no actions, no mention entities (so nothing can ping a person). The text is the
   fixed sentence of T36 #7: `\[ID\] Sentence: [open in Launchpad](link)`; a state change adds the
   two state names (T39). The identifier and the state names are escaped for the TextBlock
   markdown (a backslash before `\ * _ ~ ` | > < [ ] ( ) #`; state names are also cleaned as for the
   other kinds, which breaks `@` and `://`); the parentheses of the link are percent-encoded so it
   cannot end early. The test message is the fixed sentence with no link. A 2xx is success (Workflows
   answers 202; the old connector 200). Fixtures are written from documentation, not recorded
   deliveries.
5. **Personal webhooks take the kind too** (T40): they share the poster and the URL check, and the
   OpenAPI enum test ties both to `notify.ChatKinds`. Their CHECK is widened in 0106. No other rule
   of T40 changes.

## The page

6. The add dialog lists "Microsoft Teams" with a hint (use a Workflows template "Post to a channel
   when a webhook request is received" and copy its URL; the three hosts; the connector retirement)
   and a quick URL check that agrees with the server rules. The settings search finds the page by
   "teams" and "microsoft teams". A "What's new" entry is added (decisions-T52).

7. **The status chip.** A Teams row whose last post was accepted shows "Accepted by Workflows"
   instead of "Working".

## Honest limits

- Verified against fake servers only (an `httptest` server through the real dial guard). No real
  Teams delivery from tests: the project owner confirms a real post.
- Sovereign-cloud hosts are refused (see #2).
- A Workflows flow may answer 202 and then fail inside Teams (a deleted channel, a flow turned
  off). Launchpad cannot see that, so the chip for a Teams service says "Accepted by Workflows" (not "Working") after a 2xx, on the
  chat services page and the personal webhooks page (#7).
