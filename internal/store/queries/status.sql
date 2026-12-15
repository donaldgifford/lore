-- name: LatestDelivery :many
-- When the newest webhook delivery arrived: none, or one row.
SELECT received_at FROM deliveries ORDER BY received_at DESC LIMIT 1;

-- name: OldestWaiting :many
-- When the oldest work of these kinds still waiting was asked for: none,
-- or one row.
SELECT created_at FROM outbox
WHERE done_at IS NULL AND kind = ANY (@kinds::text[])
ORDER BY created_at LIMIT 1;

-- name: InstallationRepairs :many
-- Each installation lore holds, with how far repair has got.
SELECT i.id, i.app, i.account_login, s.repaired_through, s.last_repair_at,
       COALESCE(s.last_repair_error, '')::text AS last_repair_error
FROM installations i
LEFT JOIN installation_sync s ON s.installation_id = i.id
WHERE i.removed_at IS NULL AND i.suspended_at IS NULL
ORDER BY i.account_login, i.id;

-- name: BackfillRepos :many
-- Each repository in scope, with where its backfill is.
SELECT r.id, r.installation_id, r.owner_login, r.name,
       COALESCE(s.backfill_state, 'pending')::text AS backfill_state,
       s.backfill_started_at, s.backfill_done_at
FROM repos r
LEFT JOIN repo_sync s ON s.repo_id = r.id
WHERE r.in_scope AND r.removed_at IS NULL
ORDER BY lower(r.owner_login), lower(r.name);
