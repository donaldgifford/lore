-- Reads. Every query that returns thread data takes the repositories the
-- caller may see (@allowed) and filters by it (ADR-0004).

-- name: VisibleRepoIDs :many
SELECT r.id
FROM repos r
WHERE r.in_scope
  AND r.removed_at IS NULL
  AND (
      NOT r.private
      OR EXISTS (
          -- A private repository needs a row GitHub's listing put there,
          -- from a listing that is neither marked stale nor too old. A
          -- caller that forgot to refresh sees public repositories only.
          SELECT 1
          FROM user_repo_access a
          JOIN user_access ua ON ua.user_id = a.user_id
          WHERE a.user_id = @user_id
            AND a.repo_id = r.id
            AND a.can_pull
            AND NOT ua.stale
            AND ua.refreshed_at > @fresh_after
      )
  )
ORDER BY r.id;

-- name: GetThread :one
SELECT sqlc.embed(t), sqlc.embed(p)
FROM threads t
JOIN pulls p USING (repo_id, number)
WHERE t.repo_id = @repo_id
  AND t.number = @number
  AND t.repo_id = ANY (@allowed::bigint[]);

-- name: ListThreads :many
SELECT sqlc.embed(t), sqlc.embed(p)
FROM threads t
JOIN pulls p USING (repo_id, number)
WHERE t.repo_id = ANY (@allowed::bigint[])
ORDER BY t.updated_at DESC, t.repo_id, t.number
LIMIT @page_size;

-- name: ListEntries :many
SELECT * FROM entries
WHERE repo_id = @repo_id
  AND number = @number
  AND deleted_at IS NULL
  AND repo_id = ANY (@allowed::bigint[])
ORDER BY created_at, id;
