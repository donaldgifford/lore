-- The search index's pairs (IMPL-0002 Phase 8, question 6). Postgres names
-- the live pair: a rebuild makes a new one beside it and goes live in one
-- transaction with queueing every thread changed while it built, which is
-- safe to retry, and going back is one row. A pair is building, live, or
-- retired, and Meilisearch's copy of a retired pair is deleted an hour
-- after it was replaced.

-- +goose Up
CREATE TABLE search_index (
    -- suffix names the pair: threads_<suffix> and entries_<suffix>.
    suffix      text        PRIMARY KEY,
    -- version is search.Version of the build that made it.
    version     integer     NOT NULL,
    state       text        NOT NULL CHECK (state IN ('building', 'live', 'retired')),
    -- since_event is the newest event recorded when the build began:
    -- what is recorded after it is queued again when the pair goes live.
    since_event bigint      NOT NULL,
    started_at  timestamptz NOT NULL,
    built_at    timestamptz,
    retired_at  timestamptz
);
CREATE UNIQUE INDEX search_index_one_live ON search_index ((state)) WHERE state = 'live';
GRANT SELECT ON search_index TO lore_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON search_index TO lore_writer;

UPDATE store_meta SET schema_version = 7;

-- +goose Down
DROP TABLE search_index;
UPDATE store_meta SET schema_version = 6;
