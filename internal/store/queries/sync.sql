-- What the worker reads and keeps while it syncs: the installations and
-- repositories it works through, and where backfill and repair have got
-- to. None of it is thread data shown to a person, so none of it takes a
-- repository set.

-- name: ListInstallations :many
SELECT * FROM installations WHERE removed_at IS NULL ORDER BY id;

-- name: GetInstallation :one
SELECT * FROM installations WHERE id = @id;

-- name: ListInstallationRepos :many
SELECT * FROM repos WHERE installation_id = @installation_id AND removed_at IS NULL ORDER BY id;

-- name: GetRepo :one
SELECT * FROM repos WHERE id = @id;

-- name: ListReposToPurge :many
SELECT id FROM repos
WHERE NOT in_scope
  AND purged_at IS NULL
  AND out_of_scope_at < @before
ORDER BY id;

-- name: ListOpenThreadsByHead :many
SELECT t.number
FROM threads t
JOIN pulls p USING (repo_id, number)
WHERE t.repo_id = @repo_id AND p.head_sha = @head_sha AND t.state = 'open'
ORDER BY t.number;

-- name: GetThreadKind :one
SELECT kind FROM threads WHERE repo_id = @repo_id AND number = @number;

-- name: ListThreadVersions :many
SELECT t.repo_id, t.number, t.updated_at
FROM threads t
JOIN (
    SELECT unnest(@repo_ids::bigint[]) AS repo_id, unnest(@numbers::int[]) AS number
) AS w USING (repo_id, number);

-- name: GetRepoSync :one
SELECT * FROM repo_sync WHERE repo_id = @repo_id;

-- name: UpsertRepoSync :exec
INSERT INTO repo_sync (repo_id, backfill_state, backfill_cursor, backfill_started_at, backfill_done_at, updated_at)
VALUES (
    @repo_id, @backfill_state, @backfill_cursor, now(),
    CASE WHEN @backfill_state::text = 'done' THEN now() END, now()
)
ON CONFLICT (repo_id) DO UPDATE SET
    backfill_state      = excluded.backfill_state,
    backfill_cursor     = excluded.backfill_cursor,
    backfill_started_at = COALESCE(repo_sync.backfill_started_at, excluded.backfill_started_at),
    backfill_done_at    = excluded.backfill_done_at,
    updated_at          = now();

-- name: UpsertIssueSync :exec
INSERT INTO repo_sync (repo_id, issues_state, issues_cursor, issues_started_at, issues_done_at, updated_at)
VALUES (
    @repo_id, @issues_state, @issues_cursor, now(),
    CASE WHEN @issues_state::text = 'done' THEN now() END, now()
)
ON CONFLICT (repo_id) DO UPDATE SET
    issues_state      = excluded.issues_state,
    issues_cursor     = excluded.issues_cursor,
    issues_started_at = COALESCE(repo_sync.issues_started_at, excluded.issues_started_at),
    issues_done_at    = excluded.issues_done_at,
    updated_at        = now();

-- name: GetInstallationSync :one
SELECT * FROM installation_sync WHERE installation_id = @installation_id;

-- name: UpsertInstallationSync :exec
INSERT INTO installation_sync (
    installation_id, repaired_through, last_delivery_id, last_repair_at, last_repair_error, updated_at
) VALUES (
    @installation_id, @repaired_through, @last_delivery_id, now(), @last_repair_error, now()
)
ON CONFLICT (installation_id) DO UPDATE SET
    repaired_through  = COALESCE(excluded.repaired_through, installation_sync.repaired_through),
    last_delivery_id  = GREATEST(excluded.last_delivery_id, installation_sync.last_delivery_id),
    last_repair_at    = excluded.last_repair_at,
    last_repair_error = excluded.last_repair_error,
    updated_at        = now();

-- name: ListUnfinishedBackfills :many
SELECT r.id
FROM repos r
LEFT JOIN repo_sync s ON s.repo_id = r.id
WHERE r.installation_id = @installation_id
  AND r.in_scope
  AND r.removed_at IS NULL
  AND (COALESCE(s.backfill_state, 'pending') <> 'done' OR COALESCE(s.issues_state, 'pending') <> 'done')
ORDER BY r.id;

-- name: SetLastDelivery :exec
INSERT INTO installation_sync (installation_id, last_delivery_id, updated_at)
VALUES (@installation_id, @last_delivery_id, now())
ON CONFLICT (installation_id) DO UPDATE SET
    last_delivery_id = GREATEST(excluded.last_delivery_id, installation_sync.last_delivery_id),
    updated_at       = now();

-- name: ListDeliveryGUIDs :many
SELECT guid FROM deliveries WHERE guid = ANY (@guids::text[]) AND status <> 'failed';

-- name: ListEntryVersions :many
SELECT e.kind, e.id, e.updated_at, e.state, (e.deleted_at IS NOT NULL)::boolean AS deleted
FROM entries e
JOIN (
    SELECT unnest(@kinds::text[]) AS kind, unnest(@ids::bigint[]) AS id
) AS w USING (kind, id);

-- name: ListTeamsByOwner :many
SELECT * FROM teams WHERE owner_id = @owner_id ORDER BY id;

-- name: ListTeamMemberIDs :many
SELECT user_id FROM team_members WHERE team_id = @team_id ORDER BY user_id;
