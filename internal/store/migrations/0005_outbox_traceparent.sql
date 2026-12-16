-- The W3C traceparent of the work that queued an outbox row, so that one
-- trace runs from a delivery in ingest through Temporal to the sync in
-- the worker (IMPL-0002 Phase 2). Null for rows queued outside a trace.
-- lore_writer's INSERT grant covers the new column.

-- +goose Up
ALTER TABLE outbox ADD COLUMN traceparent text;
UPDATE store_meta SET schema_version = 5;

-- +goose Down
ALTER TABLE outbox DROP COLUMN traceparent;
UPDATE store_meta SET schema_version = 4;
