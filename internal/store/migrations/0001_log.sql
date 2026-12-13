-- The log (ADR-0002): what lore learned, in the order it learned it.
-- events is append-only. deliveries records every webhook received, and
-- outbox holds work to hand to Temporal after the transaction commits.

-- +goose Up
CREATE TABLE store_meta (
    singleton      boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    schema_version integer NOT NULL
);
INSERT INTO store_meta (schema_version) VALUES (1);

-- One row per mutation. payload is the mutation in lore's own shape (see
-- internal/store/mutation.go), not GitHub's payload, so replay does not
-- depend on GitHub's schema, and version says which shape. key makes an
-- append idempotent: an observation that was already recorded is skipped.
-- An event is applied to the projections in the transaction that inserts
-- it, and ids are allocated in apply order (a per-repository lock sees to
-- that), so replaying by id reproduces the projections.
CREATE TABLE events (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    key             text        NOT NULL UNIQUE,
    source          text        NOT NULL CHECK (source IN ('webhook', 'sync', 'backfill', 'action')),
    kind            text        NOT NULL,
    version         smallint    NOT NULL DEFAULT 1,
    -- subject names the state a mutation replaces whole, such as
    -- "thread:<repo>/<number>" or "entry:<kind>/<id>", and is empty for
    -- a mutation that is a change rather than a state. Retention trims
    -- only an event that a later applied one with the same subject has
    -- replaced.
    subject         text        NOT NULL DEFAULT '',
    -- outcome is 'stale' when the projections already held something
    -- newer and the mutation was recorded but not applied.
    outcome         text        NOT NULL DEFAULT 'applied' CHECK (outcome IN ('applied', 'stale')),
    installation_id bigint,
    repo_id         bigint,
    thread_number   integer,
    actor_login     text,
    -- delivery_guid is the webhook delivery the event came from, if any.
    delivery_guid   text,
    -- observed_at is when lore observed it: the delivery's arrival, or
    -- the time GitHub answered a sync. It is set by the caller.
    observed_at     timestamptz NOT NULL,
    recorded_at     timestamptz NOT NULL DEFAULT now(),
    -- payload is null once retention has trimmed a superseded event, or
    -- the event's repository was purged. A rebuild skips such an event.
    payload         jsonb,
    trimmed_at      timestamptz
);

CREATE INDEX events_thread_idx ON events (repo_id, thread_number, id);
CREATE INDEX events_recorded_idx ON events (recorded_at);
CREATE INDEX events_subject_idx ON events (subject, id) WHERE subject <> '';

-- One row per webhook delivery, keyed by X-GitHub-Delivery, written in
-- the same transaction as the events it produced (or alone, when it
-- produced none). A redelivery of the same GUID is recognised here before
-- anything else is done.
CREATE TABLE deliveries (
    guid            text PRIMARY KEY,
    event           text        NOT NULL,
    action          text        NOT NULL DEFAULT '',
    app             text        NOT NULL DEFAULT '',
    installation_id bigint,
    repo_id         bigint,
    received_at     timestamptz NOT NULL DEFAULT now(),
    status          text        NOT NULL CHECK (status IN ('applied', 'ignored', 'failed')),
    error           text        NOT NULL DEFAULT '',
    -- payload is GitHub's body, kept until retention trims it so a
    -- delivery can be examined or reprocessed.
    payload         jsonb,
    trimmed_at      timestamptz
);

CREATE INDEX deliveries_received_idx ON deliveries (received_at);

-- Work that must happen after a transaction commits, such as signalling
-- a thread's sync workflow. A dispatcher claims rows with SKIP LOCKED.
-- Rows nobody has claimed yet collapse into one per (kind, dedupe_key).
-- A claimed row no longer absorbs new ones: whoever claimed it may have
-- handed it on already, and what is asked for after that is new work. A
-- claim holds a row until not_before; a row that could not be handed on
-- waits until then, longer each time.
CREATE TABLE outbox (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind       text        NOT NULL,
    dedupe_key text        NOT NULL,
    payload    jsonb       NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    attempts   integer     NOT NULL DEFAULT 0,
    last_error text        NOT NULL DEFAULT '',
    not_before timestamptz,
    claimed_at timestamptz,
    done_at    timestamptz
);

CREATE UNIQUE INDEX outbox_unclaimed_key ON outbox (kind, dedupe_key) WHERE claimed_at IS NULL;
CREATE INDEX outbox_pending_idx ON outbox (id) WHERE done_at IS NULL;

-- +goose Down
DROP TABLE outbox;
DROP TABLE deliveries;
DROP TABLE events;
DROP TABLE store_meta;
