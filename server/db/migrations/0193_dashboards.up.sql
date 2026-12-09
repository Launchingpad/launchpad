-- LAUN-305 (docs/internal/decisions-T120-dashboards.md): dashboards.
--
-- A dashboard is a named page of widgets. A widget is a saved insight: the
-- query string of GET /insights (decisions-T101 #18), a title and a kind
-- (chart, metric, table). The dashboard has its own filters (a query string of
-- filter parameters only) that the web applies to every widget. NO result and
-- no issue text is stored: the web runs each widget AS THE VIEWER, so team
-- access (T20) always applies.
--
-- scope 'personal': only the owner reads it. scope 'org': every member reads it.
-- scope 'team': the members who see that team read it (team_id is set). The
-- owner and org admins write an org or team dashboard; a personal one is the
-- owner's alone. The owner is a member of the org (composite FK): a member who
-- leaves takes their dashboards with them. A team that is deleted takes its
-- team dashboards with it.
CREATE TABLE dashboards (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id      uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    owner_id    uuid        NOT NULL,
    scope       text        NOT NULL DEFAULT 'personal',
    team_id     uuid,
    name        text        NOT NULL,
    description text        NOT NULL DEFAULT '',
    filters     text        NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT dashboards_scope_chk CHECK (scope IN ('personal', 'org', 'team')),
    CONSTRAINT dashboards_team_chk CHECK ((scope = 'team') = (team_id IS NOT NULL)),
    CONSTRAINT dashboards_name_chk CHECK (char_length(name) BETWEEN 1 AND 100),
    CONSTRAINT dashboards_description_chk CHECK (char_length(description) <= 2000),
    CONSTRAINT dashboards_filters_chk CHECK (char_length(filters) <= 2000),
    CONSTRAINT dashboards_org_id_uq UNIQUE (org_id, id),
    CONSTRAINT dashboards_owner_fk FOREIGN KEY (org_id, owner_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE,
    CONSTRAINT dashboards_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id) ON DELETE CASCADE
);

CREATE INDEX dashboards_owner_idx ON dashboards (org_id, owner_id);
CREATE INDEX dashboards_team_idx ON dashboards (org_id, team_id) WHERE team_id IS NOT NULL;

CREATE TABLE dashboard_widgets (
    id           uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id       uuid        NOT NULL,
    dashboard_id uuid        NOT NULL,
    kind         text        NOT NULL,
    title        text        NOT NULL,
    query        text        NOT NULL DEFAULT '',
    position     integer     NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT dashboard_widgets_kind_chk CHECK (kind IN ('chart', 'metric', 'table')),
    CONSTRAINT dashboard_widgets_title_chk CHECK (char_length(title) BETWEEN 1 AND 100),
    CONSTRAINT dashboard_widgets_query_chk CHECK (char_length(query) <= 2000),
    CONSTRAINT dashboard_widgets_position_chk CHECK (position >= 0),
    CONSTRAINT dashboard_widgets_org_id_uq UNIQUE (org_id, id),
    CONSTRAINT dashboard_widgets_dashboard_fk FOREIGN KEY (org_id, dashboard_id)
        REFERENCES dashboards (org_id, id) ON DELETE CASCADE
);

CREATE INDEX dashboard_widgets_dashboard_idx ON dashboard_widgets (org_id, dashboard_id, position);
