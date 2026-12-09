-- LAUN-253 (docs/internal/decisions-T58-views.md): saved issue views.
--
-- A view is a name, a description and a versioned JSON blob (config) of the
-- remembered-view object: filters, layout, sort, grouping. The server checks
-- the envelope (version, size, known keys); the filters stay opaque so the typed
-- filters (LAUN-288) and display options (LAUN-289) can migrate the blob by
-- version. scope 'personal': only the owner reads it. scope 'workspace': every
-- org member reads it; the owner and org admins write it. The view holds no
-- issue: it is re-run as the viewer, so team access (T20) always applies.
--
-- The owner is a member of the org (composite FK); a member who leaves the org
-- takes their views with them. Another org's row cannot be named.
CREATE TABLE saved_views (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id      uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    owner_id    uuid        NOT NULL,
    scope       text        NOT NULL DEFAULT 'personal',
    name        text        NOT NULL,
    description text        NOT NULL DEFAULT '',
    version     integer     NOT NULL DEFAULT 1,
    config      jsonb       NOT NULL DEFAULT '{}',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT saved_views_scope_chk CHECK (scope IN ('personal', 'workspace')),
    CONSTRAINT saved_views_name_chk CHECK (char_length(name) BETWEEN 1 AND 100),
    CONSTRAINT saved_views_description_chk CHECK (char_length(description) <= 2000),
    CONSTRAINT saved_views_config_chk CHECK (jsonb_typeof(config) = 'object' AND octet_length(config::text) <= 32768),
    CONSTRAINT saved_views_org_id_uq UNIQUE (org_id, id),
    CONSTRAINT saved_views_owner_fk FOREIGN KEY (org_id, owner_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE
);

CREATE INDEX saved_views_owner_idx ON saved_views (org_id, owner_id);
CREATE INDEX saved_views_workspace_idx ON saved_views (org_id) WHERE scope = 'workspace';
