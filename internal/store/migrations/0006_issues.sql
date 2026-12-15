-- Issues (IMPL-0002 Phase 5). Why an issue was closed, in GitHub's words
-- lowercased (completed, not_planned, duplicate) or reopened; empty for a
-- pull request and for an issue GitHub gives no reason for. And the
-- threads that left their repository, deleted or transferred: a
-- repository does not reuse a number, so a hint that arrives after the
-- removal must not bring the thread back.

-- +goose Up
ALTER TABLE threads ADD COLUMN state_reason text NOT NULL DEFAULT '';

CREATE TABLE removed_threads (
    repo_id     bigint      NOT NULL,
    number      integer     NOT NULL,
    removed_at  timestamptz NOT NULL,
    PRIMARY KEY (repo_id, number)
);
GRANT SELECT, INSERT, DELETE ON removed_threads TO lore_writer;

UPDATE store_meta SET schema_version = 6;

-- +goose Down
DROP TABLE removed_threads;
ALTER TABLE threads DROP COLUMN state_reason;
UPDATE store_meta SET schema_version = 5;
