-- Why an issue was closed, in GitHub's words lowercased (completed,
-- not_planned, duplicate) or reopened; empty for a pull request and for
-- an issue GitHub gives no reason for (IMPL-0002 Phase 5). lore_writer's
-- grants on threads cover the new column.

-- +goose Up
ALTER TABLE threads ADD COLUMN state_reason text NOT NULL DEFAULT '';
UPDATE store_meta SET schema_version = 6;

-- +goose Down
ALTER TABLE threads DROP COLUMN state_reason;
UPDATE store_meta SET schema_version = 5;
