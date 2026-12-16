-- What the thread page reads: any issue or pull request, and its
-- conversation. Like every read of thread data, each query filters on the
-- repositories the caller may see (@allowed, ADR-0004).

-- name: GetThreadByName :one
SELECT t.repo_id, t.number, t.kind, t.title, t.body, t.state, t.state_reason,
       t.author_login,
       (COALESCE(u.is_bot, false) OR t.author_login LIKE '%[bot]')::boolean AS author_is_bot,
       t.comments_count, t.created_at, t.updated_at, t.closed_at,
       r.owner_login, r.name AS repo_name,
       p.draft, p.merged_at,
       COALESCE((
           SELECT jsonb_agg(jsonb_build_object('name', l.name, 'color', l.color) ORDER BY l.name)
           FROM thread_labels l WHERE l.repo_id = t.repo_id AND l.number = t.number), '[]'::jsonb)::jsonb AS labels,
       COALESCE((
           SELECT jsonb_agg(jsonb_build_object(
               'login', a.login,
               'bot', COALESCE(au.is_bot, false) OR a.login LIKE '%[bot]') ORDER BY lower(a.login))
           FROM assignees a LEFT JOIN users au ON au.id = a.user_id
           WHERE a.repo_id = t.repo_id AND a.number = t.number), '[]'::jsonb)::jsonb AS assignees
FROM threads t
JOIN repos r ON r.id = t.repo_id
LEFT JOIN pulls p USING (repo_id, number)
LEFT JOIN users u ON u.id = t.author_id
WHERE lower(r.owner_login) = lower(@owner::text)
  AND lower(r.name) = lower(@repo::text)
  AND t.number = @number
  AND t.repo_id = ANY (@allowed::bigint[]);

-- name: ListConversationEntries :many
SELECT e.kind, e.id, e.author_login,
       (COALESCE(u.is_bot, false) OR e.author_login LIKE '%[bot]')::boolean AS author_is_bot,
       e.body, e.state, e.commit_sha, e.review_id, e.in_reply_to_id,
       e.path, e.side, e.line, e.start_line, e.start_side, e.original_line, e.diff_hunk,
       e.created_at, e.updated_at
FROM entries e
LEFT JOIN users u ON u.id = e.author_id
WHERE e.repo_id = @repo_id
  AND e.number = @number
  AND e.deleted_at IS NULL
  AND e.state <> 'PENDING'
  AND e.repo_id = ANY (@allowed::bigint[])
ORDER BY e.created_at, e.kind, e.id;

-- name: ListThreadTimeline :many
SELECT event_id, seq, kind, actor_login, subject, occurred_at
FROM timeline
WHERE repo_id = @repo_id
  AND number = @number
  AND repo_id = ANY (@allowed::bigint[])
ORDER BY occurred_at, event_id, seq;
