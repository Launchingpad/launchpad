# T119: Releases (LAUN-308)

The ticket asks for release pipelines per team with ordered stages, releases
with a name, version, stage and issues, a CI route with a pipeline access key
that links issues from commit messages, a status move on a stage change (like
T44) and release notes from the linked issues. Standing rule: every open
question took the recommended option. One part is NOT built (decision 14).

## Decisions

1. **One pipeline per team, no pipeline row.** The stage list is the pipeline
   (`release_stages`, migration 0202): `(org_id, team_id, name, position,
   target_state_id)`, composite FK to `teams` (cascade) and to
   `workflow_states (team_id, id)`, so a stage names a state of its own team
   only. Linear allows several pipelines; one is the ticket's scope.
2. **Releases.** `releases`: team, stage, `name` (1 to 100), `version` (1 to 64
   characters, no spaces, unique per team: it is the key CI repeats). The stage
   FK is plain (NO ACTION): a stage that holds releases cannot be removed.
3. **Linked issues** (`release_issues`): issues of the release's team only. An
   issue may be in many releases. The links go with the release or the issue
   (cascade); deleting a release never changes an issue.
4. **Pipeline write.** `PUT /teams/{team}/release-pipeline` carries the whole
   ordered list (max 20; an empty list removes the pipeline). A stage with an
   `id` keeps its row; a stage left out that holds releases is `409 conflict`.
   Names are unique without regard to case, checked in the service under the
   team lock (so one PUT may swap two names). The position key is deferred.
   Admin scope, agents refused, `team.updated` with `changes:
   ["releasePipeline"]` only on a real change.
5. **Stage move. OWNER QUESTION (open question 2).** A stage may name a target state. When a release ENTERS the
   stage (a stage change by PATCH or sync), every linked issue moves to it;
   an issue linked to a release that is already in the stage moves at link
   time. The rule is the T44 rule with no "only from" set: forward only
   (`isForwardMove`), never out of Done or Canceled, never into an archived
   state, an archived issue never moves. It is the same write as a git move
   (`moveByRule`): state-history row, `issue.updated`.
6. **Who.** Unlike a git move, a release move has an actor: the caller (a
   person, or the CI agent), because a person or a job asked for it. The
   history row has source `system` (the source CHECK is not widened); the event
   payload says `source: release` and `releaseId`.
7. **Moving back is allowed and moves nothing.** A release put in an earlier
   stage does not move issues back (forward only).
8. **Events.** A team delete cascades its releases with no `release.deleted`
   event (intended: `team.deleted` covers it). `release.created`, `release.updated`, `release.deleted`, entity
   type `release`, scope the team, payload ids and changed field names
   (`name`, `version`, `stage`, `issues`), never the name or version. The
   release event is the LAST write of its transaction, after the issue moves.
   A call that changes nothing emits nothing.
9. **Locks.** Every release write takes the team rank lock, then the team row
   lock (`FOR NO KEY UPDATE`), then issue rows in id order. This is the order of
   the team delete (rank, then team row) and the webhooks (rank, then issues).
10. **Links by commit.** CI sync reads identifiers of THIS team in commit
    messages: upper case key, a digit run, not preceded by a letter, digit,
    `_` or `-` (so `XORB-5` and `orb-7` name nothing). A stray word must not
    link an issue. Another team's key in the text is ignored. Identifiers in the
    explicit `issues` list must be of this team (`400` otherwise). An
    identifier that names no issue is counted in `unmatched` and nothing else.
11. **Limits.** 1000 commits of 20000 characters, 500 DISTINCT issues per sync
    (the text is scanned before the transaction and stops at the cap with `400`,
    so a large body holds no lock), 100 per link call, a list `limit` above 200
    is `400`. The list has a cursor since T137 #1 (LAUN-398).
12. **Release notes** are markdown made on each read of one release (completed,
    not completed, canceled), never stored. Titles are inserted as text.
13. **Routes and scopes.** Read scope reads the pipeline and releases (agents
    too: CI needs the stage ids). Write scope creates, patches, links and syncs
    (agents too). Admin scope replaces the pipeline and deletes a release. A
    hidden team is `404` (path rule, Test B samples); a release id of another
    team or org is `404`; another team's issue in a body is `400`. POSTs take
    `Idempotency-Key` after the scope check; no response holds a secret.
14. **NOT built: the pipeline access key.** The ticket asks for a CI route
    authenticated by a pipeline access key. That is a new credential kind and a
    new way to authenticate, which this record does not take on its own. CI uses
    an ordinary API token instead: an agent (decisions-T10, the token must
    expire) with write scope calls `POST .../releases/sync`. Open question for
    the project owner: add a per-pipeline key (sha256 only, shown once, scope
    limited to `sync`)? The route and the service do not change if one is added.
15. **Not built (first slice, as the ticket says):** path filters, scheduled
    and continuous releases, a "released" status per release, release notes
    in the web, notifications. T137 (LAUN-398) adds the web page, the MCP tools
    and the list cursor.

## Open questions for the project owner

1. The access key (decision 14).
2. Should a stage move also run when an issue is linked to a release that is
   already in the stage (decision 5)? It does today.
3. Should moving a release back move issues back (decision 7)? It does not.
