-- Queries for the search index: what it is built from, and the outbox
-- rows that keep it current (IMPL-0002 Phase 8).

-- name: ListThreadsWithLabel :many
SELECT number FROM thread_labels WHERE repo_id = @repo_id AND name = @name ORDER BY number;
