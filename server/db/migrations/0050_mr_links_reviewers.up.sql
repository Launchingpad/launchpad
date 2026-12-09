-- LAUN-309 (decisions-T57): the handles a change request asks for a review
-- from, as the host's webhook or API names them (lower case; the same text
-- rules as mr_links.author). A replaced list, never a history. It holds no
-- email, no name and no token.
ALTER TABLE mr_links
    ADD COLUMN requested_reviewers text[] NOT NULL DEFAULT '{}',
    ADD CONSTRAINT mr_links_requested_reviewers_check
        CHECK (cardinality(requested_reviewers) <= 50);

-- "Awaiting my review" asks: a link whose reviewers hold my handle (the
-- state is a filter of the page, so the index is not partial).
CREATE INDEX mr_links_reviewers_idx ON mr_links USING gin (requested_reviewers);
