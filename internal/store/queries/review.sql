-- What the review screen reads of a pull request. Like every read of
-- thread data, each query filters on the repositories the caller may see
-- (@allowed, ADR-0004).

-- name: GetPullByName :one
SELECT t.repo_id, t.number, t.title, t.body, t.state,
       COALESCE(t.author_id, 0)::bigint AS author_id, t.author_login,
       (COALESCE(u.is_bot, false) OR t.author_login LIKE '%[bot]')::boolean AS author_is_bot,
       t.created_at, t.updated_at,
       r.owner_login, r.name AS repo_name, r.installation_id,
       p.draft, p.merged_at, p.base_ref, p.base_sha, p.head_ref, p.head_sha, p.head_changed_at,
       p.additions, p.deletions, p.changed_files, p.mergeable, p.review_decision, p.checks_state,
       COALESCE((
           SELECT jsonb_agg(jsonb_build_object('name', l.name, 'color', l.color) ORDER BY l.name)
           FROM thread_labels l WHERE l.repo_id = t.repo_id AND l.number = t.number), '[]'::jsonb)::jsonb AS labels
FROM threads t
JOIN pulls p USING (repo_id, number)
JOIN repos r ON r.id = t.repo_id
LEFT JOIN users u ON u.id = t.author_id
WHERE lower(r.owner_login) = lower(@owner::text)
  AND lower(r.name) = lower(@repo::text)
  AND t.number = @number
  AND t.repo_id = ANY (@allowed::bigint[]);

-- name: ListReviewComments :many
SELECT e.id, e.author_login,
       (COALESCE(u.is_bot, false) OR e.author_login LIKE '%[bot]')::boolean AS author_is_bot,
       e.body, e.commit_sha, e.review_id, e.in_reply_to_id,
       e.path, e.side, e.line, e.start_line, e.start_side, e.original_line, e.diff_hunk,
       e.created_at, e.updated_at
FROM entries e
LEFT JOIN users u ON u.id = e.author_id
WHERE e.kind = 'review_comment'
  AND e.repo_id = @repo_id
  AND e.number = @number
  AND e.deleted_at IS NULL
  AND e.repo_id = ANY (@allowed::bigint[])
ORDER BY e.created_at, e.id;

-- name: GetViewerCanPush :one
-- What GitHub said the person may do, as of their last visibility
-- refresh. It decides what the UI offers and nothing else: GitHub
-- decides what they may do (ADR-0005).
SELECT COALESCE((
    SELECT a.can_push FROM user_repo_access a
    WHERE a.user_id = @user_id AND a.repo_id = @repo_id AND a.repo_id = ANY (@allowed::bigint[])), false)::boolean AS can_push;
