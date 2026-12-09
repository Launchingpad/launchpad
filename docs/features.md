# Features

Launchpad is a self-hosted issue tracker. One install is one organisation.
Screenshots use made-up demo data, Default theme, light mode.

|                                                                                                                                               |                                                                                                                          |
| --------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------ |
| ![Board of the Demo team with issue cards in Triage, Backlog, Todo and In Progress columns](screenshots/board.png)                            | ![Issue list of the Demo team grouped by workflow state, with labels, projects and assignees](screenshots/list.png)      |
| **Board**: drag cards between states; Command+Z undoes a move.                                                                                | **List**: the same issues grouped by state, in manual order.                                                             |
| ![Issue page with description, a linked GitLab merge request under Changes, comments and the properties panel](screenshots/issue.png)         | ![Settings, Appearance: the Default, Paper and Terminal themes and the light or dark choice](screenshots/appearance.png) |
| **Issue**: properties, a linked merge request and the activity.                                                                               | **Appearance**: three themes, each light and dark.                                                                       |
| ![Settings, Git workflow: per-team choice of the state for opened, ready, reopened, merged and closed requests](screenshots/git-workflow.png) | ![Settings, Members: one agent limited to the Demo team, the others on all teams](screenshots/team-access.png)           |
| **Git workflow**: choose where a merge or pull request moves an issue, for each team.                                                         | **Members**: give a member or an agent all teams or selected teams.                                                      |

## What it does

- **Issues** with teams, workflow states (Triage first; a team can switch Triage off, require a priority to accept, and list who is on duty with a day or week rotation), labels, priorities,
  comments, mentions and relations (blocks, related, duplicate). Manual
  order, a remembered view for each page and an activity log for each issue.
  On the board and the list, Command+Z (Ctrl+Z) undoes your last change (a
  move, a create or a field change) and Command+Shift+Z redoes it.
- **Move to another team**: on an issue, or on the selected issues. The issue
  gets a new identifier; the old one still opens it (in links, branches and
  merge requests). State and labels are matched in the new team; the cycle is
  left behind and the message says what was not carried over. Undo moves it
  back.
- **Triage suggestions**: an issue in a Triage state shows hints you can
  accept or dismiss: possible duplicates (a like title), labels and an
  assignee (from similar issues and from the reporter's recent issues). The
  rules run on your server with Postgres full-text search: no model, no
  outside service, and nothing is applied by itself. A hint never comes from
  a team you cannot see.
- **Pre-filled create links**: `/<org>/new?title=...&team=ORB&status=Todo&priority=2&assignee=<username>&labels=a,b&project=<name or id>&cycle=<number or id>&description=...`
  opens the New issue dialog filled in. A value the form cannot match (an unknown
  or hidden team, person, label, project or cycle) is dropped without a word. Text
  is cut to a length cap and is never run. In the command palette (Command+K) on an
  issue, "Copy pre-filled link" makes such a link for a similar issue. A signed-out
  user returns to the link, with its parameters, after login. The dialog shows
  "Filled in from a link" until the first edit. Repeat `labels=` for a label name
  with a comma. Assignee is dropped when the team is hidden or unknown.
- **Inbound webhooks**: an admin adds a webhook to a team (Settings, Teams). A
  sender posts JSON to `POST /api/v1/hooks/{id}` with the secret in the
  `X-Launchpad-Hook-Secret` header, and Launchpad makes one issue in the team's
  default state. The kind `generic` reads `title`, `description`, `priority` (0 to 4,
  or urgent, high, medium, low) and `labels` (existing names). The kind `sentry`
  reads a Sentry alert. The secret shows once; only its hash is stored. A sender
  that cannot set a header, such as Sentry's own webhook, needs a relay (Zapier
  or a small function). Rules: `docs/internal/decisions-T109-inbound-hooks.md`.
- **Recurring issues**: a team can make an issue again and again (daily,
  weekly or monthly, every N). Add one in Settings, Teams, Recurring issues, or
  press Make recurring on an issue. A new issue is made at 00:01 in the team's
  time zone, within about 5 minutes. The first one comes at the next due time,
  not today. After downtime the team gets one issue, not several. A schedule
  pauses by itself if its creator leaves or loses the team, or after five failed
  runs in a row, and the page says why. Changing a schedule never changes issues
  already made. The new issue dialog has a Repeat chip; a schedule can have
  labels, a time of day, weekdays (weekly), and wait until its last issue is done.
  Edit one in Settings, Teams. An org holds at most 200 schedules.
- **Triage rules** (Settings, Triage rules): an admin sets ordered rules for
  each team. When an issue enters Triage, the first rule that matches sets the
  assignee (a person or an agent), the project or the priority, and adds labels.
  A rule never gives access, and the issue history names the rule. A Preview
  shows what the rules would do to one issue.
- **Delegate**: an issue can name an agent as its delegate while a person stays
  the assignee. Pick it with the Delegate button on the issue, or filter lists
  by Delegate. The agent must see the issue's team; an agent that loses a team
  loses its delegations there. Agents are not notified. Display options can show
  the delegate on the row and the board card; the board can group by delegate
  (on the device only); the CSV export has a `delegate` column; an issue moved
  to a team its delegate cannot see loses the delegate.
- **Project templates** (Settings, Project templates; admins write, members
  read): a named set of starting values for a project (description, status,
  lead, teams, labels) with preset milestones and preset issues (one level of
  sub-issues). Pick one in the New project dialog, or pass `template` to the
  MCP tool `save_project`. Dates are day offsets from today (the day of
  creation), never calendar dates. A deleted or stale status, lead, state,
  assignee or label is dropped silently when the template is used. A template
  that names a team you cannot see is hidden from you entirely. A preset issue
  keeps its own team: a `teams` list you give replaces only the project's
  teams. The project keeps no link to its template.
  Admins can also make a template from an existing project (Save as template on
  the project page, `POST /projects/{project}/save-as-template`): it copies only
  what the admin sees, with dates as day offsets from the project start.
- **Triage inbox** per team: accept, decline or mark an issue as a duplicate, or snooze it for yourself,
  copy a duplicate's comments, files, relations and followers to the original, undo a decision,
  with keys and a count in the sidebar.
- **Products**: named groups of teams, a tier above teams.
- **Initiatives.** Group projects under a goal: a status (proposed to canceled), one owner, a lead team, a target date, an emoji, project labels and resources (links and documents). The page shows each initiative's projects and a progress rollup. An admin turns the sidebar entry on in Settings, Organisation. Only admins create and edit them. Rules: `docs/internal/decisions-T99-initiatives.md`.
- **Projects, milestones, documents and cycles.** The server creates cycles
  on a schedule and rolls open issues over. A team can set a default estimate
  for unestimated issues, the weekend days of the cycle graph, and a grace
  (in hours) in which an issue that finishes after a cycle ends still counts in
  that cycle (Settings, Teams).
  The web app has a Documents page
  (read, edit, comment, search) and lists of the documents of a project, team,
  cycle or issue. A Subscribe button on a document puts an inbox item in your
  inbox for each edit and new comment by someone else (inbox only, no mail;
  `docs/internal/decisions-T134-document-subscriptions.md`). An admin can make
  document templates (Settings, Document templates, for the org or one team);
  the New document dialog has a Template choice. Each heading of a document has
  a button that copies a link to it
  (`docs/internal/decisions-T144-document-templates.md`).
- **Insights** (sidebar): measure issues (count, effort, cycle time, lead time,
  triage time, age), slice by team, status, assignee, label, project, cycle,
  priority or period, segment by a second slice, with bar graphs, scatterplots,
  a table of the same numbers and CSV. `GET /insights` in the API.
- **Dashboards** (sidebar): pages of saved insights as charts, metrics and
  tables. Add an insight from the Insights page; dashboard filters apply to every
  widget. A dashboard is personal, for the workspace or for one team. Everyone
  sees numbers only for the issues they may see. `/dashboards` in the API.
- **Notifications**: email and an in-app inbox for issue changes, with
  one-click unsubscribe.
- **Outbound webhooks**: signed `POST` deliveries of change events to a
  public https URL, one team for each webhook. See
  [Webhooks](#webhooks-signed-event-delivery).
- **Attachments** in an S3-compatible store (silo), through presigned URLs.
- **Git connections** (Settings, Integrations): GitHub, GitLab and
  Bitbucket. By default an opened merge request moves an issue to the
  team's review state, and a merged one moves it to the testing state. Each
  team can change these moves (Settings, Git workflow). Checks show on the
  issue.
- **Linear import**: in the web app (Settings, Import from Linear) or with
  the command line importer. It keeps original numbers and timestamps. See
  [`importer.md`](importer.md).
- **File import**: an admin adds issues from a CSV file or a Jira CSV or JSON
  export (Settings, Import from a file), with a preview and a verify step. See
  [`import-file.md`](import-file.md).
- **MCP server** (`launchpad-mcp`): 52 tools for agents, and a `readonly` and a read-only
  `reviewer` profile. See [`mcp.md`](mcp.md).
- **Web app** (React and TypeScript) with an email one-time-code login. No
  passwords. The login API also supports native clients (there are no native
  apps yet).
- **REST API** with a published OpenAPI file
  ([`../server/api/openapi.yaml`](../server/api/openapi.yaml)), API tokens
  with scopes and a change feed (server-sent events).
- **Admin tools**: first-run setup link and checklist, agent users, sign-up
  requests and invites, platform mail settings (Postmark or SMTP), and a
  page for your own sessions.
- **Backups**: a nightly database dump, and optional encrypted off-site
  copies to S3, SFTP, WebDAV or Dropbox.

## Webhooks (signed event delivery)

An org admin adds up to 10 webhooks (Settings, Webhooks, or
`POST /api/v1/orgs/{org}/webhooks`). Each webhook belongs to ONE team and
sends the events of the resource types the admin ticks. Launchpad makes a
signing secret (`whsec_...`) and shows it once, when the webhook is made and
when it is rotated. Rules and the reasons for them:
[`internal/decisions-T90-outbound-webhooks.md`](internal/decisions-T90-outbound-webhooks.md).

### Rules for the URL

- The scheme is `https`. The host must be a public address: a name that
  resolves to a private, loopback or link-local address is refused, at save
  time and again at every delivery. There is no redirect and no proxy.
- The port is any port the URL names (443 if none). The receiver must be
  reachable from the Launchpad server on that port.
- Launchpad never stores or shows the URL in clear after the save.

### Event types

`issue.created`, `issue.updated`, `issue.deleted`, `comment.created`,
`comment.updated`, `comment.deleted`, `relation.created`, `relation.deleted`,
`attachment.created`, `attachment.deleted`, `reaction.added`,
`reaction.removed`, `project.created`, `project.updated`, `project.deleted`,
`project.update_due`, `project_update.created`, `milestone.created`,
`milestone.updated`, `document.created`, `document.updated`,
`cycle.created`, `cycle.updated`, `cycle.completed`, `cycle.deleted`, and
`ping` (sent by the Send test button, with an empty `data`).

The admin ticks resources, which are the part of the type before the dot:
`issue`, `comment`, `relation`, `attachment`, `reaction`, `project`,
`project_update`, `milestone`, `document`, `cycle`. (`project.update_due` is
in `project`.)

To get only some events, tick event types too (`eventTypes` in the API, "Only
some events" on the page). With none ticked the webhook gets every event of its
resources. A type must belong to a ticked resource.

NOT delivered: org-level events (statuses, labels, products, views, org
settings, members and access, chat services, push, guidance, team events,
webhook changes); a relation between issues of two different teams (one
webhook sees one team); a project or document that has no team (org-level);
and events from before the webhook was made.

### The body

```json
{
  "id": "0192a8e4-6f10-7c2b-8d3a-5e4f6a7b8c9d",
  "type": "issue.updated",
  "createdAt": "2026-11-19T10:15:30.123Z",
  "orgId": "0192a8e4-0000-7000-8000-000000000001",
  "teamId": "0192a8e4-0000-7000-8000-000000000002",
  "seq": 1234,
  "entity": { "type": "issue", "id": "0192a8e4-0000-7000-8000-000000000003" },
  "actorId": "0192a8e4-0000-7000-8000-000000000004",
  "data": {
    "id": "0192a8e4-0000-7000-8000-000000000003",
    "identifier": "ORB-12",
    "teamId": "0192a8e4-0000-7000-8000-000000000002",
    "stateId": "0192a8e4-0000-7000-8000-000000000005",
    "fromStateId": "0192a8e4-0000-7000-8000-000000000006",
    "toStateId": "0192a8e4-0000-7000-8000-000000000005",
    "changes": ["stateId", "sortOrder"]
  }
}
```

A ping:

```json
{"id":"6f1c2f0e-2a53-4c1e-9d6b-0a1b2c3d4e5f","type":"ping","createdAt":"2026-11-19T10:15:30Z","orgId":"0192a8e4-0000-7000-8000-000000000001","teamId":"0192a8e4-0000-7000-8000-000000000002","seq":0,"entity":{"type":"webhook","id":"0192a8e4-0000-7000-8000-000000000007"},"actorId":null,"data":{}}
```

`id` is the delivery id (the same as the `Launchpad-Delivery` header).
`actorId` is null for an event no person made (the update reminder job, the
cycle job). `data` never holds a title, a name or text: it holds ids, the
issue identifier, the names of changed fields and a few fixed words. To read
the text, call the REST API with a token. The keys of `data` by event (a key
that does not apply to the change is absent):

| Event | Keys of `data` |
| --- | --- |
| `issue.created` | `id`, `identifier`, `teamId`, `stateId`, `assigneeId` |
| `issue.updated` | `id`, `identifier`, `teamId`, `changes`, `stateId`, `fromStateId`, `toStateId`, `assigneeId`, `fromAssigneeId` |
| `issue.deleted` | `id`, `identifier`, `teamId` |
| `comment.*` | `id`, `issueId`, `documentId` |
| `relation.*` | `id`, `issueId`, `relatedIssueId` |
| `attachment.*` | `id`, `issueId`, `kind` |
| `reaction.*` | `id`, `targetType`, `targetId`, `emoji` |
| `project.created`, `project.deleted` | `id` |
| `project.updated` | `id`, `changes` |
| `project.update_due` | `projectId`, `leadId` |
| `project_update.created` | `id`, `projectId` |
| `milestone.*` | `id`, `projectId`, `changes` (updated only) |
| `document.*` | `id`, `projectId` (created), `changes` (updated) |
| `cycle.created`, `cycle.deleted` | `id`, `teamId` |
| `cycle.updated` | `id`, `changes` |
| `cycle.completed` | `id`, `teamId`, `reason` |

`changes` is a list of field names. `reason`, `kind` and `targetType` are
fixed lowercase words. `emoji` is one emoji.

**Versioning.** New keys can be added to `data` and to the envelope at any
time. Ignore a key you do not know. A key is never renamed or removed inside
`Launchpad-Webhooks/1`.

**Order.** `seq` orders the events of one org: a bigger `seq` happened later.
Delivery order is NOT guaranteed (a retry can arrive after a newer event).
Use `seq` (or `createdAt`) to ignore a stale event.

**Duplicates.** Delivery is at least once. Drop a repeat by its
`Launchpad-Delivery` value: it is the same on every retry of one delivery.

### Headers

| Header | Value |
| --- | --- |
| `Launchpad-Signature` | `t=<unix seconds>,v1=<hex>[,v1=<hex>]` |
| `Launchpad-Event` | the event type, for example `issue.updated` |
| `Launchpad-Delivery` | the delivery id, the same on every retry |
| `Content-Type` | `application/json` |
| `User-Agent` | `Launchpad-Webhooks/1` |

### Verify the signature

`v1` is the lowercase hex of HMAC-SHA256 over the text `<t>.<raw body>`, with
the whole secret string (`whsec_...`) as the key. Within 24 hours of a
rotation there are TWO `v1` values (the new secret, then the old one): accept
the delivery when ANY of them matches. Rules for a receiver:

1. Use the raw request bytes. Do not parse the JSON and write it again.
2. Split the header on `,`, then each part on the first `=`.
3. Compare in constant time.
4. Refuse a `t` more than 5 minutes from your clock, past or future (a small
   future skew is fine).
5. Each retry has a NEW `t` and a new signature, with the same body and the
   same `Launchpad-Delivery`. Do not use `t` to detect a duplicate.

Node.js (the Python sample below checks the same):

```js
const crypto = require('crypto');

// rawBody: the request bytes as received (a Buffer), NOT re-serialised JSON.
function verify(rawBody, header, secret, nowSec = Date.now() / 1000) {
  let t = null;
  const sigs = [];
  for (const part of header.split(',')) {
    const i = part.indexOf('=');
    if (part.slice(0, i) === 't') t = part.slice(i + 1);
    if (part.slice(0, i) === 'v1') sigs.push(part.slice(i + 1));
  }
  if (!/^\d+$/.test(t || '') || Math.abs(nowSec - Number(t)) > 300) return false;
  const want = crypto.createHmac('sha256', secret).update(`${t}.`).update(rawBody).digest();
  return sigs.some((s) => {
    const got = Buffer.from(s, 'hex');
    return got.length === want.length && crypto.timingSafeEqual(got, want);
  });
}
```

Python:

```python
import hashlib, hmac, time

def verify(raw_body: bytes, header: str, secret: str, now=None) -> bool:
    """raw_body: the request bytes as received, NOT re-serialised JSON."""
    t, sigs = None, []
    for part in header.split(","):
        k, _, v = part.partition("=")
        if k == "t":
            t = v
        elif k == "v1":
            sigs.append(v)
    if t is None or not t.isdigit() or abs((now or time.time()) - int(t)) > 300:
        return False
    want = hmac.new(secret.encode(), t.encode() + b"." + raw_body, hashlib.sha256).hexdigest()
    return any(hmac.compare_digest(s, want) for s in sigs)
```

Go:

```go
package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"strconv"
	"strings"
	"time"
)

// Verify reports whether header (the Launchpad-Signature value) matches rawBody.
// rawBody is the request bytes as received, NOT re-serialised JSON.
func Verify(rawBody []byte, header, secret string, now time.Time) bool {
	var t string
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, _ := strings.Cut(part, "=")
		switch k {
		case "t":
			t = v
		case "v1":
			sigs = append(sigs, v)
		}
	}
	sec, err := strconv.ParseInt(t, 10, 64)
	if err != nil || math.Abs(float64(now.Unix()-sec)) > 300 {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(t + "."))
	mac.Write(rawBody)
	want := mac.Sum(nil)
	for _, s := range sigs {
		if got, err := hex.DecodeString(s); err == nil && hmac.Equal(got, want) {
			return true
		}
	}
	return false
}
```

A test vector (the server test `TestWebhookSignatureKnownAnswer` pins the
same values; the three samples above were run against it). The body is exactly
this text, with no newline at the end:

```
body    {"id":"6f1c2f0e-2a53-4c1e-9d6b-0a1b2c3d4e5f","type":"ping","seq":0}
secrets whsec_testsecret0123456789 (current), whsec_oldsecret0123456789 (previous)
header  t=1700000000,v1=984d52de4acb2959008716d3f5c12dabef3ecf6c4ba76eedfe3ec1e88d37a309,v1=4899bd73e8f3fce2350fe0bbef5366294f63d26be1ea9360c486718715fc1964
```

### What Launchpad expects back

- Any `2xx` is success. Answer fast: the timeout is 10 seconds. Do the work
  after you answer.
- A `3xx` is a failure and is dead at once. Launchpad never follows a
  redirect.
- `410` is dead at once (the receiver says it is gone). Other `4xx` (400,
  401, 403 and so on) are dead at once: the same body would fail again.
- `404`, `408`, `425`, `429` and any `5xx` (and a network error or timeout)
  are retried. A `429` honours `Retry-After` (up to 1 hour).
- Retries come after 1 minute, 5 minutes, 30 minutes, 2 hours and 12 hours.
  After the fifth retry fails the delivery is `dead`. A delivery older than
  24 hours is dropped.
- At most 1000 deliveries per webhook per hour. More are dropped and counted
  in the log as skipped.
- After 10 dead deliveries in a row (a delivered one or a successful test
  resets the count) Launchpad switches the webhook off and says so on its row
  (`autoDisabledAt`). Waiting deliveries are kept and skipped; switch the
  webhook on and send them again. The delivery log in Settings, Webhooks shows
  the state, the status code and the attempts of each delivery (never a body)
  for 30 days. It has a filter by state and pages of 50.
- A dead or skipped delivery can be sent again from the log (`POST
  .../deliveries/{delivery}/redeliver`). It keeps its `Launchpad-Delivery` id and
  its body; it is signed anew. A redelivered event keeps its original `seq` and
  `createdAt`, so it can arrive after newer events. Receivers must dedupe on
  the delivery id and must not assume any order (`seq` orders events).
- Rotate the secret with Rotate secret. For 24 hours deliveries carry both
  signatures, so the receiver can switch without a gap.
