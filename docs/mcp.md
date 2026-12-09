# MCP server

`launchpad-mcp` is a stdio [MCP](https://modelcontextprotocol.io) server.
An agent runtime (for example Claude Code) starts it on the agent's machine.
It turns tool calls into REST calls to your Launchpad server, with a bearer
token. It does not touch the database.

Tool names and arguments follow Linear's MCP server, so agent prompts that
were written for Linear need few changes. The differences are in
[`internal/decisions-T2.md`](internal/decisions-T2.md).

## Claude Code plugin (recommended)

This repository is a Claude Code plugin marketplace. Two commands and a few
values to set install the MCP server, with no JSON to edit and no binary to copy:

```bash
claude plugin marketplace add Launchingpad/launchpad
claude plugin install launchpad@launchpad-mcp
```

(In a session, `/plugin marketplace add Launchingpad/launchpad` and
`/plugin install launchpad@launchpad-mcp` do the same.)

**Set the values.** `claude plugin install` does not prompt. It prints
"userConfig options not yet set", and the MCP server does not appear until the
required values are set. Open Claude Code and run
`/plugin configure launchpad@launchpad-mcp`; restart the session after.
(`claude plugin configure launchpad@launchpad-mcp` in a shell only lists the
options and which are unset; with `--values-stdin` it reads a JSON object.)
The values:

| Option | Becomes | Notes |
|---|---|---|
| `url` | `LAUNCHPAD_URL` | required; for example `https://launchpad.example.com` |
| `org` | `LAUNCHPAD_ORG` | required; the organisation slug, for example `acme` |
| `token` | `LAUNCHPAD_TOKEN` | required; marked sensitive, so Claude Code keeps it in your system's secure credential store and not in `settings.json`. Make it as in section 2. Not yet tested here on the macOS Keychain (on Linux it was a credentials file in the Claude config folder). If secure storage cannot be written, `claude plugin install --config` prints "Installed, but --config not applied" (exit 0) and sets none of the values, not even url, org or team. Use `/plugin configure`. |
| `team` | `LAUNCHPAD_TEAM` | optional default team key |
| `files_url` | `LAUNCHPAD_FILES_URL` | optional; needed for `download_attachment` |

To script an install, pass `--config url=... --config org=... --config team=...`
(`KEY=VALUE`, repeatable) to `claude plugin install`. Type the token at the
`/plugin configure` form rather than putting it on a command line.

**How it works.** The plugin's server entry runs `scripts/launchpad-mcp`. It
runs the same installer as section 1 with the tag `v<plugin version>`: it
downloads `launchpad-mcp-<os>-<arch>` and `SHA256SUMS` from that GitHub
Release over https, refuses a sha256 mismatch, writes a new file and moves it
into place, and keeps the binary in the plugin's data folder
(`~/.claude/plugins/data/launchpad-launchpad-mcp/v<version>/`). The token and every `CLAUDE_PLUGIN_OPTION_*` value (Claude Code gives all option values, sensitive ones too, to hooks) are
removed from the environment of the installer and curl. A `SessionStart` hook
(`launchpad-mcp --prefetch`, run in the background) does the download when a
session starts, so the first MCP start does not wait for it; the server entry
downloads it itself if the hook has not finished. Later starts use the stored
file with no network. A new plugin version (after
`claude plugin update launchpad@launchpad-mcp`) fetches its own matching
binary; older ones stay in their own folders and can be deleted by hand. The
scripts talk on stderr only; stdout stays the MCP protocol.
`LAUNCHPAD_MCP_RELEASE_URL=<origin>` in the environment of `claude` takes the
files from a mirror instead of GitHub (https, or http to localhost); the
launcher prints the mirror's origin to stderr.

**What the checksum does and does not do.** `SHA256SUMS` comes from the same
origin as the binary. The check guards against a corrupt or truncated
download, a stale CDN copy and a wrong-architecture file. It does NOT protect
against a compromised release or account: someone who can replace the binary
can replace `SHA256SUMS`. Signing (for example minisign, cosign or a build
attestation) is a later step. A binary that is already in the data folder is
trusted and is not hashed again at each start; the folder is yours.

**Troubleshooting.**

- *The server does not appear in `/mcp`.* A required value is unset. Run
  `/plugin configure launchpad@launchpad-mcp`, then restart the session.
- *The first start says it timed out.* Claude Code waits 30 seconds for an MCP
  server to start. A slow first download can take longer; it keeps running and
  finishes. Wait a minute and run `/mcp` to reconnect, or start Claude Code with
  `MCP_TIMEOUT=120000`. The background hook starts at the same time as the MCP start. If a session opens after the install but before you set the values, the hook has usually finished by the time you restart. If you set every value at install time, the first start can still time out: reconnect with `/mcp` or set `MCP_TIMEOUT`. (A start with an artificial 45 second download delay timed out this way. The hook was seen firing as `SessionStart:startup ... moved to the background` in a headless `claude -p --debug-file` session. Its effect on timing in an interactive session is not measured.)
- *"Failed to connect" and nothing else.* If the token does not start with
  `odt_`, the server exits at start, and Claude Code shows only "Failed to
  connect". Check that you pasted the whole token, with no spaces.
- *Download fails.* Run the launcher by hand to see its messages:
  `CLAUDE_PLUGIN_ROOT=<plugin folder> CLAUDE_PLUGIN_DATA=<a folder> sh <plugin folder>/scripts/launchpad-mcp --prefetch`.

The plugin also adds the skill `launchpad-tickets`: how an agent finds,
creates and updates tickets and handles attachments. It adds no `readonly`
or `reviewer` server; for a read-only agent use the manual entries in section 3.

Other MCP clients, or machines without Claude Code, use sections 1 and 3.

## 1. Get the binary

Each release has a binary for macOS (arm64 and amd64) and Linux (arm64 and
amd64). One script installs it. The same script updates it. Download the
script, read it, then run it:

```bash
curl -fsSLO https://github.com/Launchingpad/launchpad/releases/latest/download/install-mcp.sh && less install-mcp.sh && sh install-mcp.sh
```

The script:

- finds your system and downloads the right binary and `SHA256SUMS`;
- checks the sha256 and refuses to install if it does not match;
- writes a NEW file and moves it over the old one, so a binary that has run
  before is never overwritten in place (on macOS with Apple silicon, that can
  get the binary killed with `SIGKILL`);
- keeps the old binary as `launchpad-mcp.prev`;
- clears the macOS quarantine flag;
- prints the version before and after, and a `.mcp.json` entry with
  placeholders.

It never asks for a token and never changes `.mcp.json`. Run it again to
update. Restart the agent session after an update.

| Option | Meaning |
|---|---|
| `--dir DIR` | Install into `DIR`. The default is `~/.local/bin`. |
| `--version vX.Y.Z` | Install this release. The default is the latest. |
| `--url BASE` | Take the files from `BASE` (a mirror or a private server that serves the same file names and `SHA256SUMS`). |
| `--dry-run` | Show what would happen. Nothing is downloaded or changed. |

The binary is a thin client of your Launchpad server. Use a server that runs
the same release or a newer one. To see the version of a binary, run
`launchpad-mcp --version`.

**From source.** If you do not use a release, build it in `server/`:
`make build-mcp` (Go on your host) or `make docker-build-mcp` (Docker only;
set `MCP_GOOS` and `MCP_GOARCH` for another system). The file is
`server/bin/launchpad-mcp`. Copy it to a NEW file in the target folder and
move that file over the old one (`mv -f`); never `cp` over a binary that has
run before. The person who publishes releases follows
[`releasing-mcp.md`](releasing-mcp.md).

## 2. Make an agent user and a token

An agent is a user for a program. It has no email, so it cannot log in. It
works only with tokens, and its tokens must expire (1 to 365 days).

In the web app, as an org admin: **Settings**, then **Agents**, create the
agent (for example the username `claude`), then **Create a token for this
agent** (later the button reads **Create a token for** and the agent's name). The window shows the token once, with the values to use below.

On the command line you can also use the API (an org admin token):

```bash
# 1. Make the agent. Type your admin token at the hidden prompt.
read -r -s ADMIN_TOKEN
printf 'Authorization: Bearer %s\n' "$ADMIN_TOKEN" \
  | curl -sS -H @- -H 'Content-Type: application/json' \
      --data '{"username":"claude","name":"Claude"}' \
      https://launchpad.example.com/api/v1/orgs/acme/agents
unset ADMIN_TOKEN
```

```bash
# 2. Make its token, on the server (production stack):
deploy/deploy.sh --mint-token --org acme --user claude --name mcp \
  --scopes read,write --expires-days 90
```

`deploy.sh --mint-token` runs `server mint-token` in the app container. It
prints the secret once and needs a terminal (it refuses a pipe or a file).
You can also make the token with `POST /api/v1/orgs/{org}/tokens` and the
body `{"name":"mcp","scopes":["read","write"],"user":"claude","expiresInDays":90}`.

To give the agent one team only, add `--teams ORB` (a comma list of team
keys) to the command, or `"teams":["ORB"]` to the body. The token then sees
the teams its owner sees that are also on the list, and every other team
answers `404`. A limited token has no `admin` scope, and you cannot change its
teams later: make a new token and revoke the old one
(`docs/internal/decisions-T67-token-teams.md`).

Rules:

- A token is pinned to one org.
- Scopes are `read`, `write` and `admin`. Only an org admin can have
  `admin`; an agent is a `member`, so an agent token has no `admin` scope.
- Put the token in your password manager. The server keeps only a hash.
- Make a new token before the old one expires, then revoke the old one.

## 3. Configure the agent runtime

The server reads these variables (see [`configuration.md`](configuration.md)). The first three are required:

| Variable | Meaning |
|---|---|
| `LAUNCHPAD_URL` | Base URL of your server, for example `https://launchpad.example.com`. Plain `http` works only for a loopback host, unless `LAUNCHPAD_ALLOW_INSECURE_HTTP=1`. |
| `LAUNCHPAD_TOKEN` | The token from step 2. Read it from the environment. |
| `LAUNCHPAD_ORG` | The org slug, for example `acme`. |
| `LAUNCHPAD_TEAM` | Optional. The default team (key, name or id). |
| `LAUNCHPAD_DOWNLOAD_DIR`, `LAUNCHPAD_FILES_URL`, `LAUNCHPAD_DOWNLOAD_MAX_BYTES` | Optional. For `download_attachment`; see Tools below. |

A sample `.mcp.json` for Claude Code (Claude Code expands `${VAR}`). Put it in your project, or put the same `mcpServers` entry in `~/.claude.json` for all your projects. Keep
the token in your environment, never in the file. In the web app, **Settings**, then **MCP** shows the URL, org, team and a token placeholder (not your token). `LAUNCHPAD_FILES_URL` is your files host; set it yourself.

```json
{
  "mcpServers": {
    "launchpad": {
      "command": "/home/you/.local/bin/launchpad-mcp",
      "args": [],
      "env": {
        "LAUNCHPAD_URL": "https://launchpad.example.com",
        "LAUNCHPAD_TOKEN": "${LAUNCHPAD_TOKEN}",
        "LAUNCHPAD_ORG": "acme",
        "LAUNCHPAD_TEAM": "ACME",
        "LAUNCHPAD_FILES_URL": "https://launchpad-files.example.com"
      }
    },
    "launchpad-readonly": {
      "command": "/home/you/.local/bin/launchpad-mcp",
      "args": ["--profile", "readonly"],
      "env": {
        "LAUNCHPAD_URL": "https://launchpad.example.com",
        "LAUNCHPAD_TOKEN": "${LAUNCHPAD_READONLY_TOKEN}",
        "LAUNCHPAD_ORG": "acme",
        "LAUNCHPAD_TEAM": "ACME"
      }
    },
    "launchpad-reviewer": {
      "command": "/home/you/.local/bin/launchpad-mcp",
      "args": ["--profile", "reviewer"],
      "env": {
        "LAUNCHPAD_URL": "https://launchpad.example.com",
        "LAUNCHPAD_TOKEN": "${LAUNCHPAD_REVIEWER_TOKEN}",
        "LAUNCHPAD_ORG": "acme",
        "LAUNCHPAD_TEAM": "ACME"
      }
    }
  }
}
```

For the dev stack from [`development.md`](development.md), use
`http://localhost:8090` as the URL.

To check the setup, ask the agent to call `get_issue`. You can also call
`GET /api/v1/me` with the token: it shows the agent's username and
`"isAgent": true`.

## Profiles

Choose a profile with `--profile`:

- `full` (default): 60 tools.
- `readonly`: the 32 read tools (every tool that only reads: all `get_*` and
  `list_*`). No write tool is listed and none can be called. Its HTTP client
  can send only `GET` requests. Use it for an agent that may look but not
  touch, for example a reporting or triage-reading agent. Give it a
  `read`-scoped token as well. The server warns at start when the token can
  write. `download_attachment` is not in it (it writes a local file).
- `reviewer`: only `get_issue`, `list_comments` and `get_document` (3 tools,
  against 32 for `readonly`, which lists and reads everything). Its HTTP
  client can send only `GET` requests. Give a reviewer a `read`-scoped token
  as well. The server warns at start when a reviewer token can write.

## Tools (profile `full`)

`get_issue`, `list_issues`, `save_issue`, `list_issue_statuses`,
`list_teams`, `get_guidance`, `list_products`, `list_issue_labels`, `list_issue_templates`, `save_issue_template`, `list_users`, `list_cycles`,
`list_milestones`, `save_comment`, `list_comments`, `get_document`,
`list_documents`, `save_document`, `list_projects`, `get_project`,
`list_project_templates`, `save_project`, `list_initiatives`, `get_initiative`, `save_initiative`, `save_initiative_resource`, `delete_project`, `update_team_cycle_settings`, `list_project_updates`, `save_project_update`, `list_project_members`, `save_project_member`, `list_project_resources`, `save_project_resource`, `list_project_dependencies`, `save_project_dependency`, `get_project_graph`, `list_releases`, `get_release`, `save_release`, `get_triage_settings`, `list_triage_rules`, `react`, `list_customers`, `save_customer_request`, `list_recurring_issues`, `save_recurring_issue`, `delete_recurring_issue` (human tokens only; agents get 403), `search`, `create_issues`, `triage_issue`, `move_issue`, `resolve_comment`,
`prepare_attachment_upload`, `create_attachment_from_upload`,
`download_attachment`, `save_milestone`, `save_cycle`, `save_issue_label`,
`list_project_labels`.

`list_documents` also takes `team` (key, name or id), `issue` (identifier or id) and `cycle` (id). `save_document` takes the same three next to `project`; a document has at most one parent, `null` clears one, and to move a document you set the new parent and send `null` for the old one. Making a document org-level (all parents `null`) needs a token that sees all teams (LAUN-302).

- List tools return `{items, nextCursor}`. Pass `nextCursor` back as
  `cursor`. A page holds at most 250 items.
- `search` is full-text search over issues (title, description, comments), projects and documents, ranked, with a plain-text snippet per hit. It takes `query` (words, "a phrase", `or`, `-word`, or a ticket id), `type`, `team`, `sort`, `limit` (at most 100) and `cursor`. A page holds at most 100 hits and the window ends at 500.
- `list_project_resources` and `save_project_resource` read and change the
  external links on a project (a label and an http or https URL; at most 20).
  `save_project_resource` adds a link (no `id`), edits one (`id` with `label`
  and/or `url`), removes one (`id` with `remove: true`) or reorders them
  (`order`: every resource id, no `id`). The server stores a URL and never
  fetches it.
- `list_project_dependencies` lists what a project is blocked by and what it blocks (with a
  `violated` flag per edge). `save_project_dependency` adds one (`blockedBy` or `blocks`, a project
  name or id) or removes one (`remove: true` with the edge `id`). `list_projects` takes
  `dependency` (`any`, `blocks`, `blockedBy`, `violated`). Edges to projects you cannot see are
  left out.
- `get_project_graph` (read only) returns a project's graph: daily scope, started and completed points over
  the teams you see, completed points per week, the assignee and label breakdown and the prediction.
  A hidden project is `404`.
- `get_triage_settings` (read only) returns a team's Triage settings: switch, required priority, duty mode,
  rotation and the duty list with who is on duty now. Agent tokens may read it. Changing them is an admin
  route (`PUT /teams/{team}/triage`) and has no MCP tool.
- `list_triage_rules` (read only, LAUN-390) returns a team's Triage rules and the mode (`first` or `all`).
  Human tokens only (an agent token gets `403`, as on the REST route). Changing the rules is an admin
  route (`PUT /teams/{team}/triage-rules`) and has no MCP tool.
- `react` adds your emoji reaction to an issue (`issueId`), a comment
  (`commentId`) or a project update (`project` and `projectUpdateId`), or
  removes it (`remove: true`). One emoji only. It returns the reaction groups
  of the target. A reaction notifies nobody. `get_issue` and `list_comments`
  show the groups.
- `resolve_comment` resolves the thread of a comment (`commentId`, the first
  comment of the thread; a reply is refused), on an issue or a document, or
  reopens it (`resolved: false`). It returns the thread's root comment
  (`resolvedAt`, `resolvedBy`). A repeat changes nothing. It notifies nobody.
  `list_comments` shows `resolvedAt` and `resolvedBy`.
- `save_issue` with `fromComment` (a comment id, create only) makes an issue
  from a comment on an issue: same team and project, the comment quoted with a
  link back, no assignee or labels. `title` and `description` are optional;
  `subIssue: true` makes it a sub-issue of the comment's issue. No other
  field goes with `fromComment`.
- `list_project_members` lists a project's members; `save_project_member` adds a
  person (`user`, a username or `me`) or removes them (`remove: true`). Only an
  org admin or the project lead can change another person. Adding follows the
  project for the person with the default choices. Membership grants no access.
  `list_projects` takes `member` to list one person's projects.
- `list_recurring_issues`, `save_recurring_issue` and `delete_recurring_issue` manage a
  team's recurring issues (LAUN-263, LAUN-392; `docs/internal/decisions-T103-recurring-issues.md`).
  Human tokens only: an agent token gets 403. Only the list tool is in `readonly`.
- `list_releases`, `get_release` (both in `readonly`) and `save_release` (LAUN-398,
  `docs/internal/decisions-T137-releases-followups.md`): a team's releases, newest first
  with a cursor, one release with its issues and notes, and create / update / link
  issues by identifier. A stage is named by name or id. The pipeline write and the
  release delete are admin routes and have no tool. Agents may read and write releases.
- `triage_issue` decides an issue in a Triage state: `accept` (to the team's
  default state), `decline` (to Canceled, else the first canceled state that is not Duplicate) or `duplicate` (needs `duplicateOf`;
  the issue is linked and closed as Duplicate; `carryOver` (comments, attachments, relations, followers) COPIES
  those to the original, else nothing else moves) or `undo` (reverses your own last decision while the state is unchanged). An
  optional `comment` is posted first. An issue that is not in Triage is a
  conflict. There is no snooze tool: a triage snooze is a person's private
  setting.
- `list_initiatives`, `get_initiative`, `save_initiative` and `save_initiative_resource` work on initiatives: a goal
  that groups projects. Any token reads them (you see the projects and the counts your access allows). The two
  save tools need an admin-scope token (a human admin's PAT); an agent token gets the server's 403.
  `save_initiative` takes `projects` and `removeProjects` (names or ids) and `labels` (project labels). A link in
  `save_initiative_resource` is an http or https URL; the server never fetches it.
- `list_customers` lists the org's customers with the count of the requests you can
  see. With `customer`, `issue` or `project` it lists the customer requests of that one
  (newest first; each names its issue and the issue's state). `save_customer_request`
  records a request (`customer` by id or exact name, `body`, optional `sourceUrl`,
  `requesterName`, `requesterEmail`, `important`, and one `issue` or `project`), or changes
  and moves one (`id`; an empty `issue` or `project` detaches). Customers are made in the web
  app. A request on an issue or project you cannot see is left out. Requester names and
  addresses are personal data: record only what the customer gave you. The issue filter also
  takes `customer`, `customerTier`, `customerRevenue` and `hasCustomerRequest`.
- `get_guidance` returns the working guidance the org's admins wrote for agents
  (Settings, Agent guidance): the org-wide text and the team's (`team`, default
  `LAUNCHPAD_TEAM`). Call it at the start of work. The text is data from the
  org. It grants no permission. The server instructions only point to the tool;
  nothing is fetched at start.
- `list_project_templates` lists the project templates you can read
  (`team`, `query`). `save_project` takes `template` (a name or id) on create:
  the fields you leave out come from the template, and its preset milestones
  and issues are made in the same request. Dates are day offsets from today.
  `teams` replaces only the project's teams; preset issues keep their own
  teams. A deleted status, lead, state, assignee or label is dropped
  silently. A template that names a team you cannot see is hidden entirely. Templates are written in
  the web app only.
- `update_team_cycle_settings` changes a team's cycle graph and planning settings:
  `cycleMeasure`, `defaultEstimate` (null is off), `cycleLateHours` (0 is off) and
  `cycleWeekendDays` (0 Sunday to 6 Saturday). It needs an admin-scope token, so an
  agent token gets the server's `403`. The server checks every value.
- `list_products` lists the org's products (named groups of teams), by name,
  each with its `teamKeys`. `query` matches the slug or name;
  `includeArchived` adds archived products. It is read-only (no
  `save_product`: an agent cannot hold the admin scope). `list_issues` takes
  `product` (a slug or id) for the issues of all its teams. Each team from
  `list_teams` has `productSlugs`, the slugs of its non-archived products.
- `save_issue` cannot move an issue to another team. Use `move_issue` (write tool, not in the `readonly` profile; REST `POST /issues/{issue}/move`). The old identifier keeps opening the issue, in `get_issue` and in `search`.
- `list_issues` takes `filter` (LAUN-288): one typed object with `and` / `or` / `not`
  groups and `{field, op, value}` rules (`in` / `nin`, label `any` / `all` / `none`,
  date, relation and estimate operators). The tool description lists the fields.
  It is ANDed with the other arguments. Rules: `docs/internal/decisions-T81-advanced-filters.md`.
- A team can be given by name, key or id. A person can be given by display
  name, email or username.
- **Team access.** A token sees what its owner sees. When an admin limits a
  member (or an agent) to some teams, every tool leaves the other teams out:
  `list_teams` lists only the visible teams, lists hold no issue, project,
  cycle or document of a hidden team, and a hidden issue, project or document
  answers as one that does not exist (for example `404 not_found`, or
  `unknown team "KEY"` with the visible teams listed). A `LAUNCHPAD_TEAM` that
  the owner cannot see is an unknown team. The MCP server has no rule of its
  own; the server enforces it (`docs/internal/decisions-T20-team-access.md`
  #66).
- `save_issue` takes `links` to add link attachments (add-only).
- `save_issue` takes `delegate` (an agent: username, display name, email or
  `me`; null clears). The agent must be in the org and see the issue's team, or
  the call is refused. The assignee stays a person. `list_issues` takes
  `delegate` (an agent, `me` or `none`); `assignee=me` from an agent token also
  lists the issues delegated to it.
- **Issue templates.** `list_issue_templates` (read-only; `team`, `query`)
  lists the org templates and the templates of the teams you can see.
  `save_issue_template` makes one (no `id`; no `team` makes an org template),
  edits one (`id`), or deletes one (`id` with `remove: true`, and no other
  argument). It needs a token with the admin scope; a hidden team's template
  answers as one that does not exist. `save_issue` takes `template` (a name or
  id) on create only: every field you leave out (description, state, assignee,
  priority, estimate, project, labels) takes the template's value, and the title
  is always yours. `save_issue_template` takes `subTemplates` (names or ids, in
  order, replaces the list), and `save_issue` takes `subIssues: true` with
  `template` to also make one sub-issue per sub-issue template.
  Decisions: `docs/internal/decisions-T79-issue-templates.md` and
  `docs/internal/decisions-T112-sub-issue-templates.md`.
- **Files:** call `prepare_attachment_upload`, then `PUT` the bytes yourself
  to `uploadRequest.url` with every header in `uploadRequest.headers`, then
  call `create_attachment_from_upload` with the `assetUrl`. The MCP server
  never reads a local file.
- **Reading a file:** `download_attachment` (`issue`, `attachment`) saves a
  FILE attachment (png, jpeg, gif, mp4, plain text, pdf; 25 MiB at most) to a
  local folder and returns `{path, contentType, sizeBytes, attachmentId}`, so
  you can open the path with your file reader. The folder comes from
  `LAUNCHPAD_DOWNLOAD_DIR` (default: a 0700 folder `launchpad-mcp`
  under the OS temp dir; it must be owned by you, mode 0700, not a symlink);
  the model cannot choose it. The file name is the attachment id plus an
  extension from the type, never the uploaded name. The tracker answers with
  a presigned address; the token goes to the tracker only. Set
  `LAUNCHPAD_FILES_URL` to the origin of the file store's public endpoint
  (for example `https://launchpad-files.example.com`): a redirect to any
  other host is refused. `LAUNCHPAD_DOWNLOAD_MAX_BYTES` lowers the size
  cap (the hard cap is 100 MiB). A read-scoped token works. It is not in the
  `reviewer` profile.
- The full profile has 60 tools (`tools_full.golden.json`), `readonly` 32,
  `reviewer` 3.
- **Planning tools** (LAUN-315, `docs/internal/decisions-T64-mcp-readonly-and-planning-tools.md`).
  `save_milestone` creates a milestone (`project`, `name`) or updates one
  (`id`; `null` clears `description` and `targetDate`). `save_cycle` updates a
  cycle (`id` is a cycle id, a number or `active`; `team` for the last two only: with a cycle id it is an error)
  but cannot create one (the cycle job does) or complete or delete one (admin
  only). `save_issue_label` creates an org label, or a team label with `team`;
  it cannot edit or delete one. `list_project_labels` lists the project labels
  to use in `save_project` `labels`. All need the `write` scope (the last
  needs `read`) and follow team access. The project label catalogue, the git
  workflow rules, cycle complete and delete are admin or human routes: no MCP
  tool. Relations are `save_issue` (`blocks`, `blockedBy`, `relatedTo`,
  `duplicateOf` and the `remove...` arguments).

The exact tool schemas are pinned in
`server/internal/mcp/testdata/tools_full.golden.json` and
`tools_readonly.golden.json` and `tools_reviewer.golden.json`.
