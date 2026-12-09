DROP INDEX mr_links_reviewers_idx;
ALTER TABLE mr_links
    DROP CONSTRAINT mr_links_requested_reviewers_check,
    DROP COLUMN requested_reviewers;
