-- Queries for the search index: what it is built from, and the outbox
-- rows that keep it current (IMPL-0002 Phase 8).

-- name: ListThreadsWithLabel :many
SELECT number FROM thread_labels WHERE repo_id = @repo_id AND name = @name ORDER BY number;

-- name: IndexThreads :many
SELECT t.repo_id, t.number, t.kind, t.title, t.body, t.state, t.author_login,
       coalesce(u.is_bot OR u.type = 'Bot', false)::bool AS author_is_bot,
       t.created_at, t.updated_at, t.closed_at,
       coalesce(p.draft, false)::bool AS draft,
       coalesce(p.review_decision, '')::text AS review_decision,
       coalesce(p.checks_state, '')::text AS checks_state,
       coalesce((SELECT array_agg(l.name ORDER BY l.name) FROM thread_labels l
                 WHERE l.repo_id = t.repo_id AND l.number = t.number), '{}')::text[] AS labels,
       coalesce((SELECT array_agg(a.login ORDER BY a.login) FROM assignees a
                 WHERE a.repo_id = t.repo_id AND a.number = t.number), '{}')::text[] AS assignees,
       coalesce((SELECT array_agg(f.path ORDER BY f.path) FROM pull_files f
                 WHERE f.repo_id = t.repo_id AND f.number = t.number), '{}')::text[] AS paths
FROM threads t
LEFT JOIN pulls p ON p.repo_id = t.repo_id AND p.number = t.number
LEFT JOIN users u ON u.id = t.author_id
WHERE (t.repo_id, t.number) IN (SELECT unnest(@repo_ids::bigint[]), unnest(@numbers::int[]))
ORDER BY t.repo_id, t.number;

-- name: IndexEntries :many
-- Every entry of the threads, those that leave no document included, so
-- that a deleted one's document goes too.
SELECT e.kind, e.id, e.repo_id, e.number, e.author_login, e.body, e.created_at,
       (e.deleted_at IS NOT NULL OR e.state = 'PENDING' OR e.body = '')::bool AS gone
FROM entries e
WHERE (e.repo_id, e.number) IN (SELECT unnest(@repo_ids::bigint[]), unnest(@numbers::int[]))
ORDER BY e.repo_id, e.number, e.kind, e.id;

-- name: ClaimIndexOutbox :many
UPDATE outbox o
SET claimed_at = now(),
    attempts   = o.attempts + 1,
    not_before = now() + make_interval(secs => @hold_seconds::int)
WHERE o.id IN (
    SELECT p.id
    FROM outbox p
    WHERE p.done_at IS NULL
      AND p.kind = 'index'
      AND (p.not_before IS NULL OR p.not_before <= now())
    ORDER BY p.id
    LIMIT @batch
    FOR UPDATE SKIP LOCKED
)
RETURNING o.id, o.payload, o.created_at;

-- name: IndexOutboxWaiting :one
SELECT EXISTS (
    SELECT 1 FROM outbox
    WHERE kind = 'index' AND done_at IS NULL AND (not_before IS NULL OR not_before <= now())
)::bool;

-- name: OutboxDepthByKind :many
SELECT kind, count(*)::bigint AS depth FROM outbox WHERE done_at IS NULL GROUP BY kind ORDER BY kind;

-- name: ListThreadKeysAfter :many
SELECT repo_id, number FROM threads
WHERE (repo_id, number) > (@repo_id::bigint, @number::int)
ORDER BY repo_id, number
LIMIT @page_size;

-- name: GetLiveSearchIndex :one
SELECT suffix, version, state, since_event, started_at, built_at, retired_at
FROM search_index WHERE state = 'live';

-- name: GetSearchIndex :one
SELECT suffix, version, state, since_event, started_at, built_at, retired_at
FROM search_index WHERE suffix = @suffix;

-- name: InsertSearchIndex :exec
INSERT INTO search_index (suffix, version, state, since_event, started_at)
SELECT @suffix, @version, 'building', coalesce(max(id), 0), now() FROM events
ON CONFLICT (suffix) DO NOTHING;

-- name: RetireLiveSearchIndex :exec
UPDATE search_index SET state = 'retired', retired_at = now()
WHERE state = 'live' AND suffix <> @suffix;

-- name: MakeSearchIndexLive :exec
UPDATE search_index SET state = 'live', built_at = coalesce(built_at, now()) WHERE suffix = @suffix;

-- name: QueueIndexSince :execrows
-- Every thread with an event recorded after since_event, and every thread
-- of a repository whose labels changed, for a pair that goes live.
INSERT INTO outbox (kind, dedupe_key, payload)
SELECT 'index', x.repo_id::text || '/' || x.number::text,
       jsonb_build_object('repo_id', x.repo_id, 'number', x.number)
FROM (
    SELECT DISTINCT e.repo_id, e.thread_number AS number FROM events e
    WHERE e.id > @since_event AND e.repo_id IS NOT NULL AND e.thread_number > 0
    UNION
    SELECT t.repo_id, t.number FROM threads t
    WHERE t.repo_id IN (
        SELECT e.repo_id FROM events e
        WHERE e.id > @since_event AND e.kind IN ('label.upserted', 'label.deleted')
    )
) x
ON CONFLICT (kind, dedupe_key) WHERE claimed_at IS NULL DO NOTHING;

-- name: QueuePurgesSince :execrows
INSERT INTO outbox (kind, dedupe_key, payload)
SELECT DISTINCT 'index', e.repo_id::text, jsonb_build_object('repo_id', e.repo_id)
FROM events e
WHERE e.id > @since_event AND e.kind = 'repo.purged' AND e.repo_id IS NOT NULL
ON CONFLICT (kind, dedupe_key) WHERE claimed_at IS NULL DO NOTHING;

-- name: ListRetiredSearchIndexes :many
SELECT suffix FROM search_index WHERE state = 'retired' AND retired_at < @before ORDER BY suffix;

-- name: ListAbandonedSearchIndexes :many
-- Builds that never went live and are older than the live pair.
SELECT b.suffix FROM search_index b, search_index l
WHERE b.state = 'building' AND l.state = 'live' AND b.started_at < l.started_at AND l.built_at < @before
ORDER BY b.suffix;

-- name: DeleteSearchIndex :exec
DELETE FROM search_index WHERE suffix = @suffix;

-- name: IndexRowSince :one
-- Whether a thread's index work is waiting, or was queued at or after
-- since: a difference a check finds is expected then, and a bug if not.
SELECT EXISTS (
    SELECT 1 FROM outbox
    WHERE kind = 'index' AND dedupe_key = @dedupe_key AND (done_at IS NULL OR created_at >= @since)
)::bool;
