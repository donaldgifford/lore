-- State that is not derived from events, and so is not touched by a
-- projection rebuild: where sync has got to, and what belongs to a person
-- (their tokens, sessions, cached visibility, drafts) or records what
-- they did (the audit log). Nothing here has a foreign key into a
-- projection table, so a rebuild can truncate those freely.

-- +goose Up

-- Where backfill has got to for a repository.
CREATE TABLE repo_sync (
    repo_id             bigint PRIMARY KEY,
    backfill_state      text        NOT NULL DEFAULT 'pending'
        CHECK (backfill_state IN ('pending', 'running', 'done')),
    -- backfill_cursor is the GraphQL cursor of the last page applied.
    backfill_cursor     text        NOT NULL DEFAULT '',
    backfill_started_at timestamptz,
    backfill_done_at    timestamptz,
    updated_at          timestamptz NOT NULL DEFAULT now()
);

-- Where repair has got to for an installation.
CREATE TABLE installation_sync (
    installation_id   bigint PRIMARY KEY,
    -- repaired_through is the watermark of the last successful repair:
    -- every thread updated before it has been checked.
    repaired_through  timestamptz,
    -- last_delivery_id is the newest hook delivery attempt examined.
    last_delivery_id  bigint      NOT NULL DEFAULT 0,
    last_repair_at    timestamptz,
    last_repair_error text        NOT NULL DEFAULT '',
    updated_at        timestamptz NOT NULL DEFAULT now()
);

-- A signed-in person's GitHub tokens, sealed. The database holds
-- ciphertext only (ADR-0003).
CREATE TABLE user_tokens (
    user_id            bigint PRIMARY KEY,
    login              text        NOT NULL,
    app                text        NOT NULL,
    access_token       bytea       NOT NULL,
    refresh_token      bytea       NOT NULL,
    access_expires_at  timestamptz NOT NULL,
    refresh_expires_at timestamptz NOT NULL,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);

-- A browser session. id_hash is the SHA-256 of the session id, so a copy
-- of this table does not hold anything a browser could present.
CREATE TABLE sessions (
    id_hash      bytea PRIMARY KEY,
    user_id      bigint      NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    user_agent   text        NOT NULL DEFAULT ''
);

CREATE INDEX sessions_user_idx ON sessions (user_id);
CREATE INDEX sessions_expires_idx ON sessions (expires_at);

-- When a person's repository set was last read from GitHub (ADR-0004).
-- A person with no visible repository still has a row here.
CREATE TABLE user_access (
    user_id      bigint PRIMARY KEY,
    refreshed_at timestamptz NOT NULL,
    stale        boolean     NOT NULL DEFAULT false
);

-- The repositories GitHub listed for a person, with the permissions it
-- reported for each.
CREATE TABLE user_repo_access (
    user_id      bigint  NOT NULL,
    repo_id      bigint  NOT NULL,
    can_pull     boolean NOT NULL DEFAULT false,
    can_triage   boolean NOT NULL DEFAULT false,
    can_push     boolean NOT NULL DEFAULT false,
    can_maintain boolean NOT NULL DEFAULT false,
    can_admin    boolean NOT NULL DEFAULT false,
    PRIMARY KEY (user_id, repo_id)
);

CREATE INDEX user_repo_access_repo_idx ON user_repo_access (repo_id);

-- A review being written: the body and line comments, per person and
-- head commit.
CREATE TABLE review_drafts (
    user_id    bigint      NOT NULL,
    repo_id    bigint      NOT NULL,
    number     integer     NOT NULL,
    head_sha   text        NOT NULL,
    body       text        NOT NULL DEFAULT '',
    comments   jsonb       NOT NULL DEFAULT '[]'::jsonb,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, repo_id, number, head_sha)
);

CREATE TABLE viewed_files (
    user_id   bigint      NOT NULL,
    repo_id   bigint      NOT NULL,
    number    integer     NOT NULL,
    head_sha  text        NOT NULL,
    path      text        NOT NULL,
    viewed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, repo_id, number, head_sha, path)
);

-- Every action a person attempted through lore (ADR-0005). The row is
-- written before GitHub is called and completed after.
CREATE TABLE audit_log (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id       bigint      NOT NULL,
    login         text        NOT NULL,
    action        text        NOT NULL,
    surface       text        NOT NULL DEFAULT 'ui',
    repo_id       bigint,
    number        integer,
    commit_sha    text        NOT NULL DEFAULT '',
    request_id    text        NOT NULL DEFAULT '',
    detail        jsonb       NOT NULL DEFAULT '{}'::jsonb,
    outcome       text        NOT NULL DEFAULT 'intent'
        CHECK (outcome IN ('intent', 'done', 'refused', 'failed')),
    github_status integer,
    error         text        NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    completed_at  timestamptz
);

CREATE INDEX audit_log_user_idx ON audit_log (user_id, created_at DESC);
CREATE INDEX audit_log_thread_idx ON audit_log (repo_id, number, created_at DESC);

UPDATE store_meta SET schema_version = 3;

-- +goose Down
UPDATE store_meta SET schema_version = 2;
DROP TABLE audit_log;
DROP TABLE viewed_files;
DROP TABLE review_drafts;
DROP TABLE user_repo_access;
DROP TABLE user_access;
DROP TABLE sessions;
DROP TABLE user_tokens;
DROP TABLE installation_sync;
DROP TABLE repo_sync;
