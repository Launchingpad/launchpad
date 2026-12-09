-- LAUN-300: reverses 0164, but FAILS while a live team-limited token exists.
-- Without the column an older image would read such a token as a token with
-- no limit, and its reach would grow. This down never deletes or changes a
-- token by itself: revoke those tokens first (docs/deploy.md, "Rollback past
-- team access"), then run it again. Revoked and expired tokens lose their
-- team list; they can never be used again.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM api_tokens
               WHERE team_limited AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())) THEN
        RAISE EXCEPTION 'live team-limited API tokens exist; revoke them first (docs/deploy.md, Rollback past team access)';
    END IF;
END
$$;
DROP TABLE token_teams;
ALTER TABLE api_tokens
    DROP CONSTRAINT api_tokens_org_id_id_key,
    DROP CONSTRAINT api_tokens_team_limited_check,
    DROP COLUMN team_limited;
