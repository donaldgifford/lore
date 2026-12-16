-- Applying a mutation to the projections. Each of these runs inside the
-- transaction that recorded the event, or inside a rebuild.

-- name: UpsertUsers :exec
INSERT INTO users (id, login, name, avatar_url, type, is_bot, updated_at)
SELECT u.id, u.login, u.name, u.avatar_url, u.type, u.type = 'Bot', @observed_at::timestamptz
FROM (
    SELECT
        unnest(@ids::bigint[]) AS id,
        unnest(@logins::text[]) AS login,
        unnest(@names::text[]) AS name,
        unnest(@avatar_urls::text[]) AS avatar_url,
        unnest(@types::text[]) AS type
) AS u
ORDER BY u.id
ON CONFLICT (id) DO UPDATE SET
    login      = excluded.login,
    name       = CASE WHEN excluded.name <> '' THEN excluded.name ELSE users.name END,
    avatar_url = CASE WHEN excluded.avatar_url <> '' THEN excluded.avatar_url ELSE users.avatar_url END,
    type       = excluded.type,
    is_bot     = excluded.is_bot,
    updated_at = excluded.updated_at
WHERE excluded.updated_at >= users.updated_at;

-- name: UpsertInstallation :exec
INSERT INTO installations (
    id, app, account_id, account_login, account_type, repository_selection,
    suspended_at, removed_at, updated_at
) VALUES (
    @id, @app, @account_id, @account_login, @account_type, @repository_selection,
    @suspended_at, NULL, @observed_at
)
ON CONFLICT (id) DO UPDATE SET
    app                  = excluded.app,
    account_id           = excluded.account_id,
    account_login        = excluded.account_login,
    account_type         = excluded.account_type,
    repository_selection = excluded.repository_selection,
    suspended_at         = excluded.suspended_at,
    removed_at           = NULL,
    updated_at           = excluded.updated_at;

-- name: RemoveInstallation :exec
UPDATE installations SET removed_at = @observed_at::timestamptz, updated_at = @observed_at::timestamptz WHERE id = @id;

-- name: RemoveInstallationRepos :exec
UPDATE repos
SET in_scope        = false,
    out_of_scope_at = COALESCE(out_of_scope_at, @observed_at::timestamptz),
    removed_at      = COALESCE(removed_at, @observed_at::timestamptz),
    updated_at      = @observed_at::timestamptz
WHERE installation_id = @installation_id;

-- name: UpsertOwner :exec
INSERT INTO owners (id, login, type, avatar_url, updated_at)
VALUES (@id, @login, @type, @avatar_url, @observed_at)
ON CONFLICT (id) DO UPDATE SET
    login      = excluded.login,
    type       = excluded.type,
    avatar_url = excluded.avatar_url,
    updated_at = excluded.updated_at;

-- name: UpsertRepo :exec
INSERT INTO repos (
    id, owner_id, owner_login, name, installation_id, private, archived,
    fork, default_branch, in_scope, out_of_scope_at, updated_at
) VALUES (
    @id, @owner_id, @owner_login, @name, @installation_id, @private, @archived,
    @fork, @default_branch, @in_scope,
    CASE WHEN @in_scope THEN NULL ELSE @observed_at::timestamptz END,
    @observed_at
)
ON CONFLICT (id) DO UPDATE SET
    owner_id        = excluded.owner_id,
    owner_login     = excluded.owner_login,
    name            = excluded.name,
    installation_id = excluded.installation_id,
    private         = excluded.private,
    archived        = excluded.archived,
    fork            = excluded.fork,
    default_branch  = excluded.default_branch,
    in_scope        = excluded.in_scope,
    out_of_scope_at = CASE
        WHEN excluded.in_scope THEN NULL
        ELSE COALESCE(repos.out_of_scope_at, excluded.updated_at)
    END,
    removed_at      = NULL,
    purged_at       = CASE WHEN excluded.in_scope THEN NULL ELSE repos.purged_at END,
    updated_at      = excluded.updated_at;

-- name: RemoveRepo :exec
UPDATE repos
SET in_scope        = false,
    out_of_scope_at = COALESCE(out_of_scope_at, @observed_at::timestamptz),
    removed_at      = @observed_at::timestamptz,
    updated_at      = @observed_at::timestamptz
WHERE id = @id;

-- name: MarkRepoPurged :exec
UPDATE repos SET purged_at = @observed_at::timestamptz WHERE id = @id;

-- name: DeleteRepoThreads :exec
DELETE FROM threads WHERE repo_id = @repo_id;

-- name: InsertRemovedThread :exec
INSERT INTO removed_threads (repo_id, number, removed_at)
VALUES (@repo_id, @number, @removed_at)
ON CONFLICT (repo_id, number) DO NOTHING;

-- name: IsThreadRemoved :one
SELECT EXISTS (SELECT 1 FROM removed_threads WHERE repo_id = @repo_id AND number = @number);

-- name: DeleteRepoRemovedThreads :exec
DELETE FROM removed_threads WHERE repo_id = @repo_id;

-- name: DeleteAllRemovedThreads :exec
DELETE FROM removed_threads;

-- name: DeleteThread :execrows
DELETE FROM threads WHERE repo_id = @repo_id AND number = @number;

-- name: DeleteThreadEntries :exec
DELETE FROM entries WHERE repo_id = @repo_id AND number = @number;

-- name: DeleteRepoEntries :exec
DELETE FROM entries WHERE repo_id = @repo_id;

-- name: DeleteRepoLabels :exec
DELETE FROM labels WHERE repo_id = @repo_id;

-- name: GetThreadForUpdate :one
SELECT updated_at, observed_at FROM threads
WHERE repo_id = @repo_id AND number = @number
FOR UPDATE;

-- name: GetPull :one
SELECT * FROM pulls WHERE repo_id = @repo_id AND number = @number;

-- name: GetThreadComments :one
SELECT comments_count FROM threads WHERE repo_id = @repo_id AND number = @number;

-- name: UpsertThread :exec
INSERT INTO threads (
    repo_id, number, kind, node_id, title, body, state, state_reason, author_id,
    author_login, locked, comments_count, created_at, updated_at, closed_at,
    observed_at
) VALUES (
    @repo_id, @number, @kind, @node_id, @title, @body, @state, @state_reason, @author_id,
    @author_login, @locked, @comments_count, @created_at, @updated_at, @closed_at,
    @observed_at
)
ON CONFLICT (repo_id, number) DO UPDATE SET
    node_id        = excluded.node_id,
    title          = excluded.title,
    body           = excluded.body,
    state          = excluded.state,
    state_reason   = excluded.state_reason,
    author_id      = excluded.author_id,
    author_login   = excluded.author_login,
    locked         = excluded.locked,
    comments_count = excluded.comments_count,
    created_at     = excluded.created_at,
    updated_at     = excluded.updated_at,
    closed_at      = excluded.closed_at,
    observed_at    = excluded.observed_at;

-- name: UpsertPull :exec
INSERT INTO pulls (
    repo_id, number, draft, merged_at, merged_by_login, base_ref, base_sha,
    head_ref, head_sha, head_changed_at, additions, deletions, changed_files,
    mergeable, review_decision, checks_state, files_head_sha, snapshot_digest
) VALUES (
    @repo_id, @number, @draft, @merged_at, @merged_by_login, @base_ref, @base_sha,
    @head_ref, @head_sha, @head_changed_at, @additions, @deletions, @changed_files,
    @mergeable, @review_decision, @checks_state, @files_head_sha, @snapshot_digest
)
ON CONFLICT (repo_id, number) DO UPDATE SET
    draft           = excluded.draft,
    merged_at       = excluded.merged_at,
    merged_by_login = excluded.merged_by_login,
    base_ref        = excluded.base_ref,
    base_sha        = excluded.base_sha,
    head_ref        = excluded.head_ref,
    head_sha        = excluded.head_sha,
    head_changed_at = excluded.head_changed_at,
    additions       = excluded.additions,
    deletions       = excluded.deletions,
    changed_files   = excluded.changed_files,
    mergeable       = excluded.mergeable,
    review_decision = excluded.review_decision,
    checks_state    = excluded.checks_state,
    files_head_sha  = excluded.files_head_sha,
    snapshot_digest = excluded.snapshot_digest;

-- name: DeletePullFiles :exec
DELETE FROM pull_files WHERE repo_id = @repo_id AND number = @number;

-- name: InsertPullFiles :exec
INSERT INTO pull_files (repo_id, number, path, status, previous_path, additions, deletions)
SELECT @repo_id, @number, f.path, f.status, f.previous_path, f.additions, f.deletions
FROM (
    SELECT
        unnest(@paths::text[]) AS path,
        unnest(@statuses::text[]) AS status,
        unnest(@previous_paths::text[]) AS previous_path,
        unnest(@additions::int[]) AS additions,
        unnest(@deletions::int[]) AS deletions
) AS f
ON CONFLICT (repo_id, number, path) DO NOTHING;

-- name: DeleteThreadLabels :exec
DELETE FROM thread_labels WHERE repo_id = @repo_id AND number = @number;

-- name: InsertThreadLabels :exec
INSERT INTO thread_labels (repo_id, number, name, color)
SELECT @repo_id, @number, unnest(@names::text[]), unnest(@colors::text[])
ON CONFLICT (repo_id, number, name) DO NOTHING;

-- name: SetThreadLabelColor :exec
UPDATE thread_labels SET color = @color WHERE repo_id = @repo_id AND name = @name;

-- name: UpsertLabel :exec
INSERT INTO labels (repo_id, name, color, description, updated_at)
VALUES (@repo_id, @name, @color, @description, @observed_at)
ON CONFLICT (repo_id, name) DO UPDATE SET
    color       = excluded.color,
    description = excluded.description,
    updated_at  = excluded.updated_at;

-- name: DeleteLabel :exec
DELETE FROM labels WHERE repo_id = @repo_id AND name = @name;

-- name: RenameThreadLabel :exec
UPDATE thread_labels AS tl
SET name = @name
WHERE tl.repo_id = @repo_id
  AND tl.name = @previous_name
  AND NOT EXISTS (
      SELECT 1 FROM thread_labels AS o
      WHERE o.repo_id = tl.repo_id AND o.number = tl.number AND o.name = @name
  );

-- name: DeleteThreadLabelByName :exec
DELETE FROM thread_labels WHERE repo_id = @repo_id AND name = @name;

-- name: DeleteReviewRequests :exec
DELETE FROM review_requests WHERE repo_id = @repo_id AND number = @number;

-- name: InsertReviewRequests :exec
INSERT INTO review_requests (repo_id, number, reviewer_kind, reviewer_id, reviewer_name)
SELECT @repo_id, @number, r.kind, r.id, r.name
FROM (
    SELECT
        unnest(@kinds::text[]) AS kind,
        unnest(@ids::bigint[]) AS id,
        unnest(@names::text[]) AS name
) AS r
ON CONFLICT (repo_id, number, reviewer_kind, reviewer_id) DO NOTHING;

-- name: DeleteAssignees :exec
DELETE FROM assignees WHERE repo_id = @repo_id AND number = @number;

-- name: InsertAssignees :exec
INSERT INTO assignees (repo_id, number, user_id, login)
SELECT @repo_id, @number, a.id, a.login
FROM (
    SELECT
        unnest(@ids::bigint[]) AS id,
        unnest(@logins::text[]) AS login
) AS a
ON CONFLICT (repo_id, number, user_id) DO NOTHING;

-- name: InsertTimeline :exec
INSERT INTO timeline (event_id, seq, repo_id, number, kind, actor_login, subject, occurred_at)
VALUES (@event_id, @seq, @repo_id, @number, @kind, @actor_login, @subject, @occurred_at)
ON CONFLICT (event_id, seq) DO NOTHING;

-- name: GetEntryForUpdate :one
SELECT updated_at, observed_at, state, deleted_at FROM entries
WHERE kind = @kind AND id = @id
FOR UPDATE;

-- name: UpsertEntry :exec
INSERT INTO entries (
    kind, id, repo_id, number, node_id, author_id, author_login, body, state,
    commit_sha, review_id, in_reply_to_id, path, side, line, start_line,
    start_side, original_line, diff_hunk, created_at, updated_at, observed_at
) VALUES (
    @kind, @id, @repo_id, @number, @node_id, @author_id, @author_login, @body, @state,
    @commit_sha, @review_id, @in_reply_to_id, @path, @side, @line, @start_line,
    @start_side, @original_line, @diff_hunk, @created_at, @updated_at, @observed_at
)
ON CONFLICT (kind, id) DO UPDATE SET
    repo_id        = excluded.repo_id,
    number         = excluded.number,
    node_id        = excluded.node_id,
    author_id      = excluded.author_id,
    author_login   = excluded.author_login,
    body           = excluded.body,
    state          = excluded.state,
    commit_sha     = excluded.commit_sha,
    review_id      = excluded.review_id,
    in_reply_to_id = excluded.in_reply_to_id,
    path           = excluded.path,
    side           = excluded.side,
    line           = excluded.line,
    start_line     = excluded.start_line,
    start_side     = excluded.start_side,
    original_line  = excluded.original_line,
    diff_hunk      = excluded.diff_hunk,
    created_at     = excluded.created_at,
    updated_at     = excluded.updated_at,
    observed_at    = excluded.observed_at;

-- name: TombstoneEntry :exec
INSERT INTO entries (kind, id, repo_id, number, created_at, updated_at, observed_at, deleted_at)
VALUES (@kind, @id, @repo_id, @number, @observed_at, @observed_at, @observed_at, @observed_at)
ON CONFLICT (kind, id) DO UPDATE SET
    repo_id        = excluded.repo_id,
    number         = excluded.number,
    node_id        = '',
    author_id      = NULL,
    author_login   = '',
    body           = '',
    state          = '',
    commit_sha     = '',
    review_id      = NULL,
    in_reply_to_id = NULL,
    path           = '',
    side           = '',
    line           = NULL,
    start_line     = NULL,
    start_side     = '',
    original_line  = NULL,
    diff_hunk      = '',
    created_at     = excluded.created_at,
    updated_at     = excluded.updated_at,
    observed_at    = excluded.observed_at,
    deleted_at     = excluded.deleted_at;

-- name: UpsertTeam :exec
INSERT INTO teams (id, owner_id, slug, name, updated_at)
VALUES (@id, @owner_id, @slug, @name, @observed_at)
ON CONFLICT (id) DO UPDATE SET
    owner_id   = excluded.owner_id,
    slug       = excluded.slug,
    name       = excluded.name,
    updated_at = excluded.updated_at;

-- name: DeleteTeam :exec
DELETE FROM teams WHERE id = @id;

-- name: DeleteTeamMembers :exec
DELETE FROM team_members WHERE team_id = @team_id;

-- name: InsertTeamMembers :exec
INSERT INTO team_members (team_id, user_id)
SELECT @team_id, unnest(@user_ids::bigint[])
ON CONFLICT (team_id, user_id) DO NOTHING;

-- name: DeleteTeamMember :exec
DELETE FROM team_members WHERE team_id = @team_id AND user_id = @user_id;

-- Emptying the projections for a rebuild. users is left alone.

-- name: DeleteAllThreads :exec
DELETE FROM threads;

-- name: DeleteAllEntries :exec
DELETE FROM entries;

-- name: DeleteAllLabels :exec
DELETE FROM labels;

-- name: DeleteAllTeams :exec
DELETE FROM teams;

-- name: DeleteAllRepos :exec
DELETE FROM repos;

-- name: DeleteAllOwners :exec
DELETE FROM owners;

-- name: DeleteAllInstallations :exec
DELETE FROM installations;

-- What a repository purge removes that is not a projection.

-- name: DeleteRepoDrafts :exec
DELETE FROM review_drafts WHERE repo_id = @repo_id;

-- name: DeleteRepoViewedFiles :exec
DELETE FROM viewed_files WHERE repo_id = @repo_id;

-- name: DeleteRepoAccess :exec
DELETE FROM user_repo_access WHERE repo_id = @repo_id;

-- name: DeleteRepoSync :exec
DELETE FROM repo_sync WHERE repo_id = @repo_id;

-- name: GetRepoScopeForUpdate :one
SELECT in_scope FROM repos WHERE id = @id FOR UPDATE;
