-- Issues (IMPL-0002 Phase 5). Why an issue was closed, in GitHub's words
-- lowercased (completed, not_planned, duplicate) or reopened; empty for a
-- pull request and for an issue GitHub gives no reason for. And the
-- threads that left their repository, deleted or transferred: a
-- repository does not reuse a number, so a hint that arrives after the
-- removal must not bring the thread back. And the issue backfill's own
-- state, so a repository whose pull requests are backfilled gets its
-- issues without reading them again.

-- +goose Up
ALTER TABLE threads ADD COLUMN state_reason text NOT NULL DEFAULT '';

CREATE TABLE removed_threads (
    repo_id     bigint      NOT NULL,
    number      integer     NOT NULL,
    removed_at  timestamptz NOT NULL,
    PRIMARY KEY (repo_id, number)
);
GRANT SELECT, INSERT, DELETE ON removed_threads TO lore_writer;

ALTER TABLE repo_sync
    ADD COLUMN issues_state      text NOT NULL DEFAULT 'pending'
        CHECK (issues_state IN ('pending', 'running', 'done')),
    ADD COLUMN issues_cursor     text NOT NULL DEFAULT '',
    ADD COLUMN issues_started_at timestamptz,
    ADD COLUMN issues_done_at    timestamptz;

UPDATE store_meta SET schema_version = 6;

-- +goose Down
ALTER TABLE repo_sync
    DROP COLUMN issues_state,
    DROP COLUMN issues_cursor,
    DROP COLUMN issues_started_at,
    DROP COLUMN issues_done_at;
DROP TABLE removed_threads;
ALTER TABLE threads DROP COLUMN state_reason;
UPDATE store_meta SET schema_version = 5;
