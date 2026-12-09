-- LAUN-300: limit an API token to chosen teams (decisions-T67). A token with
-- team_limited sees the teams of its owner that are also in token_teams, and
-- nothing else. It can only narrow: no row here ever adds a team.
--
-- team_limited is a column of its own, and not "token_teams has rows", so that
-- deleting the last listed team (the rows cascade away) leaves a token that
-- sees nothing and does not widen it to every team of its owner.
ALTER TABLE api_tokens
    ADD COLUMN team_limited boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT api_tokens_team_limited_check CHECK (NOT team_limited OR (kind = 'pat' AND org_id IS NOT NULL)),
    ADD CONSTRAINT api_tokens_org_id_id_key UNIQUE (org_id, id);

CREATE TABLE token_teams (
    org_id   uuid NOT NULL,
    token_id uuid NOT NULL,
    team_id  uuid NOT NULL,
    PRIMARY KEY (org_id, token_id, team_id),
    FOREIGN KEY (org_id, token_id) REFERENCES api_tokens (org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, team_id) REFERENCES teams (org_id, id) ON DELETE CASCADE
);
CREATE INDEX token_teams_team_idx ON token_teams (org_id, team_id);
