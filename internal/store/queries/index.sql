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
