-- The projections (ADR-0002): the current state the API reads, derived
-- from events and rebuildable by replaying them. Every table that holds
-- thread data carries repo_id, so the visibility filter (ADR-0004) is one
-- predicate.

-- +goose Up
CREATE TABLE installations (
    id                   bigint PRIMARY KEY,
    app                  text        NOT NULL,
    account_id           bigint      NOT NULL,
    account_login        text        NOT NULL,
    account_type         text        NOT NULL,
    repository_selection text        NOT NULL DEFAULT 'all',
    suspended_at         timestamptz,
    removed_at           timestamptz,
    updated_at           timestamptz NOT NULL
);

-- An account that owns repositories: a person or an organisation.
CREATE TABLE owners (
    id         bigint PRIMARY KEY,
    login      text        NOT NULL,
    type       text        NOT NULL,
    avatar_url text        NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL
);

CREATE INDEX owners_login_idx ON owners (lower(login));

CREATE TABLE repos (
    id              bigint PRIMARY KEY,
    owner_id        bigint      NOT NULL,
    owner_login     text        NOT NULL,
    name            text        NOT NULL,
    installation_id bigint      NOT NULL,
    private         boolean     NOT NULL,
    archived        boolean     NOT NULL DEFAULT false,
    fork            boolean     NOT NULL DEFAULT false,
    default_branch  text        NOT NULL DEFAULT '',
    -- in_scope is the installation plus lore.hcl's scope block. A
    -- repository that leaves scope is hidden at once and its rows are
    -- removed after the grace period.
    in_scope        boolean     NOT NULL,
    out_of_scope_at timestamptz,
    removed_at      timestamptz,
    -- purged_at is when the repository's threads were removed, after it
    -- had been out of scope for the grace period.
    purged_at       timestamptz,
    updated_at      timestamptz NOT NULL
);

CREATE INDEX repos_owner_idx ON repos (owner_id);
CREATE INDEX repos_installation_idx ON repos (installation_id);
CREATE INDEX repos_name_idx ON repos (lower(owner_login), lower(name));

-- Everyone seen in an event, and everyone who signed in. It is the one
-- projection a rebuild does not empty, because a person who signed in may
-- appear in no event; replaying over it leaves the same rows.
CREATE TABLE users (
    id         bigint PRIMARY KEY,
    login      text        NOT NULL,
    name       text        NOT NULL DEFAULT '',
    avatar_url text        NOT NULL DEFAULT '',
    type       text        NOT NULL DEFAULT 'User',
    is_bot     boolean     NOT NULL DEFAULT false,
    -- updated_at is when the account was last observed. An older
    -- observation does not overwrite a newer one.
    updated_at timestamptz NOT NULL
);

CREATE INDEX users_login_idx ON users (lower(login));

CREATE TABLE teams (
    id         bigint PRIMARY KEY,
    owner_id   bigint      NOT NULL,
    slug       text        NOT NULL,
    name       text        NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL
);

CREATE INDEX teams_owner_idx ON teams (owner_id, slug);

CREATE TABLE team_members (
    team_id bigint NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    user_id bigint NOT NULL,
    PRIMARY KEY (team_id, user_id)
);

CREATE INDEX team_members_user_idx ON team_members (user_id);

-- A thread is a pull request (issues come later, as kind 'issue'). Its
-- identity is (repo_id, number), the one GitHub's URLs use.
CREATE TABLE threads (
    repo_id          bigint      NOT NULL,
    number           integer     NOT NULL,
    kind             text        NOT NULL DEFAULT 'pull' CHECK (kind IN ('pull', 'issue')),
    node_id          text        NOT NULL DEFAULT '',
    title            text        NOT NULL DEFAULT '',
    body             text        NOT NULL DEFAULT '',
    state            text        NOT NULL CHECK (state IN ('open', 'closed', 'merged')),
    author_id        bigint,
    author_login     text        NOT NULL DEFAULT '',
    locked           boolean     NOT NULL DEFAULT false,
    comments_count   integer     NOT NULL DEFAULT 0,
    created_at       timestamptz NOT NULL,
    -- updated_at is GitHub's, which a comment or a review moves too. An
    -- observation older than it is not applied, and it orders the inbox.
    updated_at       timestamptz NOT NULL,
    closed_at        timestamptz,
    -- observed_at is when the newest applied observation was made, the
    -- tie-break between observations with one updated_at. It comes from
    -- the event, never from the database's clock.
    observed_at      timestamptz NOT NULL,
    PRIMARY KEY (repo_id, number)
);

CREATE INDEX threads_updated_idx ON threads (repo_id, updated_at DESC);
CREATE INDEX threads_author_idx ON threads (author_id, state);
CREATE INDEX threads_open_idx ON threads (repo_id, updated_at DESC) WHERE state = 'open';

CREATE TABLE pulls (
    repo_id          bigint  NOT NULL,
    number           integer NOT NULL,
    draft            boolean NOT NULL DEFAULT false,
    merged_at        timestamptz,
    merged_by_login  text    NOT NULL DEFAULT '',
    base_ref         text    NOT NULL DEFAULT '',
    base_sha         text    NOT NULL DEFAULT '',
    head_ref         text    NOT NULL DEFAULT '',
    head_sha         text    NOT NULL DEFAULT '',
    -- head_changed_at is when the current head was pushed, when known.
    head_changed_at  timestamptz,
    additions        integer NOT NULL DEFAULT 0,
    deletions        integer NOT NULL DEFAULT 0,
    changed_files    integer NOT NULL DEFAULT 0,
    -- The three below are GitHub's own computed answers, known only from
    -- a sync. Empty means not yet known.
    mergeable        text    NOT NULL DEFAULT '',
    review_decision  text    NOT NULL DEFAULT '',
    checks_state     text    NOT NULL DEFAULT '',
    -- files_head_sha is the head pull_files was last filled for.
    files_head_sha   text    NOT NULL DEFAULT '',
    -- snapshot_digest is the digest of the last complete snapshot
    -- applied. A sync that reads the same state again appends nothing.
    snapshot_digest  text    NOT NULL DEFAULT '',
    PRIMARY KEY (repo_id, number),
    FOREIGN KEY (repo_id, number) REFERENCES threads (repo_id, number) ON DELETE CASCADE
);

-- Changed paths and line counts only. Diff text is never stored
-- (ADR-0008).
CREATE TABLE pull_files (
    repo_id       bigint  NOT NULL,
    number        integer NOT NULL,
    path          text    NOT NULL,
    status        text    NOT NULL DEFAULT '',
    previous_path text    NOT NULL DEFAULT '',
    additions     integer NOT NULL DEFAULT 0,
    deletions     integer NOT NULL DEFAULT 0,
    PRIMARY KEY (repo_id, number, path),
    FOREIGN KEY (repo_id, number) REFERENCES threads (repo_id, number) ON DELETE CASCADE
);

-- What people wrote on a thread: issue comments, reviews and review
-- comments. id is GitHub's database id, unique within a kind. There is no
-- foreign key to threads: a comment can arrive before its thread has been
-- synced. A deleted entry keeps a tombstone row, so a late event cannot
-- bring it back.
CREATE TABLE entries (
    kind           text        NOT NULL CHECK (kind IN ('comment', 'review', 'review_comment')),
    id             bigint      NOT NULL,
    repo_id        bigint      NOT NULL,
    number         integer     NOT NULL,
    node_id        text        NOT NULL DEFAULT '',
    author_id      bigint,
    author_login   text        NOT NULL DEFAULT '',
    body           text        NOT NULL DEFAULT '',
    -- state is a review's: APPROVED, CHANGES_REQUESTED, COMMENTED,
    -- DISMISSED or PENDING.
    state          text        NOT NULL DEFAULT '',
    -- commit_sha is the commit a review or review comment was made on.
    commit_sha     text        NOT NULL DEFAULT '',
    -- The rest place a review comment in the diff.
    review_id      bigint,
    in_reply_to_id bigint,
    path           text        NOT NULL DEFAULT '',
    side           text        NOT NULL DEFAULT '',
    line           integer,
    start_line     integer,
    start_side     text        NOT NULL DEFAULT '',
    original_line  integer,
    diff_hunk      text        NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL,
    -- observed_at breaks ties between observations with one updated_at.
    observed_at    timestamptz NOT NULL,
    deleted_at     timestamptz,
    PRIMARY KEY (kind, id)
);

CREATE INDEX entries_thread_idx ON entries (repo_id, number, created_at) WHERE deleted_at IS NULL;
CREATE INDEX entries_reviews_by_author_idx ON entries (author_id, repo_id, number, created_at DESC)
    WHERE kind = 'review' AND deleted_at IS NULL;

-- What happened to a thread that is not something a person wrote:
-- opened, closed, merged, a push, a review request, a label.
CREATE TABLE timeline (
    event_id    bigint      NOT NULL,
    seq         integer     NOT NULL,
    repo_id     bigint      NOT NULL,
    number      integer     NOT NULL,
    kind        text        NOT NULL,
    actor_login text        NOT NULL DEFAULT '',
    subject     text        NOT NULL DEFAULT '',
    occurred_at timestamptz NOT NULL,
    PRIMARY KEY (event_id, seq),
    FOREIGN KEY (repo_id, number) REFERENCES threads (repo_id, number) ON DELETE CASCADE
);

CREATE INDEX timeline_thread_idx ON timeline (repo_id, number, occurred_at);

-- The labels a repository defines, for filtering by one. A thread's own
-- labels are in thread_labels, colour included, because they are replaced
-- whole with the thread.
CREATE TABLE labels (
    repo_id     bigint NOT NULL,
    name        text   NOT NULL,
    color       text   NOT NULL DEFAULT '',
    description text   NOT NULL DEFAULT '',
    updated_at  timestamptz NOT NULL,
    PRIMARY KEY (repo_id, name)
);

CREATE TABLE thread_labels (
    repo_id bigint  NOT NULL,
    number  integer NOT NULL,
    name    text    NOT NULL,
    color   text    NOT NULL DEFAULT '',
    PRIMARY KEY (repo_id, number, name),
    FOREIGN KEY (repo_id, number) REFERENCES threads (repo_id, number) ON DELETE CASCADE
);

CREATE INDEX thread_labels_name_idx ON thread_labels (repo_id, name);

-- Who has been asked to review: a person or a team.
CREATE TABLE review_requests (
    repo_id        bigint      NOT NULL,
    number         integer     NOT NULL,
    reviewer_kind  text        NOT NULL CHECK (reviewer_kind IN ('user', 'team')),
    reviewer_id    bigint      NOT NULL,
    -- reviewer_name is the login, or the team's slug.
    reviewer_name  text        NOT NULL DEFAULT '',
    PRIMARY KEY (repo_id, number, reviewer_kind, reviewer_id),
    FOREIGN KEY (repo_id, number) REFERENCES threads (repo_id, number) ON DELETE CASCADE
);

CREATE INDEX review_requests_reviewer_idx ON review_requests (reviewer_kind, reviewer_id);

CREATE TABLE assignees (
    repo_id bigint  NOT NULL,
    number  integer NOT NULL,
    user_id bigint  NOT NULL,
    login   text    NOT NULL DEFAULT '',
    PRIMARY KEY (repo_id, number, user_id),
    FOREIGN KEY (repo_id, number) REFERENCES threads (repo_id, number) ON DELETE CASCADE
);

CREATE INDEX assignees_user_idx ON assignees (user_id);

UPDATE store_meta SET schema_version = 2;

-- +goose Down
UPDATE store_meta SET schema_version = 1;
DROP TABLE assignees;
DROP TABLE review_requests;
DROP TABLE thread_labels;
DROP TABLE labels;
DROP TABLE timeline;
DROP TABLE entries;
DROP TABLE pull_files;
DROP TABLE pulls;
DROP TABLE threads;
DROP TABLE team_members;
DROP TABLE teams;
DROP TABLE users;
DROP TABLE repos;
DROP TABLE owners;
DROP TABLE installations;
