# T81 decisions (LAUN-288): advanced issue filters

The issue list gets ONE typed filter object: multi-value fields, negation, label
operators, date operators and nested AND / OR groups. The wire shape is in
`server/api/openapi.yaml` (`IssueFilter`, `listIssues`, `searchIssues`). The owner's
standing rule applied: where the ticket left a choice open, the builder chose
and listed it here. No migration is needed (a saved view already holds an
opaque `filters` object, T58 #2), so this MR holds no number from the strict
migration order (0054 to 0070 are reserved by open MRs; 0071 stays free). LAUN-393: on develop today 0054 to 0069 do not exist and
0070 is team_automations; `server/db/migrations` is the authority for a number.

## The object

1. **One schema, three carriers.** The filter is a JSON object. It travels as
   the `filter` query parameter of `GET /issues` (JSON text), as the `filter`
   member of the body of `POST /issues/search` (for a filter too long for a
   URL), as the `filter` argument of the MCP tool `list_issues`, as the `f`
   parameter of the web URL, and as `config.filters.adv` of a saved view.
2. **Node.** A group is `{"and": [node, ...]}`, `{"or": [node, ...]}` or
   `{"not": node}`; a rule is `{"field": F, "op": O, "value": V}`. A node has
   exactly one shape; an unknown key, an empty group or a wrong value type is
   `400 validation_failed` (the text names the field, never a stored row).
   The root may be a bare rule.
3. **Fields and operators.**

   | field | operators | value |
   |---|---|---|
   | `assignee`, `createdBy` | `in`, `nin` | usernames, `me`, `none` |
   | `subscriber` | `in`, `nin` | `["me"]` only (others' subscriptions are private) |
   | `state` | `in`, `nin` | state names or ids |
   | `stateType` | `in`, `nin` | the six kinds |
   | `team` | `in`, `nin` | team keys or ids |
   | `product` | `in`, `nin` | product slugs or ids |
   | `project` | `in`, `nin` | project names, ids or `none` |
   | `milestone` | `in`, `nin` | milestone ids or `none` |
   | `cycle` | `in`, `nin` | number, `active`, cycle id or `none` |
   | `parent` | `in`, `nin` | issue identifiers, ids or `none` |
   | `priority` | `in`, `nin` | 0 to 4, or `none`, `urgent`, `high`, `medium`, `low` |
   | `estimate` | `in`, `nin`, `lt`, `lte`, `gt`, `gte` | integers (`in` also `none`) |
   | `label` | `any`, `all`, `none` | label names |
   | `createdAt`, `updatedAt`, `completedAt`, `dueDate` | `before`, `after`, `lastDays`, `month`, `quarter`, `set`, `unset` | see #6 |
   | `blocked`, `blocking`, `duplicate`, `hasChangeRequest`, `hasLink`, `hasFile` | `is` | `true` or `false` (T131) |
   | `addedToCycleAt` | the date operators | as the dates (T131) |
   | `query` | `contains` | text |

4. **Negation is exact.** Every rule compiles to a positive predicate `P`;
   `nin` and `none` and `unset` and `not` mean `NOT COALESCE(P, FALSE)`. So
   "assignee is not alice" includes the unassigned issues, and "label none of
   bug" includes an issue with no label. `in` with `none` mixes (`["me","none"]`
   is mine or unassigned).
5. **Flat parameters keep working.** They are unchanged. A `filter` is joined to
   them with AND, so an old link and a new filter combine.
6. **Dates.** `before` is `<` and `after` is `>=` (day precision: "after
   2026-11-01" includes that day; the same reading as the flat `createdAt`,
   "on or after"). The value is an ISO-8601 duration (`-P7D`), a timestamp or a
   date (UTC). `lastDays` takes 1 to 3660 and means from `now - N days` on (for
   `dueDate`: from today minus N up to today). `month` is `YYYY-MM` and
   `quarter` is `YYYY-Qn`, both UTC calendar ranges. `now` is fixed per request
   (read when the filter is parsed). It is NOT fixed along a cursor chain: each
   page request reads it again, so `lastDays` and a duration can move between pages. `set` / `unset` take no value.
7. **Relations.** `blocked`: an open blocker (the T61 rule). `blocking`: this
   issue blocks an open issue. `duplicate`: a `duplicate_of` relation, either
   direction. Another issue counts only when its team is visible to the caller.
   `hasChangeRequest`: any `mr_links` row.

## Rules and caps

8. **One compiler, parameters only.** `internal/tracker/issuefilter.go` turns
   the parsed tree into one boolean SQL text. Every value is a bind parameter.
   The only text spliced in comes from fixed tables (a column, an operator, a
   keyword). The text goes into the list WHERE next to `i.org_id = $1` and the
   team predicate, so a filter can only narrow the rows the caller may read.
   Each sub-select carries `/* scope: ... */` and the team / project predicate
   of the row it names (T20 #36, #40). A hidden team, project, milestone, cycle,
   parent or blocker matches nothing and names nothing: `team in [<hidden>]`
   gives an empty list, as an unknown team; `team nin [<hidden>]` gives the
   visible rows. A cross-org id gives the same (no row of another org is read).
9. **Caps.** Text at most 16 KiB; depth at most 4 (the root group is 1); at most
   50 nodes in all; at most 20 children per group (an `or` is not unbounded);
   at most 50 values per rule, each at most 200 characters, no NUL; at most 3
   `query contains` rules (each scans title and description). The list
   query has a 15 second statement timeout (T131 #6). A rule
   `value` of another type is `400`.
10. **A reference that does not exist is `400`** for `cycle` and `parent` (as
    the flat filters). A name or slug that matches nothing (state, label,
    project, product, user) just matches nothing, as the flat filters.
11. **No new table, no event, no secret.** The filter is not stored by the list
    routes. The saved view route keeps its own rules (T58): the server still
    treats `filters` as an opaque object; the web writes the object under
    `adv` and ignores a value it does not know.

## Routes

12. **`GET /issues?filter=<json>`** (read scope). **`POST /issues/search`**
    (read scope, body `{filter, orderBy, includeArchived, archived, full,
    limit, cursor}`, same answer as the list, no `Idempotency-Key` because it
    changes nothing). Both have a rule in `teamrules.go` (`list`, resource
    `issue`, Refs include `filter`). Agents may use both (a read).
13. **MCP.** `list_issues` gets a `filter` argument (an object, or JSON text
    from a client that serialises it). `cmd/mcp` still calls REST only.

## Web

14. **Length.** nginx refuses a long request line, and percent-encoding grows the
    filter. The web writes `f` only up to about 3000 encoded bytes; the builder
    refuses a longer filter (message in the dialog) because a page whose filters
    come from the URL would lose it. A filter loaded from a saved view or a pasted
    link that is longer is sent as `POST /issues/search` (the flat list filters
    go into the body as `and` rules; `involved` has no rule, so it stays a GET).
    The server cap stays 16 KiB for API and MCP callers. The builder applies the
    server caps first: a "None of" group costs two levels (`not` + `or`), and
    Apply is off with a message while the filter would be refused. A rule with no
    value is left out, and the dialog lists which. Values are split at commas, so
    a name that holds a comma cannot be filtered by name (use its id).
15. **The URL.** `f=<json>` holds the advanced filter (the plain chips keep
    their own parameters). `parseFilters` and `writeFilters` round-trip it; a
    bad `f` is dropped. `toApiQuery` sends it as `filter`. The filter bar gets
    an "Advanced" button that opens a builder: a root group (All / Any), rules
    (field, operator, value), nested groups, and Remove. A saved view keeps
    `adv` inside `config.filters`.

## Choices the ticket left open (all taken on the builder's recommendation)

- A `not` group exists besides the `nin` operator (cheap, and it makes every date
  and relation rule negatable).
- `milestone` takes ids only (a name is not unique outside its project); the
  web builder is not offered a milestone name field.
- "Added to cycle" (planned vs after start) is NOT built: no row records when an
  issue joined a cycle. Follow-up: a recorded join time.
- "Links" is `hasChangeRequest` only (merge request links); an attachment link
  filter is a follow-up.
- Subscriber is `me` only. A "subscribed by" filter for another person would
  expose a private row (T13 #32).
- Web: the builder offers the fields with a known value picker (state, assignee,
  creator, priority, label, project, dates, relations, estimate, text); team,
  product, cycle, parent, milestone and stateType are typed as text.
- Merge order: none (no migration).

## Follow-ups (file as tickets)

- "Filters: added-to-cycle (record join time)".
- "Filters: attachment-link filter".
- "Filter builder: value pickers" (members, labels, projects, states; milestone name).
- A statement timeout for the list query.
- `POST /issues/search` must get a limited-token rule once !296 merges: a
  limited token must be refused or limited here as on `GET /issues`.
