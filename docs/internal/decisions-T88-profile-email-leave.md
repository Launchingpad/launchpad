# Decisions T88: change my login email, leave an organisation (LAUN-298)

Settings, Profile gets two actions for a human: change the login email, and
leave an org. Both touch the account-takeover surface, so the rules below are
strict. Extends `decisions-T6a.md` (login, sessions), `decisions-T12-signups-invites.md`
(no oracle, the 300 ms floor, limits, the platform-admin lock),
`decisions-T54-remove-member.md` (what leaving removes) and
`decisions-T47-agent-edit-delete.md` (agents). Where the ticket text and an
older record disagree, the record wins and the difference is listed in #24.

## Threat model

An attacker has ONE of these: (a) a stolen web session or native token, (b) a
stolen PAT, (c) the new address, (d) the old mailbox, (e) a guess at a code, (f)
a wish to learn whether an address has an account.

- With (a) the attacker must not be able to move the account to an address they
  own. So the change needs BOTH the new address AND the old mailbox (#3). A
  session alone does nothing durable.
- With (b) the attacker must not start either action (#2).
- With (c) alone, or (d) alone, nothing changes (#3).
- With (e): 6 digits, 5 tries per code, 3 codes an hour, and the old mailbox is
  needed anyway (#9, #10).
- With (f): no answer, mail or timing tells a caller whether an address is
  taken (#6).
- A person who lost the old mailbox cannot use this flow. That is accepted: it
  is the price of #3. An org admin can remove the member and invite the new
  address (T54, T12).

## Rules

1. **Routes** (router.go, openapi.yaml, `teamrules.go`; all under `/api/v1`):
   - `GET /me/email-change` (read): the caller's pending change or
     `{"pending": false}`. The body holds the typed new address (the caller's
     own input), the expiry and two booleans. `Cache-Control: no-store`.
   - `POST /me/email-change` (write) `{email}`: `202 {}` in every case (#6).
   - `POST /me/email-change/confirm` (write) `{code}`: the code from the NEW
     address. `200 {status}`, `status` = `applied` or `waiting_for_old_address`.
     Every failure is `401 invalid_code`.
   - `DELETE /me/email-change` (write): cancels the pending change, `204`, a
     repeat is `204`.
   - `POST /email-change/old-address` (PUBLIC) `{token, action}` with `action` =
     `show`, `approve` or `cancel`: the link in the mail to the OLD address. `200
     {status}` (`pending` for show, `approved`, `applied` or `cancelled`); every failure is `401
     invalid_code`. It reads no cookie, needs JSON (415 otherwise, as
     `/auth/otp`), is padded to the 300 ms floor and sits outside `Authenticate`.
   - `POST /orgs/{org}/leave` (write): leave this org (#15 to #20).
   Idempotency: the four POSTs and the public route use `idempotency.Reject`
   (a code, a token or a state change that a replay must not store). `DELETE`
   and `GET` are replay-safe by shape. No event: the rows are user-private
   (T13 #32), and an event would show an email change on the org feed.
2. **Who may call.** A human with a LOGIN credential (kind `session` or
   `native`). An agent token is `403 forbidden` (`refuseAgents`: an agent has no
   email and no session). A PAT is also `403 forbidden` on every route of this
   record that is not public: a stolen PAT must not change the login or end a
   membership. The public route needs only the secret token.
3. **Both steps.** The change takes effect only when
   (i) the caller, logged in, typed the code that went to the NEW address, AND
   (ii) someone opened the link that went to the OLD address and chose
   "approve". The last step to finish applies the change in its own
   transaction. "Cancel" on that link, `DELETE /me/email-change`, a new request,
   a lock (#9) or the expiry (#8) ends the change for good.
4. **Stored.** Migration `0206_email_changes` (renumbered from 0075 on the develop merge;
   0205 was the head): one row per request with
   `user_id` (cascade on user delete), `new_email` (lower case, a CHECK),
   `code_salt` and `code_hash` (`HMAC-SHA256(AUTH_OTP_PEPPER, salt || code)`, the
   T6a #3 design, through `login.HashCode`), `old_token_hash` (`sha256` of a
   32-byte random token, unique, as the invite and setup tokens), `attempts`,
   `created_at`, `expires_at`, `new_confirmed_at`, `confirmed_session_id` (the
   token id that typed the code, no secret), `old_approved_at` and
   `closed_at` with `outcome` (`applied`, `cancelled`, `replaced`, `conflict`).
   A partial unique index allows ONE open row per user. A row is never
   updated to hold a secret in clear: the code and the token exist in the mail
   and the request only.
5. **Never a secret in a log, event or idempotency row.** The mail queue never
   logs a job. The audit lines (`audit: email change requested`, `confirmed`,
   `approved`, `cancelled`, `applied`; `audit: org left`) name the user id and
   username, never an address, a code or a token. No IP, no User-Agent. The
   dev log mailer writes only the subject (T12 #29). A test runs every flow at
   debug level and searches the log, the events, the idempotency rows and the
   `email_changes` rows for the code, the token and both addresses.
6. **No oracle.** `POST /me/email-change` answers the same `202 {}` for: a free
   address, an address with an account, the caller's own address, a rate-capped
   caller (#10). It takes the 300 ms floor (the caller is logged in, but the
   rule of T12 #6 is kept). Mail runs on a bounded queue, so the time is the
   same. What differs is only what the mailboxes get:
   - a free address: the NEW address gets a fixed mail with the 6-digit code;
   - a taken address: the NEW address gets a fixed "this address has an account
     already, nothing changed" mail (T12 #6) and NO code. A row is still stored,
     with a random code that nobody gets, so the status, the confirm answer
     (`401 invalid_code`) and the old-address mail are the same as for a free
     address;
   - in both cases the OLD address gets the notice with the link.
   The apply step has a second line: a unique violation on `users` (a race, or a
   5e-6 guess of the unsent code) closes the row as `conflict` and answers the
   same `401 invalid_code` / `200 {status: "approved"}`.
   A malformed address is `400 validation_failed` (the format, not the person).
   An account with `email_unproven` (T12 #21) gets `409 conflict`: log in once
   with a code first. This says something only about the caller.
7. **Texts are fixed.** Plain text, sent through the existing mail switch
   (`SendText`), never another transport. The mails hold the recipient's own
   secret (code or link) and fixed words; the mail to the OLD address names the NEW address with its
   local part masked (`j***@example.com`: first character, `***`, full domain), so
   the person sees what they approve (a blind approval was a weakness). That leaks
   nothing: the caller typed the address and the reader owns the account's mailbox.
   The old-address page asks `show` first, which returns the masked address only for
   a valid token (a dead link learns nothing) and changes nothing. No other mail
   names an address or the org. The link is `<PUBLIC_BASE_URL>/email-change#<token>`: the token is
   in the URL fragment, so no server, proxy or access log sees it (the setup and
   invite design); the web page reads it and posts it in the body. The link is
   never a `GET` that changes state, so a mail scanner that opens it does
   nothing. After an apply the OLD address gets a fixed "your login email
   changed" mail and the NEW address a fixed "you can log in with this address"
   mail, with no address in the body.
8. **Lifetimes.** The code and the link live 1 hour from the request, single
   use (consumed or closed with the row), bound to the user (a code is looked up
   by the caller's own open row; a token finds its row by hash and acts on that
   row's user only). The database clock decides expiry through the service
   `Now`. Closing a row (applied, cancelled, replaced, conflict) clears `new_email`, so the
   typed address lives only while the change is open. `Service.Purge` deletes every
   row older than 24 hours, in any state, on the service's own hourly tick (and at
   start); the hourly cap looks back one hour only. A test with an injected clock
   covers both.
9. **Wrong tries.** 5 wrong codes lock a row (even the right code then fails;
   a new request is needed). A committed failure count, row-locked, as T6a #2.
   An unknown or foreign code does the same hash work as a real check. The
   old-address token is 256 random bits: no per-row try count, only the limits.
10. **Limits.** All in memory and per process, keyed by an HMAC under a
    per-process random key (nothing holds an address), as T12 #9. Request: a
    global bucket of 30 a minute (burst 10); 3 an hour per user; 3 an hour per
    NEW address (for every address, free or taken, so a 429 says nothing and an
    attacker cannot mail-bomb one victim from many accounts); and a durable cap
    in the database of 3 requests an hour per user that answers `202` and sends
    nothing (the cap holds across a restart, T6a #7). Confirm: global 60 a
    minute (burst 20) and 10 an hour per user. The public route: global 30 a
    minute (burst 10) and 20 an hour per client (`clientKey`, narrow limits
    first, T12 #9). Every 429 is `rate_limited` with `Retry-After`. The per-address
    limit has the T6a #8 trade-off: someone who knows an address can use up its
    three requests an hour.
11. **Mail off.** With no working mail switch the request and confirm routes
    answer `503 login_unavailable` (neither address can be proved), as does a
    server with no `AUTH_OTP_PEPPER` of the minimum length. The public route does
    not look at the mail switch: a link in a mail that was already sent still
    works, and a junk token is `401 invalid_code`.

## Sessions and tokens after the change

12. **An apply** (one transaction, rows locked, the unique index on
    `lower(email)` decides a clash):
    - `users.email` becomes the new address; `email_unproven` stays false.
    - Every OTHER login credential of the user (kind `session` or `native`) is
      revoked. The session that typed the code stays (`confirmed_session_id`);
      if it is gone, none stays. This is the ticket's "other sessions may be
      revoked", decided yes: a stolen session ends with the change.
    - Every open login code of the user is closed (a code sent to the old address
      must not log in as the new one).
    - PATs and agent tokens are NOT revoked: they are explicit, named, and an
      admin sees and revokes them in Settings, Tokens. The web page says so after a
      change, with a link to Tokens. Residual risk: a thief
      who held a session earlier could have minted a PAT (T11); the change does
      not remove it.
    - The pending row is closed `applied`. Open invites and sign-up requests for
      the OLD address are untouched.
13. **Cancel from the old-address link** is a signal that the person did not ask
    for the change. It closes the row and also revokes every login session of the
    user (kind `session` or `native`; not PATs), so a thief with a session is
    logged out. The person logs in again with an emailed code. The audit line
    says `sessions_revoked` with a count. A cancel by `DELETE /me/email-change`
    (from inside the app) revokes nothing.
14. **A repeat or a stale link** is `401 invalid_code`, the same as a wrong one.

## Leave an organisation

15. **Route and credential.** `POST /orgs/{org}/leave`, write scope, a human
    with a login credential (#2). The membership of the caller in THIS org goes;
    the account stays. Another org's slug is `404`, as every org route.
16. **Refusals** (all `409 conflict`, texts name nobody else): the caller is the
    org's last admin; the org is the caller's only org (leaving would remove the
    account, and a self-service account delete is not in this ticket: ask an org
    admin to remove you, T54); the caller is the last ACTIVE platform admin
    (T12 #24). Agents are `403` (#2).
17. **Lock order** (a deadlock would be a bug): the team access lock (T20 #65),
    then the platform-admin advisory lock (always, it is cheap and leaving is
    rare), then the caller's membership and user rows `FOR UPDATE`. T54's
    removal takes the team lock then the member rows; `RemovePlatformAdmin`
    takes the platform lock then the user row; neither takes the reverse pair.
18. **What is deleted.** The membership row, and by its foreign keys the
    per-member rows: team access, subscriptions, follows, notification settings,
    inbox rows, push devices, personal webhooks, git identities, view
    preferences and reactions in this org (T54 #7). The caller's tokens pinned to
    this org are revoked (the row stays as the audit). Unpinned login sessions
    stay: they are install-wide and grant nothing here without a membership.
    The `users` row is NEVER deleted by leaving (#16).
19. **Content stays, attribution is cleared.** The ticket says "the person's
    data stays attributed". It cannot: org-scoped references are composite
    `(org_id, user_id)` foreign keys to the membership, so a row that names a
    non-member is invalid. The code is T54's: assignee, creator, comment author,
    document creator, project lead, update author, attachment creator, activity
    and state-change actors, relation creator, event actor and notification
    actor are set to null by explicit statements. Nothing is deleted or copied.
    The shared helper is the T54 transaction body (one code path, one test
    suite). The confirm text in the web app says so. **This is a decision awaiting
    confirmation by the owner**: whether leaving should keep authorship instead is
    open; it is built as T54 does it until he decides.
20. **Audit, notice and answer.** `204`. One line `audit: org left` (org, actor, via,
    user id, username). After a successful leave a fixed-text mail (the org slug,
    which the member knows, and nothing else) goes to the member's own address
    through the same queue; a refusal sends none, and a full queue or a mail switch
    that is off drops it quietly. No event, no in-app notification, no `Idempotency-Key` (a
    repeat is `404`). The web refetches the session, orgs and lists, then opens
    another org.

## Other choices

21. **No other way to set an email.** There is no `PATCH /me` with an email and
    no admin route that sets another person's email (the admin path is remove and
    invite, T54, T12).
22. **The login email is what the T6a #1 lookup uses.** Nothing else keys on
    it: git identities, notification settings and tokens follow the user id.
23. **Not built.** An admin "change this member's email"; a resend of the old
    address mail (a new request makes a fresh link); a recovery path for a lost
    old mailbox; revoking PATs on an email change; deleting your own account;
    native app screens (the routes work for a native token).
24. **Differences from the ticket text.** (a) "Data stays attributed" becomes
    "attribution cleared" (#19, T54). (b) "The last platform admin is refused"
    is kept as written (#16), although leaving an org does not remove the
    platform role. (c) "Both steps" is read as: new-address code AND old-address
    approval (the title says "confirm at old and new address"), so the old
    mailbox is required (#3). (d) The only org of a person cannot be left (#16). (e) PATs are refused
    (`403`) on these routes, leave included (#2): the ticket did not say so.

21. **Audit log row (develop merge).** Leaving also writes the T89 audit row in the
    same transaction: `member.removed`, actor and subject the caller, `via` from the
    credential, detail `self`. No new action word, no migration. The log line stays.
    **Changed by LAUN-399 (`decisions-T126-audit-followups.md` #7):** the leave row is
    now `member.left` (no detail), and an applied email change writes `user.email_changed`
    for each org of the person.

## Follow-up: resend the old-address link (LAUN-368)

25. **Route.** `POST /me/email-change/resend` (write scope, `requireEmailLogin`, `idempotency.Reject`,
    no body). It mails a FRESH approval link to the OLD address for the caller's open change. The
    new token's hash replaces `old_token_hash` on the same row, so the earlier link is `401
    invalid_code` from then on; `expires_at`, the code and the attempt count do not change. The old link dies at the moment of
    the replace, in the same transaction, BEFORE the mail is queued: a dropped, full-queue or failed
    mail leaves NO working old-address link until Resend is pressed again. No
    migration, no event, no new audit action (one log line `audit: email change link resent` with
    the actor and `via`, never an address or a token).
26. **No oracle, own state only.** Always `202 {}` (with the 300 ms floor) when the mail switch
    works: no open change, an expired or locked one, or one the old address already approved sends
    nothing and answers alike (a resend is never a way to learn more than the caller's own state). `503 login_unavailable` with mail off. The mail is the T88 #7 old
    address text (masked new address, link in the fragment). The new address gets nothing.
27. **Limits.** 3 an hour per person (in memory, an HMAC key as #10) and the shared request bucket
    (30 a minute). A restart resets the per-person count; the cost is a few mails to the person's
    own old address, so no durable counter was added.
28. **Web.** Settings, Profile shows "Send the old-address link again" while the change is open and
    the old address has not approved.
29. **Still not built (T88 #23, ticket LAUN-368).** Each needs an owner decision or an outside part:
    (1) an admin sets or deactivates a member's email (takeover risk for a person in several orgs);
    (2) keep authorship when a member leaves (#19 awaits the owner; needs an inactive-membership model);
    (4) self-service account deletion (the only-admin and platform-admin traps); (5) revoke or list
    PATs on an email change (the web page already links to Tokens); (6) native screens (another
    repository); (7) a fresh-code gate for leave.
