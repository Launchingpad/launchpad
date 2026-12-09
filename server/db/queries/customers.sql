-- LAUN-287 (decisions-T110-customers.md): customers and customer requests.
-- A customer is org-wide (scope org). A request is visible when it has no
-- issue and no project, or when its issue's team or its project is visible to
-- the caller (T110 #5, T20 #8, #36).

-- name: InsertCustomer :one
-- scope: org
INSERT INTO customers (org_id, name, domains, owner_id, status, tier, size, revenue, notes)
VALUES (@org_id, @name, @domains::text[], sqlc.narg(owner_id), @status, @tier, sqlc.narg(size), sqlc.narg(revenue), @notes)
RETURNING *;

-- name: GetCustomerForUpdate :one
-- scope: org
SELECT * FROM customers WHERE org_id = $1 AND id = $2 FOR UPDATE;

-- name: ShareLockCustomer :one
-- scope: org
-- Held until the commit, so a merge or a delete of the customer waits for the
-- request that is being added.
SELECT id FROM customers WHERE org_id = $1 AND id = $2 FOR SHARE;

-- name: LockCustomers :many
-- scope: org
-- Locks both rows of a merge in id order, so two merges cannot deadlock.
SELECT id FROM customers WHERE org_id = @org_id AND id = ANY(@ids::uuid[]) ORDER BY id FOR UPDATE;

-- name: UpdateCustomer :one
-- scope: org
UPDATE customers
SET name = @name, domains = @domains::text[], owner_id = sqlc.narg(owner_id), status = @status, tier = @tier,
    size = sqlc.narg(size), revenue = sqlc.narg(revenue), notes = @notes, updated_at = now()
WHERE org_id = @org_id AND id = @id
RETURNING *;

-- name: DeleteCustomer :one
-- scope: org
DELETE FROM customers WHERE org_id = $1 AND id = $2 RETURNING id;

-- name: MoveCustomerRequests :execrows
-- scope: org
-- A merge: every request of the source customer goes to the target.
UPDATE customer_requests SET customer_id = @target_id, updated_at = now()
WHERE org_id = @org_id AND customer_id = @source_id;

-- name: ListCustomerRequestRefs :many
-- scope: org
-- The requests of one customer with their targets, for the events of a merge or a
-- delete. The caller is an org admin (both routes are admin scope).
SELECT id, issue_id, project_id FROM customer_requests WHERE org_id = $1 AND customer_id = $2 ORDER BY id;

-- name: ListCustomers :many
-- scope: team
-- With the visible request count. Filters are optional. The count holds only
-- the requests the caller can see (T110 #5).
SELECT c.id, c.name, c.domains, c.owner_id, ou.username AS owner_username, ou.name AS owner_name,
       c.status, c.tier, c.size, c.revenue, c.notes, c.created_at, c.updated_at,
       (SELECT count(*) FROM customer_requests cr
          LEFT JOIN issues i ON i.org_id = cr.org_id AND i.id = cr.issue_id
          LEFT JOIN projects p ON p.org_id = cr.org_id AND p.id = cr.project_id
         WHERE cr.org_id = c.org_id AND cr.customer_id = c.id
           AND ((cr.issue_id IS NULL AND cr.project_id IS NULL)
             OR (cr.issue_id IS NOT NULL AND (sqlc.arg(all_teams)::bool OR i.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
             OR (cr.project_id IS NOT NULL AND (sqlc.arg(all_teams)::bool
                 OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = p.org_id AND pst.project_id = p.id)
                 OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = p.org_id AND pst.project_id = p.id
                            AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
      )::int AS request_count
FROM customers c
LEFT JOIN users ou ON ou.id = c.owner_id
WHERE c.org_id = @org_id
  AND (sqlc.narg(customer_id)::uuid IS NULL OR c.id = sqlc.narg(customer_id))
  AND (sqlc.narg(query)::text IS NULL OR c.name ILIKE '%' || sqlc.narg(query) || '%'
       OR EXISTS (SELECT 1 FROM unnest(c.domains) d WHERE d ILIKE '%' || sqlc.narg(query) || '%'))
  AND (sqlc.narg(status)::text IS NULL OR c.status = sqlc.narg(status))
  AND (sqlc.narg(tier)::text IS NULL OR lower(c.tier) = lower(sqlc.narg(tier)))
  AND (sqlc.narg(owner_id)::uuid IS NULL OR c.owner_id = sqlc.narg(owner_id))
ORDER BY lower(c.name), c.id
LIMIT @row_limit OFFSET @row_offset;

-- name: ListCustomerRequests :many
-- scope: team
-- One query for the customer page, the issue and project blocks, one request
-- and the export. Every filter is optional. A request on a hidden issue or
-- project is not returned (T110 #5).
SELECT cr.id, cr.customer_id, cu.name AS customer_name, cu.tier AS customer_tier, cu.revenue AS customer_revenue,
       cr.body, cr.source_url, cr.requester_name, cr.requester_email, cr.important, cr.requested_at,
       cr.issue_id, cr.project_id, cr.created_at, cr.updated_at,
       COALESCE(t.key || '-' || i.number, '')::text AS issue_identifier, COALESCE(i.title, '')::text AS issue_title,
       COALESCE(s.name, '')::text AS state_name, COALESCE(s.type, '')::text AS state_type,
       COALESCE(p.name, '')::text AS project_name,
       cb.id AS created_by_id, cb.username AS created_by_username, cb.name AS created_by_name
FROM customer_requests cr
JOIN customers cu ON cu.org_id = cr.org_id AND cu.id = cr.customer_id
LEFT JOIN issues i ON i.org_id = cr.org_id AND i.id = cr.issue_id
LEFT JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
LEFT JOIN workflow_states s ON s.org_id = i.org_id AND s.id = i.state_id
LEFT JOIN projects p ON p.org_id = cr.org_id AND p.id = cr.project_id
LEFT JOIN users cb ON cb.id = cr.created_by
WHERE cr.org_id = @org_id
  AND (sqlc.narg(request_id)::uuid IS NULL OR cr.id = sqlc.narg(request_id))
  AND (sqlc.narg(customer_id)::uuid IS NULL OR cr.customer_id = sqlc.narg(customer_id))
  AND (sqlc.narg(issue_id)::uuid IS NULL OR cr.issue_id = sqlc.narg(issue_id))
  AND (sqlc.narg(project_id)::uuid IS NULL OR cr.project_id = sqlc.narg(project_id))
  AND ((cr.issue_id IS NULL AND cr.project_id IS NULL)
    OR (cr.issue_id IS NOT NULL AND (sqlc.arg(all_teams)::bool OR i.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
    OR (cr.project_id IS NOT NULL AND (sqlc.arg(all_teams)::bool
        OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = p.org_id AND pst.project_id = p.id)
        OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = p.org_id AND pst.project_id = p.id
                   AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
ORDER BY cr.requested_at DESC, cr.id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: InsertCustomerRequest :one
-- scope: resolved
-- The caller resolved the customer, the issue and the project with its own scope.
INSERT INTO customer_requests (org_id, customer_id, body, source_url, requester_name, requester_email, important,
                               requested_at, issue_id, project_id, created_by)
VALUES (@org_id, @customer_id, @body, sqlc.narg(source_url), @requester_name, @requester_email, @important,
        @requested_at, sqlc.narg(issue_id), sqlc.narg(project_id), sqlc.narg(created_by))
RETURNING *;

-- name: GetCustomerRequestForUpdate :one
-- scope: resolved
-- After the caller read the request with ListCustomerRequests (its scope).
SELECT * FROM customer_requests WHERE org_id = $1 AND id = $2 FOR UPDATE;

-- name: UpdateCustomerRequest :one
-- scope: resolved
UPDATE customer_requests
SET body = @body, source_url = sqlc.narg(source_url), requester_name = @requester_name,
    requester_email = @requester_email, important = @important, requested_at = @requested_at,
    issue_id = sqlc.narg(issue_id), project_id = sqlc.narg(project_id), updated_at = now()
WHERE org_id = @org_id AND id = @id
RETURNING *;

-- name: DeleteCustomerRequest :one
-- scope: resolved
DELETE FROM customer_requests WHERE org_id = $1 AND id = $2 RETURNING id;
