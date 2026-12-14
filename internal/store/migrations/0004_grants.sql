-- Grants to the roles the operator creates (see dev/postgres/roles.sql).
-- The migration runs as lore_owner, which owns every object here. No role
-- but the owner can DELETE an event, and the writer can UPDATE one only to
-- mark it stale as it is recorded or to trim its payload.

-- +goose Up
GRANT USAGE ON SCHEMA public TO lore_writer, lore_api;

-- Both roles read the projections and the state tables they need.
GRANT SELECT ON ALL TABLES IN SCHEMA public TO lore_writer;
GRANT SELECT ON
    store_meta, installations, owners, repos, users, teams, team_members,
    threads, pulls, pull_files, entries, timeline, labels, thread_labels,
    review_requests, assignees, repo_sync, installation_sync
TO lore_api;

-- lore_writer (ingest and worker): appends to the log, applies it to the
-- projections, and keeps sync state.
GRANT INSERT ON events, deliveries, outbox TO lore_writer;
GRANT UPDATE (outcome, payload, trimmed_at) ON events TO lore_writer;
GRANT UPDATE (status, error, payload, trimmed_at) ON deliveries TO lore_writer;
GRANT DELETE ON deliveries TO lore_writer;
GRANT UPDATE (attempts, last_error, not_before, claimed_at, done_at) ON outbox TO lore_writer;
GRANT DELETE ON outbox TO lore_writer;
GRANT INSERT, UPDATE, DELETE ON
    installations, owners, repos, users, teams, team_members,
    threads, pulls, pull_files, entries, timeline, labels, thread_labels,
    review_requests, assignees, repo_sync, installation_sync
TO lore_writer;
-- The worker invalidates cached visibility when access changes on GitHub,
-- removes a person's tokens and sessions when GitHub revokes them, and
-- removes what people kept for a repository when it is purged.
GRANT UPDATE (stale) ON user_access TO lore_writer;
GRANT DELETE ON user_tokens, sessions, user_repo_access, review_drafts, viewed_files TO lore_writer;

-- lore_api (the api role): reads projections, and writes only what
-- belongs to a person or records what they did. It cannot write the log,
-- the outbox or a projection: after a person acts, the api role asks the
-- worker to record it (ADR-0005).
GRANT SELECT, INSERT, UPDATE, DELETE ON
    user_tokens, sessions, user_access, user_repo_access, review_drafts, viewed_files
TO lore_api;
GRANT SELECT, INSERT ON audit_log TO lore_api;
GRANT UPDATE (outcome, github_status, error, completed_at, detail) ON audit_log TO lore_api;
-- users is the one projection the api role writes: the person signing in
-- may never have appeared in an event.
GRANT INSERT, UPDATE ON users TO lore_api;

UPDATE store_meta SET schema_version = 4;

-- +goose Down
UPDATE store_meta SET schema_version = 3;
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM lore_writer, lore_api;
REVOKE USAGE ON SCHEMA public FROM lore_writer, lore_api;
