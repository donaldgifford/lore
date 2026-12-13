-- What belongs to a signed-in person: their sealed tokens, their
-- sessions, and the repositories GitHub listed for them (ADR-0003,
-- ADR-0004). The api role writes these; ingest and the worker only
-- remove them or mark access stale.

-- name: UpsertSignedInUser :exec
INSERT INTO users (id, login, name, avatar_url, type, is_bot, updated_at)
VALUES (@id, @login, @name, @avatar_url, @type, false, @observed_at)
ON CONFLICT (id) DO UPDATE SET
    login      = excluded.login,
    name       = CASE WHEN excluded.name <> '' THEN excluded.name ELSE users.name END,
    avatar_url = CASE WHEN excluded.avatar_url <> '' THEN excluded.avatar_url ELSE users.avatar_url END,
    type       = excluded.type,
    updated_at = excluded.updated_at
WHERE users.updated_at <= excluded.updated_at;

-- name: GetUserTokens :one
SELECT * FROM user_tokens WHERE user_id = @user_id;

-- name: LockUserTokens :one
SELECT * FROM user_tokens WHERE user_id = @user_id FOR UPDATE;

-- name: HoldUserTokens :one
-- A shared lock: the row cannot be deleted until the caller commits.
SELECT user_id FROM user_tokens WHERE user_id = @user_id FOR SHARE;

-- name: UpsertUserTokens :exec
INSERT INTO user_tokens (user_id, login, app, access_token, refresh_token, access_expires_at, refresh_expires_at)
VALUES (@user_id, @login, @app, @access_token, @refresh_token, @access_expires_at, @refresh_expires_at)
ON CONFLICT (user_id) DO UPDATE SET
    login              = excluded.login,
    app                = excluded.app,
    access_token       = excluded.access_token,
    refresh_token      = excluded.refresh_token,
    access_expires_at  = excluded.access_expires_at,
    refresh_expires_at = excluded.refresh_expires_at,
    updated_at         = now();

-- name: UpdateUserTokens :exec
UPDATE user_tokens SET
    access_token       = @access_token,
    refresh_token      = @refresh_token,
    access_expires_at  = @access_expires_at,
    refresh_expires_at = @refresh_expires_at,
    updated_at         = now()
WHERE user_id = @user_id;

-- name: DeleteUserTokens :many
-- An empty app removes the tokens whichever App they are for.
DELETE FROM user_tokens
WHERE user_id = ANY (@user_ids::bigint[])
  AND (@app::text = '' OR app = @app)
RETURNING user_id;

-- name: ListUserIDsByLogin :many
-- Logins are matched as GitHub matches them, without regard to case.
SELECT id FROM users WHERE lower(login) = lower(@login::text) ORDER BY id;

-- name: DeleteUserSessions :exec
DELETE FROM sessions WHERE user_id = ANY (@user_ids::bigint[]);

-- name: DeleteUserRepoAccess :exec
DELETE FROM user_repo_access WHERE user_id = ANY (@user_ids::bigint[]);

-- name: InsertSession :exec
INSERT INTO sessions (id_hash, user_id, created_at, last_seen_at, expires_at, user_agent)
VALUES (@id_hash, @user_id, @now, @now, @expires_at, @user_agent);

-- name: GetSession :one
SELECT s.user_id, s.expires_at, s.last_seen_at, u.login, u.name, u.avatar_url
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.id_hash = @id_hash AND s.expires_at > @now;

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = @now WHERE id_hash = @id_hash;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id_hash = @id_hash;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at <= @before;

-- name: GetUserAccess :one
SELECT refreshed_at, stale FROM user_access WHERE user_id = @user_id;

-- name: BeginAccessRefresh :exec
-- Until the refresh ends, the person's rows are trusted by nobody, and a
-- mark set from here on is one the refresh did not see.
INSERT INTO user_access (user_id, refreshed_at, stale)
VALUES (@user_id, 'epoch', false)
ON CONFLICT (user_id) DO UPDATE SET refreshed_at = 'epoch', stale = false;

-- name: FinishAccessRefresh :exec
-- stale is left alone: a mark set while GitHub was being read stands.
INSERT INTO user_access (user_id, refreshed_at, stale)
VALUES (@user_id, @refreshed_at, false)
ON CONFLICT (user_id) DO UPDATE SET refreshed_at = excluded.refreshed_at;

-- name: InsertUserRepoAccess :exec
INSERT INTO user_repo_access (user_id, repo_id, can_pull, can_triage, can_push, can_maintain, can_admin)
SELECT
    @user_id,
    unnest(@repo_ids::bigint[]),
    unnest(@can_pull::boolean[]),
    unnest(@can_triage::boolean[]),
    unnest(@can_push::boolean[]),
    unnest(@can_maintain::boolean[]),
    unnest(@can_admin::boolean[])
ON CONFLICT (user_id, repo_id) DO NOTHING;

-- name: MarkAccessStale :exec
UPDATE user_access SET stale = true
WHERE NOT stale AND user_id = ANY (@user_ids::bigint[]);

-- name: MarkRepoHoldersStale :exec
UPDATE user_access SET stale = true
WHERE NOT stale
  AND user_id IN (SELECT a.user_id FROM user_repo_access a WHERE a.repo_id = ANY (@repo_ids::bigint[]));

-- name: MarkAllAccessStale :exec
UPDATE user_access SET stale = true WHERE NOT stale;
