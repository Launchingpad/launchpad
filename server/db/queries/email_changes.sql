-- Change my login email (LAUN-298, decisions-T88). Every time comes from the
-- application clock, so one clock decides expiry and the hourly cap. Lock
-- order: the user row first (LockUserForLogin), then the change row.

-- name: GetUserForEmailChange :one
-- scope: none
SELECT email, email_unproven, is_agent FROM users WHERE id = $1;

-- name: EmailTakenForChange :one
-- scope: none
-- Any account, active or not, human or agent, holds the address.
SELECT EXISTS (SELECT 1 FROM users WHERE lower(email) = lower(sqlc.arg(email)::text));

-- name: DeleteEmailChangesBefore :exec
-- scope: none
DELETE FROM email_changes WHERE user_id = $1 AND created_at < $2;

-- name: CountEmailChangesSince :one
-- scope: none
SELECT count(*) FROM email_changes WHERE user_id = $1 AND created_at > $2;

-- name: CloseOpenEmailChanges :exec
-- scope: none
-- A new request replaces the open one: its code and its link stop working.
UPDATE email_changes SET closed_at = $2, outcome = 'replaced', new_email = NULL WHERE user_id = $1 AND closed_at IS NULL;

-- name: InsertEmailChange :one
-- scope: none
INSERT INTO email_changes (user_id, new_email, code_salt, code_hash, old_token_hash, created_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id;

-- name: GetOpenEmailChange :one
-- scope: none
-- The status of the caller's open change (no secret column).
SELECT id, new_email, expires_at, new_confirmed_at, old_approved_at
FROM email_changes
WHERE user_id = $1 AND closed_at IS NULL AND expires_at > $2;

-- name: GetOpenEmailChangeForUpdate :one
-- scope: none
SELECT id, new_email, code_salt, code_hash, attempts, expires_at, new_confirmed_at, confirmed_session_id, old_approved_at
FROM email_changes
WHERE user_id = $1 AND closed_at IS NULL
FOR UPDATE;

-- name: RecordFailedEmailChangeAttempt :one
-- scope: none
UPDATE email_changes SET attempts = attempts + 1 WHERE id = $1 RETURNING attempts;

-- name: MarkEmailChangeNewConfirmed :exec
-- scope: none
UPDATE email_changes SET new_confirmed_at = $2, confirmed_session_id = $3 WHERE id = $1;

-- name: GetEmailChangeUserByToken :one
-- scope: none
-- Finds the owner of an old-address link by the sha256 of its token; the row is
-- locked afterwards, under the user lock.
SELECT user_id FROM email_changes WHERE old_token_hash = $1;

-- name: GetEmailChangeByTokenForUpdate :one
-- scope: none
SELECT id, user_id, new_email, expires_at, closed_at, new_confirmed_at, confirmed_session_id, old_approved_at
FROM email_changes
WHERE old_token_hash = $1
FOR UPDATE;

-- name: ReplaceEmailChangeToken :execrows
-- scope: none
-- A resend of the old-address link: the new token's hash replaces the old one
-- (the old link stops working). The expiry is NOT moved. Only an open row.
UPDATE email_changes SET old_token_hash = $2 WHERE id = $1 AND closed_at IS NULL;

-- name: MarkEmailChangeOldApproved :exec
-- scope: none
UPDATE email_changes SET old_approved_at = $2 WHERE id = $1;

-- name: CloseEmailChange :exec
-- scope: none
UPDATE email_changes SET closed_at = $2, outcome = $3, new_email = NULL WHERE id = $1 AND closed_at IS NULL;

-- name: SetUserEmail :execrows
-- scope: none
-- The unique index on lower(email) refuses an address that is taken (23505).
UPDATE users SET email = $2, updated_at = now() WHERE id = $1 AND NOT is_agent;

-- name: RevokeLoginSessionsExcept :execrows
-- scope: own
-- Every live login credential (web session, native token) of the user except
-- the one named keep (NULL keeps none). PATs are not touched (decisions-T88 #12).
UPDATE api_tokens SET revoked_at = now()
WHERE user_id = $1 AND kind IN ('session', 'native') AND revoked_at IS NULL
  AND id IS DISTINCT FROM sqlc.narg(keep)::uuid;

-- name: PurgeEmailChanges :execrows
-- scope: none
-- Rows older than $1 in any state (the hourly cap looks back one hour only).
DELETE FROM email_changes WHERE created_at < $1;
