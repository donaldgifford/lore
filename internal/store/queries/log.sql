-- The log: events, deliveries and the outbox.

-- name: InsertEvent :one
INSERT INTO events (
    key, source, kind, version, subject, installation_id, repo_id,
    thread_number, actor_login, delivery_guid, observed_at, payload
) VALUES (
    @key, @source, @kind, @version, @subject, @installation_id, @repo_id,
    @thread_number, @actor_login, @delivery_guid, @observed_at, @payload
)
ON CONFLICT (key) DO NOTHING
RETURNING id;

-- name: MarkEventStale :exec
UPDATE events SET outcome = 'stale' WHERE id = @id;

-- name: InsertDelivery :execrows
INSERT INTO deliveries (
    guid, event, action, app, installation_id, repo_id, received_at,
    status, error, payload
) VALUES (
    @guid, @event, @action, @app, @installation_id, @repo_id, @received_at,
    @status, @error, @payload
)
ON CONFLICT (guid) DO NOTHING;

-- name: InsertOutbox :exec
INSERT INTO outbox (kind, dedupe_key, payload, traceparent)
VALUES (@kind, @dedupe_key, @payload, sqlc.narg('traceparent'))
ON CONFLICT (kind, dedupe_key) WHERE claimed_at IS NULL DO NOTHING;

-- name: ListEventsAfter :many
SELECT id, key, source, kind, installation_id, actor_login, observed_at, payload
FROM events
WHERE id > @after AND payload IS NOT NULL
ORDER BY id
LIMIT @page_size;

-- name: TrimRepoEvents :execrows
UPDATE events
SET payload = NULL, trimmed_at = now()
WHERE repo_id = @repo_id
  AND id < @before_id
  AND payload IS NOT NULL
  AND kind NOT IN ('repo.upserted', 'repo.removed', 'repo.purged');

-- name: TrimSupersededEvents :execrows
UPDATE events e
SET payload = NULL, trimmed_at = now()
WHERE e.recorded_at < @before
  AND e.payload IS NOT NULL
  AND e.subject <> ''
  AND (
      e.outcome = 'stale'
      OR EXISTS (
          SELECT 1 FROM events l
          WHERE l.subject = e.subject AND l.id > e.id AND l.outcome = 'applied'
      )
  );

-- name: DeleteDeliveriesBefore :execrows
DELETE FROM deliveries WHERE received_at < @before;

-- name: ClaimOutbox :many
UPDATE outbox o
SET claimed_at = now(),
    attempts   = o.attempts + 1,
    not_before = now() + make_interval(secs => @hold_seconds::int)
WHERE o.id IN (
    SELECT p.id
    FROM outbox p
    WHERE p.done_at IS NULL
      AND p.kind <> 'index'
      AND (p.not_before IS NULL OR p.not_before <= now())
    ORDER BY p.id
    LIMIT @batch
    FOR UPDATE SKIP LOCKED
)
RETURNING o.id, o.kind, o.dedupe_key, o.payload, o.attempts, o.created_at, o.traceparent;

-- name: CompleteOutbox :exec
UPDATE outbox SET done_at = now() WHERE id = ANY (@ids::bigint[]);

-- name: FailOutbox :exec
UPDATE outbox
SET last_error = @last_error,
    not_before = now() + make_interval(secs => least(power(2, attempts), 300))
WHERE id = @id;

-- name: OutboxDepth :one
SELECT count(*) FROM outbox WHERE done_at IS NULL;

-- name: DeleteDoneOutbox :execrows
DELETE FROM outbox WHERE done_at < @before;
