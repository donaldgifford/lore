-- What the status page reads (IMPL-0002 Phase 11): the api role may see
-- when deliveries arrived and what work is waiting, by column, and never
-- a delivery's or a row's payload, a GUID or an error.

-- +goose Up
GRANT SELECT (received_at) ON deliveries TO lore_api;
GRANT SELECT (id, kind, created_at, done_at) ON outbox TO lore_api;

UPDATE store_meta SET schema_version = 8;

-- +goose Down
REVOKE SELECT (received_at) ON deliveries FROM lore_api;
REVOKE SELECT (id, kind, created_at, done_at) ON outbox FROM lore_api;
UPDATE store_meta SET schema_version = 7;
