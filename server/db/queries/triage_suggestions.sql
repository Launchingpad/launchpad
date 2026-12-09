-- name: SuggestSimilarIssues :many
-- scope: team
-- LAUN-314 (decisions-T118 #2, #13): issues whose title is like the title of one
-- issue. Both titles become English lexeme sets (to_tsvector). The work is
-- bounded: a candidate must match at least TWO lexemes of the title (an OR of
-- lexeme pairs, served by the GIN index; a one-lexeme title matches that one),
-- the candidates are the cand_cap most recently updated matches of the org and
-- the caller's teams (the predicate is part of the scan), and each candidate
-- title is turned into lexemes once. The score is shared / union of the two
-- sets (0 to 1). Archived issues, the issue itself, issues already tied to it
-- by a duplicate relation, and anything outside the caller's teams are left out.
WITH src AS (
    SELECT i.id, i.org_id,
           tsvector_to_array(to_tsvector('english', i.title)) AS lex
    FROM issues i WHERE i.org_id = $1 AND i.id = $2
),
q AS (
    SELECT src.id, src.org_id, src.lex,
           CASE
             WHEN cardinality(src.lex) = 0 THEN NULL
             WHEN cardinality(src.lex) = 1 THEN ('''' || replace(replace(src.lex[1], '\', '\\'), '''', '''''') || '''')::tsquery
             ELSE (SELECT string_agg('(''' || replace(replace(a, '\', '\\'), '''', '''''') || ''' & ''' ||
                                     replace(replace(b, '\', '\\'), '''', '''''') || ''')', ' | ')::tsquery
                   FROM unnest(src.lex[1:10]) WITH ORDINALITY x(a, ia)
                   JOIN unnest(src.lex[1:10]) WITH ORDINALITY y(b, ib) ON ia < ib)
           END AS query
    FROM src
),
cand AS MATERIALIZED (
    SELECT c.id, c.number, c.team_id, c.title, c.state_id, c.assignee_id, c.updated_at,
           tsvector_to_array(to_tsvector('english', c.title)) AS lex
    FROM q
    JOIN issues c ON c.org_id = q.org_id AND c.id <> q.id AND c.archived_at IS NULL
     AND q.query IS NOT NULL
     AND to_tsvector('english', c.title) @@ q.query
     AND (sqlc.arg(all_teams)::bool OR c.team_id = ANY(sqlc.arg(team_ids)::uuid[]))
    ORDER BY c.updated_at DESC, c.id DESC
    LIMIT sqlc.arg(cand_cap)::int
)
SELECT c.id, c.number, t.key AS team_key, c.title, c.team_id,
       st.name AS state_name, st.type AS state_type, c.assignee_id, c.updated_at,
       m.score::float8 AS score
FROM q
CROSS JOIN cand c
JOIN teams t ON t.org_id = q.org_id AND t.id = c.team_id
JOIN workflow_states st ON st.org_id = q.org_id AND st.id = c.state_id
CROSS JOIN LATERAL (
    SELECT cardinality(ARRAY(SELECT unnest(q.lex) INTERSECT SELECT unnest(c.lex))) AS shared
) sh
CROSS JOIN LATERAL (
    SELECT sh.shared::float8 / NULLIF(cardinality(q.lex) + cardinality(c.lex) - sh.shared, 0) AS score
) m
WHERE sh.shared >= LEAST(2, cardinality(q.lex))
  AND m.score >= sqlc.arg(min_score)::float8
  AND NOT EXISTS (SELECT 1 FROM issue_relations r
                  WHERE r.org_id = q.org_id AND r.type = 'duplicate_of'
                    AND ((r.issue_id = q.id AND r.related_issue_id = c.id)
                      OR (r.issue_id = c.id AND r.related_issue_id = q.id)))
ORDER BY m.score DESC, c.updated_at DESC, c.id
LIMIT sqlc.arg(max_rows)::int;

-- name: SuggestReporterIssues :many
-- scope: team
-- LAUN-314 (#3): the latest issues one reporter made in one team, other than
-- the issue itself. The history the label and assignee hints read.
SELECT i.id, i.assignee_id
FROM issues i
WHERE i.org_id = $1 AND i.team_id = sqlc.arg(team_id)::uuid AND i.creator_id = sqlc.arg(creator_id)::uuid
  AND i.id <> sqlc.arg(issue_id)::uuid AND i.archived_at IS NULL
  AND (sqlc.arg(all_teams)::bool OR i.team_id = ANY(sqlc.arg(team_ids)::uuid[]))
ORDER BY i.created_at DESC, i.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: SuggestLabelsOfIssues :many
-- scope: resolved
-- LAUN-314 (#3): the labels of issues the caller read with its own scope
-- (SuggestSimilarIssues, SuggestReporterIssues). Only labels that are live and
-- usable on the issue's team: an org label, or one of that team.
SELECT il.issue_id, l.id AS label_id, l.name, l.color
FROM issue_labels il
JOIN labels l ON l.org_id = il.org_id AND l.id = il.label_id
WHERE il.org_id = $1 AND il.issue_id = ANY(sqlc.arg(issue_ids)::uuid[])
  AND l.archived_at IS NULL
  AND (l.team_id IS NULL OR l.team_id = sqlc.arg(team_id)::uuid)
ORDER BY il.issue_id, l.id;

-- name: SuggestIssueLabelIDs :many
-- scope: resolved
-- The label ids already on an issue the caller resolved.
SELECT label_id FROM issue_labels WHERE org_id = $1 AND issue_id = $2;

-- name: SuggestAssignableUsers :many
-- scope: system
-- LAUN-314 (#4): of user_ids, the active, non-agent, current members who see
-- the team (an org admin, an 'all' member, or a team_members row): the rule of
-- ListNotifyEligibleUsers, with names for the hint. System scope because the
-- ids come from issues the caller read; a member who cannot see the team is
-- never assignable, so is never a hint.
SELECT u.id, u.username, u.name FROM users u
JOIN org_members m ON m.user_id = u.id
WHERE m.org_id = $1 AND u.id = ANY(sqlc.arg(user_ids)::uuid[])
  AND u.deactivated_at IS NULL AND NOT u.is_agent
  AND (m.role = 'admin' OR m.team_access = 'all'
       OR EXISTS (SELECT 1 FROM team_members tm
                  WHERE tm.org_id = m.org_id AND tm.user_id = m.user_id AND tm.team_id = sqlc.arg(team_id)::uuid));

-- name: ListSuggestionDecisions :many
-- scope: own
-- The caller's own decisions on one issue.
SELECT kind, value_id, decision FROM triage_suggestion_decisions
WHERE org_id = $1 AND issue_id = $2 AND user_id = $3;

-- name: UpsertSuggestionDecision :exec
-- scope: own
-- The caller's own row. A later decision on the same hint replaces the first.
INSERT INTO triage_suggestion_decisions (org_id, issue_id, user_id, kind, value_id, decision)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (issue_id, user_id, kind, value_id) DO UPDATE SET decision = EXCLUDED.decision, decided_at = now();

-- name: SuggestIssueBasics :one
-- scope: team
-- The fields of the issue the hints read (the caller resolved it first).
SELECT i.id, i.team_id, i.creator_id, i.assignee_id
FROM issues i
WHERE i.org_id = $1 AND i.id = $2
  AND (sqlc.arg(all_teams)::bool OR i.team_id = ANY(sqlc.arg(team_ids)::uuid[]));
