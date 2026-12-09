-- LAUN-287 (docs/internal/decisions-T110-customers.md): customers and customer
-- requests.
--
-- A customer is an org-wide record: name, domains, owner, status, tier, size,
-- revenue (free units) and notes. A customer request is one piece of feedback
-- from a customer: the text, a source link, who asked, when, and an importance
-- flag. It is attached to at most one issue OR one project (or to neither: it
-- then sits on the customer page alone). A request can move between issues.
--
-- Every reference is a composite (org_id, x_id) foreign key: a row cannot name
-- another org's customer, issue, project or member. The owner is an org member;
-- a member who leaves the org leaves their customers ownerless (SET NULL) and
-- their requests without an author. A customer delete takes its requests; an
-- issue or project delete takes the requests attached to it, so a request about
-- a hidden team's issue never becomes visible to every member (T110 #6).
-- requester_name and requester_email are personal data: the move bundle copies
-- them (internal/move registry) and a customer delete removes them.
CREATE TABLE customers (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id     uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    name       text        NOT NULL,
    domains    text[]      NOT NULL DEFAULT '{}',
    owner_id   uuid,
    status     text        NOT NULL DEFAULT 'active',
    tier       text        NOT NULL DEFAULT '',
    size       integer,
    revenue    bigint,
    notes      text        NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT customers_org_id_uq UNIQUE (org_id, id),
    CONSTRAINT customers_name_chk CHECK (char_length(name) BETWEEN 1 AND 120),
    CONSTRAINT customers_domains_chk CHECK (cardinality(domains) <= 10),
    CONSTRAINT customers_status_chk CHECK (status IN ('prospect', 'active', 'churned')),
    CONSTRAINT customers_tier_chk CHECK (char_length(tier) <= 40),
    CONSTRAINT customers_size_chk CHECK (size IS NULL OR size >= 0),
    CONSTRAINT customers_revenue_chk CHECK (revenue IS NULL OR revenue >= 0),
    CONSTRAINT customers_notes_chk CHECK (char_length(notes) <= 10000),
    CONSTRAINT customers_owner_fk FOREIGN KEY (org_id, owner_id)
        REFERENCES org_members (org_id, user_id) ON DELETE SET NULL (owner_id)
);

CREATE UNIQUE INDEX customers_name_uq ON customers (org_id, lower(name));
CREATE INDEX customers_owner_idx ON customers (org_id, owner_id) WHERE owner_id IS NOT NULL;

CREATE TABLE customer_requests (
    id              uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id          uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    customer_id     uuid        NOT NULL,
    body            text        NOT NULL,
    source_url      text,
    requester_name  text        NOT NULL DEFAULT '',
    requester_email text        NOT NULL DEFAULT '',
    important       boolean     NOT NULL DEFAULT false,
    requested_at    timestamptz NOT NULL DEFAULT now(),
    issue_id        uuid,
    project_id      uuid,
    created_by      uuid,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT customer_requests_org_id_uq UNIQUE (org_id, id),
    CONSTRAINT customer_requests_body_chk CHECK (char_length(body) BETWEEN 1 AND 10000),
    CONSTRAINT customer_requests_source_chk CHECK (source_url IS NULL OR char_length(source_url) BETWEEN 1 AND 2048),
    CONSTRAINT customer_requests_requester_chk CHECK (char_length(requester_name) <= 200 AND char_length(requester_email) <= 320),
    CONSTRAINT customer_requests_one_target CHECK (num_nonnulls(issue_id, project_id) <= 1),
    CONSTRAINT customer_requests_customer_fk FOREIGN KEY (org_id, customer_id)
        REFERENCES customers (org_id, id) ON DELETE CASCADE,
    CONSTRAINT customer_requests_issue_fk FOREIGN KEY (org_id, issue_id)
        REFERENCES issues (org_id, id) ON DELETE CASCADE,
    CONSTRAINT customer_requests_project_fk FOREIGN KEY (org_id, project_id)
        REFERENCES projects (org_id, id) ON DELETE CASCADE,
    CONSTRAINT customer_requests_creator_fk FOREIGN KEY (org_id, created_by)
        REFERENCES org_members (org_id, user_id) ON DELETE SET NULL (created_by)
);

CREATE INDEX customer_requests_customer_idx ON customer_requests (org_id, customer_id, requested_at DESC);
CREATE INDEX customer_requests_issue_idx ON customer_requests (org_id, issue_id) WHERE issue_id IS NOT NULL;
CREATE INDEX customer_requests_project_idx ON customer_requests (org_id, project_id) WHERE project_id IS NOT NULL;
CREATE INDEX customer_requests_creator_idx ON customer_requests (org_id, created_by) WHERE created_by IS NOT NULL;
