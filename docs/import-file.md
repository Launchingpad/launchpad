# Import from a CSV or Jira file

An org admin can add issues from a file: Settings, Import from a file. It
reads a CSV file, a Jira CSV export or a Jira JSON export. It never calls Jira
and never takes a Jira key. The Linear import is a different feature
([`importer.md`](importer.md)). Rules and every choice:
`docs/internal/decisions-T102-file-import.md`.

## What it does

- All issues go into one team you pick. Each gets the next number of that team.
  Numbers in the file are never used as issue numbers.
- It makes no users, no logins and sends no mail. Nobody is notified, and no
  event is written, so the import does not flood the feed.
- **Preview** is the real import, rolled back, so its counts are the real
  counts. **Import** turns on after a preview of the same file and settings.
  **Verify** checks that every id of the file is in Launchpad.
- Limits: 10 MiB, 5,000 rows, 200 columns, UTF-8 text (a BOM is fine). No zip or
  other archive. A cell longer than 64 KiB drops its row.
- Issue dates are the import date. Created and updated dates in the file are
  not read, and a Done issue gets the import time as its completed time.
- Each issue made from a row with an ID ends its description with one line,
  `Imported from <source> <ID>`, so the Jira key stays visible. It is added when
  the issue is made, never to an existing one.
- Import cannot be undone. Nothing is deleted by a re-run. By default a re-run never
  changes an issue it made. The option `updateExisting` (off by default) changes
  existing issues of the same team that the ID column finds: only the cells the
  file fills in (an empty cell never clears a value), labels are added and never
  removed, issues of another team or archived issues are left alone and counted
  as `updateRefused`. No event is written and nobody is notified.
- A cell that starts with `=`, `+`, `-` or `@` is kept as plain text. The
  importer never runs it.

## Columns

The first row names the columns. Names are not case sensitive.

| Field | Header names found by themselves | Notes |
|---|---|---|
| ID (external id) | `id`, `key`, `external id` (Jira: `Issue key`) | Makes a second import skip issues it made before. |
| Title (required) | `title`, `summary`, `name` | Cut at 500 characters. |
| Description | `description`, `body` | Text only; Jira wiki markup is not converted. |
| Status | `status`, `state` | See "Statuses". |
| Assignee | `assignee`, `assigned to` | Email or username of a member. |
| Labels | `labels`, `label`, `tags` | One column with commas, or several columns of the same name (Jira). |
| Priority | `priority` | `0` to `4`, or urgent/highest, high, medium, low/lowest. |
| Parent | `parent`, `parent id`, `parent key` | The ID of another row, or of an earlier import. |
| Due date | `due date`, `due` | `YYYY-MM-DD`, or Jira `15/Nov/26 12:00 AM`. |
| Estimate | `estimate`, `points`, `story points` | Whole points, 0 to 1000. |
| Issue type (Jira CSV and JSON) | `Issue Type` | Becomes a label if that label exists, or if you tick "Make labels". |
| Epic link (Jira CSV) | `Epic Link`, `Custom field (Epic Link)` | The parent, when `Parent` is empty. |

If a header is not found, name it in "Maps and options", Column map, for
example `title = Name of the task`. A comma, semicolon or tab separator is found
by itself.

**Jira CSV:** choose "Jira CSV export". It reads `Issue key`, `Issue id`,
`Summary`, `Status`, `Assignee`, `Labels` (one column for each label),
`Priority`, `Parent`, `Due date` and the story point column. Jira's `Parent`
holds the parent's issue id or key; both work. **Jira JSON:** choose "Jira JSON
export" and upload the answer of the search or issue list API (`{"issues": [...]}`
or a plain array). Descriptions in Jira's document format are made plain text. The JSON has no
story points and no epic link (Jira names those fields per site), so use the
CSV export if you need them.

## Statuses, people, labels

- **Status:** the column value is matched to a state of the team by the Status
  map, then by name, then by common words (To Do and Open mean an unstarted
  state, In Progress a started one, Done and Closed a completed one, Won't do a
  canceled one). A value that matches nothing uses the team's default state and
  is listed, so you can add a line to the Status map and preview again.
- **People:** matched to an existing member by email, then username. Add lines
  to the Person map (`Jane Doe = jane`) for the rest. An issue with no match has
  no assignee, and the preview lists the values. Invite people first if they
  should be assigned.
- **Labels:** matched by name. A label that does not exist is left off unless
  you tick "Make labels that do not exist yet" (it makes org labels).

## Large projects and several files

One file holds at most 5,000 rows. For a bigger Jira project, split the export
(for example by a JQL filter on the key range or the created date) and import the
files one after the other with the **same source name**. Parents first: a parent
that is in a later file cannot be linked from an earlier one, because the child
is imported before its parent exists (it is listed as an unresolved parent). Put
epics and parent issues in the first file, or import the files in an order where
each parent comes before its children.

An import takes about 3.5 seconds for 5,000 rows. The server stops a request
after 60 seconds, and an import that waits more than 10 seconds for a lock (for
example another import of this org) stops with `503` and writes nothing. Behind
nginx, only this one path accepts an upload of up to 11 MiB; the rest of the API
keeps its 2 MiB limit.

## Running it again

With an ID column, every row is remembered under the **source name** (`csv`
or `jira` by default, or one you type). If a connection drops before you see the answer, run **Verify** (with an ID
column) or look at the team before you retry (without one). A second import of the same file makes
nothing new and **never changes** an issue that exists (edits made in
Launchpad are safe). An issue deleted in Launchpad is made again. Use a different
source name for a file from a different system, so ids never meet. With no ID
column, every import makes every issue again.

## API

`POST /api/v1/orgs/{org}/import/file`, multipart, admin scope, not for agent
users. Part `options` (JSON) first, then part `file`. See `api/openapi.yaml`
(`importFile`). Example:

```bash
curl -s -H "Authorization: Bearer $TOKEN" \
  -F 'options={"team":"ORB","mode":"dry_run","preset":"jira"};type=application/json' \
  -F 'file=@jira-export.csv' https://tracker.example.com/api/v1/orgs/acme/import/file
```

The answer holds counts, the distinct unmatched values (at most 50), and row
errors with a line number and a fixed reason. It never repeats file content.

## Not included

These are not imported: comments, attachments, issue links, sprints, versions,
worklogs, history, projects, milestones and cycles, created and updated dates,
reporter, components, and Jira custom fields (except the story point and epic
link columns of the CSV). There is no live Jira connection and no command line
version. See `docs/internal/decisions-T102-file-import.md`.
