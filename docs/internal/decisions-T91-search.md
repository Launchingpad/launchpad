# Decisions T91: full-text search (LAUN-291)

Request: one search that finds issues (title, description, comments), projects and documents,
ranked, with exact phrases, with the person's team access respected. This note lists every judgment
call. Change one with a new record. The wire shape is in `server/api/openapi.yaml` (`GET /search`).

Migration 0138 (first numbered 0078, renumbered 0078 to 0138 to 0178 as develop passed it; the other search table is 0139). Earlier numbers belonged to other merge requests; this change keeps its numbers free for itself (same practice as T80, migration 0070).

## Engine

1. **Postgres full-text, no new service, no extension.** The compose images are `postgres:16` and
   `postgres:16-alpine`; the stock server has `to_tsvector`, `websearch_to_tsquery`, `ts_rank_cd` and
   `ts_headline`. `pg_trgm` is a contrib extension and the install should not need `CREATE EXTENSION`
   rights, so no typo (trigram) matching. Postgres 15 or newer is the floor and every function used
   exists since 11. NO external search engine.
2. **Expression GIN indexes, no stored `tsvector` column.** A generated column would add a column to
   four tables, double the text on disk, rewrite each table on `ADD COLUMN`, and enter the move
   bundle column registry (T46). Expression indexes hold derived data only: nothing to export or
   re-seal. The move registry is checked against the schema by the existing `TestRegistryCoversSchema`
   (`internal/move/registry_test.go`); an index is not a column, so it needs no entry. The query repeats the index
   expression text; the code builds that text from one Go constant, and `TestSearchIndexesUsed`
   checks with `EXPLAIN` (`enable_seqscan = off`) that the plan uses each index.
3. **Indexed text.** Issue: title (weight A) and description (B). Project: name (A), description and
   content (B). Document: title (A), content (B). Comment: body. Each field is cut with `left(x, 200000)`
   before `to_tsvector`: a `tsvector` is limited to about 1 MB, and an insert must never fail because
   of a long text. Comments are limited to 100000 characters by the table.
4. **Language: `english`.** One fixed text-search configuration, written as `'english'::regconfig`
   in the index (an index expression must be immutable). It gives stop words, word forms (stemming:
   "deploying" finds "deploy") and no typo matching. Text in another language still matches its exact
   words when they are spaced words (the english configuration lowercases and keeps a word it does not know).
   Scripts written without spaces (CJK, Thai) are one long token and do not match by substring: a known limit. A per-org language
   setting is a later change; it needs a new index set, so it is not added now.

## Migration and cost

5. **Plain `CREATE INDEX`, in the migration transaction.** `CREATE INDEX CONCURRENTLY` cannot run in
   a transaction, and the migrations run in one on boot. A plain build takes a `SHARE` lock on the
   table: reads go on, writes wait until the build ends. It runs before the server accepts requests
   (migrate on boot), so no request waits. Cost: a sequential scan and a sort of the text of one table,
   in the order of seconds for tens of thousands of rows and minutes for millions of comments. For a
   very large install an operator can build the four indexes by hand with `CONCURRENTLY` before the
   upgrade (the migration uses `IF NOT EXISTS`, so it then does nothing). `docs/deploy.md` says so.
6. **The `down` drops the four indexes.** It reverses the `up` exactly. Nothing else changes.

## Query

7. **Syntax is `websearch_to_tsquery('english', q)`.** Words are AND-ed; `"a phrase"` is an exact
   phrase; `or` is OR; `-word` excludes. It never raises a syntax error. Stop words are dropped when
   unquoted. A query that becomes empty after that (only stop words) gives an empty list, `200`.
8. **Ticket shorthand.** A query that `ParseTicketRef` reads (`LAUN-113`, `#113`, `113`) also matches
   the issue by number, and that issue sorts first. The shorthand `laun113` (key and number, no dash)
   is read the same way. A project or a document is never matched by number.
9. **Limits.** `q` is 1 to 200 characters of valid UTF-8 with no NUL byte (else `400 validation_failed`; a blank `q` is also 400). `limit`
   1 to 100, default 25. The window is capped: `offset + limit` is at most 500 (the ticket's cap); the
   page after the 500th hit has no `nextCursor`. The cursor is an opaque offset. The query runs
   in a transaction with `SET LOCAL statement_timeout = '5s'`; a timeout is `503 overloaded` with `Retry-After: 5`. `ts_headline` runs only on the page rows,
   never on the candidates.
10. **Filters.** `type` (comma list of `issue`, `project`, `document`; default all), `team` (a team
    key; limits issues to the team, projects and project documents to projects of the team; a hidden
    or unknown team is `400 validation_failed`, the same text, T20 #10), `sort` (`relevance` default,
    `updated`, `created`). The filter menu, `@team` and `@user` shortcuts and state filters belong to
    LAUN-288 (advanced filters, open MR !312). Its `query contains` rule stays a substring (`ILIKE`)
    match on the list routes; search does not replace it and does not duplicate it.

## Order and ranking

11. **Groups first, then the sort.** Every sort keeps the ticket's order of groups: open work
    (issue state type `started`, `unstarted`, `triage`; project state `started`, `planned`, `paused`;
    every live document), then backlog (`backlog`), then completed, then canceled, then archived (any
    row with `archived_at`). Inside a group: relevance (`ts_rank_cd` with weights A 1.0, B 0.4, a
    title hit therefore wins; ties by `updated_at`, then id), or `updated_at`, or `created_at`, newest
    first. A hit found only in a comment ranks as the best comment times 0.5.
12. **Archived rows are included, last.** The ticket asks for archived last, not left out. They show
    an `archived` flag. A deleted row is gone (hard delete, T32): nothing to leave out.
13. **A hit is one row per object.** A comment hit is a hit of its issue or document (`matchedIn:
    "comment"`), never a row of its own. An issue with several matching comments is still one row.

## Snippets

14. **Plain text, never HTML.** The server returns `snippet` as an array of segments
    `{"text": "...", "match": true|false}`. The client renders each as a text node and wraps `match`
    ones in `<mark>`; no markup crosses the wire and none is parsed. The server builds the segments from `ts_headline`
    with the private-use characters U+E000 and U+E001 as the start and stop marks; those two characters are removed from the source
    text first, so stored text cannot forge a match. `ts_headline` reads only the first 20000 characters of a text
    (a match later in a very long text gives a snippet with no mark, still a hit). Length: about 160 characters
    (`MaxWords=25`, `MinWords=8`, `MaxFragments=1`). Markdown is left as it is (it is data; the web shows it
    as text). Postgres may drop HTML-like tags it recognises from the headline; the client must still treat every
    segment as text.
    **`matchedIn` and the snippet tell one story.** `matchedIn` is the field the snippet comes from, in this
    order: `identifier` (the ticket reference matched; a snippet may follow), `description` (the issue
    description, the project text or the document content matches), `comment` (the best matching comment),
    else `title`. A hit that matches only in its title is `title` with an EMPTY snippet (the title is shown
    anyway). A hit that matches in the title AND in a description or comment is named by that second field and
    shows its snippet; its title match still counts in the rank (weight A).
15. **No match text for a row the caller cannot read.** Snippets, counts and ranking are computed
    after the scope condition, so a hidden row adds nothing: not a hit, not a total (the response
    has no total), not an order change.

## Access (T20)

16. **Every candidate carries the scope.** Issue: `teamScope(org, i.team_id)`. Project:
    `projectScope`. Document: `documentScope`. Comment: the comment is found through its issue or
    document and so follows their scope (there is no private comment today). The route is a team rule
    `listRule("search", ..., "team")`, enforced, with a Test B sample. A restricted member never
    gets a hit, snippet or count from team B. Cross-org: every table is joined on `org_id`.
17. **Agents.** Read scope, humans and agents alike (an agent sees what its team access allows). No
    `Idempotency-Key` (a read). No event. MCP tool `search` (read only, both profiles); its golden file
    is updated and reviewed.
18. **No query text is kept.** The access log has no query string (it logs method, path, status,
    duration). The handler logs nothing about `q`; an error log holds ids and fixed words only. Nothing
    is stored: no recent searches on the server (see "Not built").

## Not built here (follow-up tickets)

19. Recent searches and recent issues in the palette (a per-person private table; needs its own
    record), the in-view Cmd+F filter, `@user` and `@state` shortcuts and the filter menu (LAUN-288),
    typo matching (needs `pg_trgm`), a per-org language.

Update (LAUN-371): recent searches, recent issues, the palette and Cmd+F are built; see
`decisions-T123-search-ui.md`. That record is the exception to #18 for the person's own recent
searches only: the text sits in the private `search_recents` table, never in a log.

Update (LAUN-372): the `@team` / `@state` / `@user` shortcuts, two filter parameters and a cap on concurrent searches are built:

20. **`state` and `assignee` parameters.** `GET /search?state=&assignee=`: `state` is an issue state name (any case)
    or state type; `assignee` is a username, `me` or `none`. Either one narrows the search to issues (projects and
    documents have neither field). They are added to the issue part AFTER the team scope, so they only narrow; an
    unknown username matches nothing and names nothing. The web palette reads `@team:KEY`, `@state:name` and `@user:name`
    from the typed text (`@user:me` is the caller; there is no bare `@me`), removes them from `q` and sends them as parameters; the text left is the search. A
    shortcut with no text left searches nothing. No MCP tool is added.
21. **Concurrent cap.** A search may use 5 s of database time, so one person (user id, so a token and the web session of
    the same person share it) may run 3 at once and one org 40. Over either is `429 rate_limited` with `Retry-After: 2`.
    The org cap is high on purpose: at 12, four people with slow searches could lock everyone else out, so it only
    guards the database as a whole, and the per-person cap is the fair-use limit. The web aborts a superseded search
    request, which frees its slot. The slot is held in memory for the request and released on every way out; no row, no log of the query.
22. **Still not built (needs an owner decision).** Typo matching needs `pg_trgm` (a contrib extension: #1 keeps the
    install free of `CREATE EXTENSION`); a per-org language needs an org setting, a new index set and a reindex plan (#4).
    The filter menu in the palette waits for a design.
