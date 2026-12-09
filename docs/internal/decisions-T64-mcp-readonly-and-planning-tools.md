# T64: MCP read-only profile and planning tools (LAUN-315)

Extends `decisions-T2.md`. The ticket asked to check the reviewer profile
(LAUN-12), add a read-only mode, and list and add the missing tools. Choices
below were made by the builder where the ticket left them open.

1. **The reviewer profile is not enough for "read-only".** It exposes three
   tools (`get_issue`, `list_comments`, `get_document`) by design (T2 #9,
   #35). It stays as it is. It does not cover an agent that must list teams,
   projects, cycles or issues without a way to write.
2. **New profile `--profile readonly`.** It exposes every tool whose
   catalogue entry is `ReadOnly` (17 today). The same three layers as the
   reviewer: the write tools are not registered (`tools/list` omits them,
   `tools/call` answers "unknown tool" with no HTTP request), the HTTP client
   is GET-only (`ErrReadOnly`), and `NewTools` refuses the profile on a
   client that can write. The start-up check warns when the token can write;
   give it a `read` token.
3. **A model cannot switch it on or off.** The mode is the operator's
   `--profile` flag (the plugin launcher and `.mcp.json` `args`). There is
   no tool, argument or environment variable that changes it, and the
   profile is fixed when the process starts. No `LAUNCHPAD_READ_ONLY`
   variable was added: a second switch would be a way to disagree with the
   flag.
4. **A new read tool joins `readonly` by its `ReadOnly` flag.** The
   catalogue test already ties `ReadOnly` to the `get_` and `list_` name
   prefix. `download_attachment` is not `ReadOnly` (it writes a local file,
   T2 #34) and is not in `readonly`. The reviewer list stays a fixed list.
5. **New tools (all `catalogue` entries in `planning.go`, one existing REST
   route each, no new route, no migration):**
   - `save_milestone`: create (`POST /milestones`, write scope; `project` by
     name or id, `name`) or update (`PATCH /milestones/{id}`; `project` is
     refused on an update: a milestone cannot move). `null` clears
     `description` and `targetDate` on an update.
   - `save_cycle`: update only (`PATCH /cycles/{id}`, write scope). `id` is a
     cycle id, a number or `active` (the team is `team` or
     `LAUNCHPAD_TEAM`; an id needs no team). Create is not offered: cycles
     are made by the cycle job (T3, T27). Complete and delete are admin
     scope, so no tool.
   - `save_issue_label`: create only (`POST /labels`, write scope; `team`
     makes a team label). There is no edit or delete route for issue labels,
     so the tool has no `id`.
   - `list_project_labels`: `GET /project-labels` (read scope), with a `name`
     filter, so an agent can pick names for `save_project` `labels`.
6. **No tool for an admin-only or human-only route.** An agent token cannot
   hold the admin scope (T18 #21). So: no project label create, edit or
   delete (T28), no cycle complete or delete (T27), and no git workflow read
   or write: `GET .../git-workflow` answers an agent `403` (T44). Relations
   need no tool: `save_issue` already adds and removes them. Delete issue
   stays without an MCP tool (T32).
7. **Scope and team access are the server's.** Each tool calls the REST
   route with the caller's token, so the write scope, the team access rules
   (T20) and the cross-org `404` apply unchanged. `TestIntegration_RestrictedToken`
   has a hidden-versus-made-up pair for every new write tool; `list_project_labels` has none, because project labels are org-wide and have no team dimension. The full-profile
   read-token test covers the write tools.
8. **Catalogue layout.** The existing tool literal became `coreCatalogue()`;
   `catalogue()` appends `planningTools()`. This keeps new tools out of the
   long literal that other open branches edit (LAUN-261, LAUN-275,
   LAUN-292), so merge conflicts stay in the golden files only.
9. **Counts.** Full: 30 tools (with `delete_project`, a write tool, from develop). Readonly: 17. Reviewer: 3.
   `tools_readonly.golden.json` is new; `tools_full.golden.json` gained the
   four tools. A branch that adds a tool must re-run `-update` after merge.
10. **Review fixes.** (a) `save_cycle` with a cycle UUID AND `team` is an
    error ("a cycle id names its own team"): the team could only disagree.
    (b) A cycle id is only the 36-character hyphenated UUID; brace, `urn:` and
    unhyphenated forms are read as a number and refused ("must be a number").
    (c) The start-up warning names the profile (`readonly` or `reviewer`),
    never the token.
