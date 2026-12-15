-- The inbox (DESIGN-0001): one query per view, each over the repositories
-- the caller may see (@allowed, ADR-0004), narrowed by @owner, @repo and
-- @author ('people' or 'bots') when they are not empty, newest activity first, keyset-paged on
-- (updated_at, repo_id, number).
--
-- A view answers with the threads in it and three facts the reason is
-- made from: who, at ('epoch' when not known) and what. InboxThreads
-- then reads what a row shows. InboxCounts repeats each view's predicate;
-- a store test holds every count to the rows its view pages through.

-- name: InboxNeedsReview :many
-- Open, not a draft, not mine, review asked of me or of a team I am in,
-- and no review of mine on the current head.
SELECT t.repo_id, t.number, t.updated_at,
       COALESCE((
           SELECT CASE WHEN bool_or(q.reviewer_kind = 'user' AND q.reviewer_id = @user_id::bigint) THEN ''
                       ELSE min(q.reviewer_name) FILTER (WHERE q.reviewer_kind = 'team' AND EXISTS (
                           SELECT 1 FROM team_members m WHERE m.team_id = q.reviewer_id AND m.user_id = @user_id::bigint)) END
           FROM review_requests q WHERE q.repo_id = t.repo_id AND q.number = t.number), '')::text AS who,
       COALESCE((
           SELECT max(tl.occurred_at) FROM timeline tl
           WHERE tl.repo_id = t.repo_id AND tl.number = t.number AND tl.kind = 'review_requested'
             AND (lower(tl.subject) = lower(@login::text)
               OR tl.subject IN (SELECT tm.slug FROM teams tm JOIN team_members m ON m.team_id = tm.id WHERE m.user_id = @user_id::bigint))), 'epoch')::timestamptz AS at,
       ''::text AS what
FROM threads t
JOIN pulls p USING (repo_id, number)
JOIN repos r ON r.id = t.repo_id
WHERE t.repo_id = ANY (@allowed::bigint[])
  AND t.kind = 'pull'
  AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
  AND (@repo::text = '' OR lower(r.name) = lower(@repo::text))
  AND (@author::text = '' OR (@author::text = 'bots') = (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)))
  AND t.state = 'open'
  AND NOT p.draft
  AND t.author_id IS DISTINCT FROM @user_id::bigint
  AND EXISTS (
      SELECT 1
      FROM review_requests q
      WHERE q.repo_id = t.repo_id
        AND q.number = t.number
        AND ((q.reviewer_kind = 'user' AND q.reviewer_id = @user_id::bigint)
          OR (q.reviewer_kind = 'team' AND EXISTS (
              SELECT 1 FROM team_members m WHERE m.team_id = q.reviewer_id AND m.user_id = @user_id::bigint))))
  AND NOT EXISTS (SELECT 1 FROM entries e WHERE e.kind = 'review' AND e.author_id = @user_id::bigint AND e.repo_id = t.repo_id AND e.number = t.number AND e.deleted_at IS NULL AND e.state IN ('APPROVED', 'CHANGES_REQUESTED', 'COMMENTED') AND e.commit_sha = p.head_sha)
  AND (NOT @paged::boolean
    OR (t.updated_at, t.repo_id, t.number) < (@after_at::timestamptz, @after_repo::bigint, @after_number::integer))
ORDER BY t.updated_at DESC, t.repo_id DESC, t.number DESC
LIMIT @page_size;

-- name: InboxChangedSince :many
-- Open, not mine, my latest review is of an older head, and nobody is
-- asking me again (that is InboxNeedsReview's).
SELECT t.repo_id, t.number, t.updated_at,
       ''::text AS who,
       COALESCE((SELECT max(e.created_at) FROM entries e WHERE e.kind = 'review' AND e.author_id = @user_id::bigint AND e.repo_id = t.repo_id AND e.number = t.number AND e.deleted_at IS NULL AND e.state IN ('APPROVED', 'CHANGES_REQUESTED', 'COMMENTED')), 'epoch')::timestamptz AS at,
       COALESCE((SELECT e.state FROM entries e WHERE e.kind = 'review' AND e.author_id = @user_id::bigint AND e.repo_id = t.repo_id AND e.number = t.number AND e.deleted_at IS NULL AND e.state IN ('APPROVED', 'CHANGES_REQUESTED', 'COMMENTED') ORDER BY e.created_at DESC LIMIT 1), '')::text AS what
FROM threads t
JOIN pulls p USING (repo_id, number)
JOIN repos r ON r.id = t.repo_id
WHERE t.repo_id = ANY (@allowed::bigint[])
  AND t.kind = 'pull'
  AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
  AND (@repo::text = '' OR lower(r.name) = lower(@repo::text))
  AND (@author::text = '' OR (@author::text = 'bots') = (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)))
  AND t.state = 'open'
  AND t.author_id IS DISTINCT FROM @user_id::bigint
  AND (
      SELECT e.commit_sha FROM entries e
      WHERE e.kind = 'review' AND e.author_id = @user_id::bigint AND e.repo_id = t.repo_id AND e.number = t.number AND e.deleted_at IS NULL AND e.state IN ('APPROVED', 'CHANGES_REQUESTED', 'COMMENTED')
      ORDER BY e.created_at DESC LIMIT 1) <> p.head_sha
  AND NOT EXISTS (
      SELECT 1
      FROM review_requests q
      WHERE q.repo_id = t.repo_id
        AND q.number = t.number
        AND ((q.reviewer_kind = 'user' AND q.reviewer_id = @user_id::bigint)
          OR (q.reviewer_kind = 'team' AND EXISTS (
              SELECT 1 FROM team_members m WHERE m.team_id = q.reviewer_id AND m.user_id = @user_id::bigint))))
  AND (NOT @paged::boolean
    OR (t.updated_at, t.repo_id, t.number) < (@after_at::timestamptz, @after_repo::bigint, @after_number::integer))
ORDER BY t.updated_at DESC, t.repo_id DESC, t.number DESC
LIMIT @page_size;

-- name: InboxMineAttention :many
-- Mine and open with changes requested, failing checks or a conflict.
SELECT t.repo_id, t.number, t.updated_at,
       ''::text AS who,
       'epoch'::timestamptz AS at,
       ''::text AS what
FROM threads t
JOIN pulls p USING (repo_id, number)
JOIN repos r ON r.id = t.repo_id
WHERE t.repo_id = ANY (@allowed::bigint[])
  AND t.kind = 'pull'
  AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
  AND (@repo::text = '' OR lower(r.name) = lower(@repo::text))
  AND (@author::text = '' OR (@author::text = 'bots') = (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)))
  AND t.state = 'open'
  AND t.author_id = @user_id::bigint
  AND NOT p.draft
  AND (p.review_decision = 'CHANGES_REQUESTED' OR p.checks_state IN ('FAILURE', 'ERROR') OR p.mergeable = 'CONFLICTING')
  AND (NOT @paged::boolean
    OR (t.updated_at, t.repo_id, t.number) < (@after_at::timestamptz, @after_repo::bigint, @after_number::integer))
ORDER BY t.updated_at DESC, t.repo_id DESC, t.number DESC
LIMIT @page_size;

-- name: InboxMineWaiting :many
-- Mine, open, not a draft, and neither needing me nor ready.
SELECT t.repo_id, t.number, t.updated_at,
       COALESCE((
           SELECT string_agg(CASE q.reviewer_kind WHEN 'team' THEN 'team:' ELSE '' END || q.reviewer_name, ','
                             ORDER BY q.reviewer_kind DESC, q.reviewer_name)
           FROM review_requests q WHERE q.repo_id = t.repo_id AND q.number = t.number), '')::text AS who,
       COALESCE((
           SELECT max(tl.occurred_at) FROM timeline tl
           WHERE tl.repo_id = t.repo_id AND tl.number = t.number AND tl.kind = 'review_requested'), 'epoch')::timestamptz AS at,
       ''::text AS what
FROM threads t
JOIN pulls p USING (repo_id, number)
JOIN repos r ON r.id = t.repo_id
WHERE t.repo_id = ANY (@allowed::bigint[])
  AND t.kind = 'pull'
  AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
  AND (@repo::text = '' OR lower(r.name) = lower(@repo::text))
  AND (@author::text = '' OR (@author::text = 'bots') = (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)))
  AND t.state = 'open'
  AND t.author_id = @user_id::bigint
  AND NOT p.draft
  AND NOT (p.review_decision = 'CHANGES_REQUESTED' OR p.checks_state IN ('FAILURE', 'ERROR') OR p.mergeable = 'CONFLICTING')
  AND NOT (p.review_decision = 'APPROVED' AND p.checks_state IN ('SUCCESS', ''))
  AND (NOT @paged::boolean
    OR (t.updated_at, t.repo_id, t.number) < (@after_at::timestamptz, @after_repo::bigint, @after_number::integer))
ORDER BY t.updated_at DESC, t.repo_id DESC, t.number DESC
LIMIT @page_size;

-- name: InboxMineReady :many
-- Mine, open, approved, and the checks pass or there are none.
SELECT t.repo_id, t.number, t.updated_at,
       ''::text AS who,
       'epoch'::timestamptz AS at,
       ''::text AS what
FROM threads t
JOIN pulls p USING (repo_id, number)
JOIN repos r ON r.id = t.repo_id
WHERE t.repo_id = ANY (@allowed::bigint[])
  AND t.kind = 'pull'
  AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
  AND (@repo::text = '' OR lower(r.name) = lower(@repo::text))
  AND (@author::text = '' OR (@author::text = 'bots') = (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)))
  AND t.state = 'open'
  AND t.author_id = @user_id::bigint
  AND NOT p.draft
  AND NOT (p.review_decision = 'CHANGES_REQUESTED' OR p.checks_state IN ('FAILURE', 'ERROR') OR p.mergeable = 'CONFLICTING')
  AND (p.review_decision = 'APPROVED' AND p.checks_state IN ('SUCCESS', ''))
  AND (NOT @paged::boolean
    OR (t.updated_at, t.repo_id, t.number) < (@after_at::timestamptz, @after_repo::bigint, @after_number::integer))
ORDER BY t.updated_at DESC, t.repo_id DESC, t.number DESC
LIMIT @page_size;

-- name: InboxMineDrafts :many
-- My open drafts.
SELECT t.repo_id, t.number, t.updated_at,
       ''::text AS who,
       'epoch'::timestamptz AS at,
       ''::text AS what
FROM threads t
JOIN pulls p USING (repo_id, number)
JOIN repos r ON r.id = t.repo_id
WHERE t.repo_id = ANY (@allowed::bigint[])
  AND t.kind = 'pull'
  AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
  AND (@repo::text = '' OR lower(r.name) = lower(@repo::text))
  AND (@author::text = '' OR (@author::text = 'bots') = (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)))
  AND t.state = 'open'
  AND t.author_id = @user_id::bigint
  AND p.draft
  AND (NOT @paged::boolean
    OR (t.updated_at, t.repo_id, t.number) < (@after_at::timestamptz, @after_repo::bigint, @after_number::integer))
ORDER BY t.updated_at DESC, t.repo_id DESC, t.number DESC
LIMIT @page_size;

-- name: InboxDone :many
-- What I merged, closed (my own) or approved since @since.
SELECT t.repo_id, t.number, t.updated_at,
       ''::text AS who,
       (CASE WHEN (t.state = 'merged' AND lower(p.merged_by_login) = lower(@login::text) AND p.merged_at > @since::timestamptz) THEN p.merged_at
               WHEN (t.state = 'closed' AND t.author_id = @user_id::bigint AND t.closed_at > @since::timestamptz) THEN t.closed_at
               ELSE COALESCE((SELECT max(e.created_at) FROM entries e WHERE e.kind = 'review' AND e.author_id = @user_id::bigint AND e.repo_id = t.repo_id AND e.number = t.number AND e.deleted_at IS NULL AND e.state = 'APPROVED' AND e.created_at > @since::timestamptz AND (t.state <> 'open' OR e.commit_sha = p.head_sha)), 'epoch') END)::timestamptz AS at,
       (CASE WHEN (t.state = 'merged' AND lower(p.merged_by_login) = lower(@login::text) AND p.merged_at > @since::timestamptz) THEN 'merged'
               WHEN (t.state = 'closed' AND t.author_id = @user_id::bigint AND t.closed_at > @since::timestamptz) THEN 'closed'
               ELSE 'approved' END)::text AS what
FROM threads t
JOIN pulls p USING (repo_id, number)
JOIN repos r ON r.id = t.repo_id
WHERE t.repo_id = ANY (@allowed::bigint[])
  AND t.kind = 'pull'
  AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
  AND (@repo::text = '' OR lower(r.name) = lower(@repo::text))
  AND (@author::text = '' OR (@author::text = 'bots') = (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)))
  AND ((t.state = 'merged' AND lower(p.merged_by_login) = lower(@login::text) AND p.merged_at > @since::timestamptz)
    OR (t.state = 'closed' AND t.author_id = @user_id::bigint AND t.closed_at > @since::timestamptz)
    OR EXISTS (SELECT 1 FROM entries e WHERE e.kind = 'review' AND e.author_id = @user_id::bigint AND e.repo_id = t.repo_id AND e.number = t.number AND e.deleted_at IS NULL AND e.state = 'APPROVED' AND e.created_at > @since::timestamptz AND (t.state <> 'open' OR e.commit_sha = p.head_sha)))
  AND (NOT @paged::boolean
    OR (t.updated_at, t.repo_id, t.number) < (@after_at::timestamptz, @after_repo::bigint, @after_number::integer))
ORDER BY t.updated_at DESC, t.repo_id DESC, t.number DESC
LIMIT @page_size;

-- name: InboxCounts :one
-- How many threads each view holds, in one round trip.
SELECT
    (SELECT count(*)
    FROM threads t
    JOIN pulls p USING (repo_id, number)
    JOIN repos r ON r.id = t.repo_id
    WHERE t.repo_id = ANY (@allowed::bigint[])
      AND t.kind = 'pull'
      AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
      AND (@repo::text = '' OR lower(r.name) = lower(@repo::text))
      AND (@author::text = '' OR (@author::text = 'bots') = (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)))
      AND t.state = 'open'
      AND NOT p.draft
      AND t.author_id IS DISTINCT FROM @user_id::bigint
      AND EXISTS (
          SELECT 1
          FROM review_requests q
          WHERE q.repo_id = t.repo_id
            AND q.number = t.number
            AND ((q.reviewer_kind = 'user' AND q.reviewer_id = @user_id::bigint)
              OR (q.reviewer_kind = 'team' AND EXISTS (
                  SELECT 1 FROM team_members m WHERE m.team_id = q.reviewer_id AND m.user_id = @user_id::bigint))))
      AND NOT EXISTS (SELECT 1 FROM entries e WHERE e.kind = 'review' AND e.author_id = @user_id::bigint AND e.repo_id = t.repo_id AND e.number = t.number AND e.deleted_at IS NULL AND e.state IN ('APPROVED', 'CHANGES_REQUESTED', 'COMMENTED') AND e.commit_sha = p.head_sha)) AS needs_review,
    (SELECT count(*)
    FROM threads t
    JOIN pulls p USING (repo_id, number)
    JOIN repos r ON r.id = t.repo_id
    WHERE t.repo_id = ANY (@allowed::bigint[])
      AND t.kind = 'pull'
      AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
      AND (@repo::text = '' OR lower(r.name) = lower(@repo::text))
      AND (@author::text = '' OR (@author::text = 'bots') = (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)))
      AND t.state = 'open'
      AND t.author_id IS DISTINCT FROM @user_id::bigint
      AND (
          SELECT e.commit_sha FROM entries e
          WHERE e.kind = 'review' AND e.author_id = @user_id::bigint AND e.repo_id = t.repo_id AND e.number = t.number AND e.deleted_at IS NULL AND e.state IN ('APPROVED', 'CHANGES_REQUESTED', 'COMMENTED')
          ORDER BY e.created_at DESC LIMIT 1) <> p.head_sha
      AND NOT EXISTS (
          SELECT 1
          FROM review_requests q
          WHERE q.repo_id = t.repo_id
            AND q.number = t.number
            AND ((q.reviewer_kind = 'user' AND q.reviewer_id = @user_id::bigint)
              OR (q.reviewer_kind = 'team' AND EXISTS (
                  SELECT 1 FROM team_members m WHERE m.team_id = q.reviewer_id AND m.user_id = @user_id::bigint))))) AS changed_since,
    (SELECT count(*)
    FROM threads t
    JOIN pulls p USING (repo_id, number)
    JOIN repos r ON r.id = t.repo_id
    WHERE t.repo_id = ANY (@allowed::bigint[])
      AND t.kind = 'pull'
      AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
      AND (@repo::text = '' OR lower(r.name) = lower(@repo::text))
      AND (@author::text = '' OR (@author::text = 'bots') = (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)))
      AND t.state = 'open'
      AND t.author_id = @user_id::bigint
      AND NOT p.draft
      AND (p.review_decision = 'CHANGES_REQUESTED' OR p.checks_state IN ('FAILURE', 'ERROR') OR p.mergeable = 'CONFLICTING')) AS mine_attention,
    (SELECT count(*)
    FROM threads t
    JOIN pulls p USING (repo_id, number)
    JOIN repos r ON r.id = t.repo_id
    WHERE t.repo_id = ANY (@allowed::bigint[])
      AND t.kind = 'pull'
      AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
      AND (@repo::text = '' OR lower(r.name) = lower(@repo::text))
      AND (@author::text = '' OR (@author::text = 'bots') = (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)))
      AND t.state = 'open'
      AND t.author_id = @user_id::bigint
      AND NOT p.draft
      AND NOT (p.review_decision = 'CHANGES_REQUESTED' OR p.checks_state IN ('FAILURE', 'ERROR') OR p.mergeable = 'CONFLICTING')
      AND NOT (p.review_decision = 'APPROVED' AND p.checks_state IN ('SUCCESS', ''))) AS mine_waiting,
    (SELECT count(*)
    FROM threads t
    JOIN pulls p USING (repo_id, number)
    JOIN repos r ON r.id = t.repo_id
    WHERE t.repo_id = ANY (@allowed::bigint[])
      AND t.kind = 'pull'
      AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
      AND (@repo::text = '' OR lower(r.name) = lower(@repo::text))
      AND (@author::text = '' OR (@author::text = 'bots') = (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)))
      AND t.state = 'open'
      AND t.author_id = @user_id::bigint
      AND NOT p.draft
      AND NOT (p.review_decision = 'CHANGES_REQUESTED' OR p.checks_state IN ('FAILURE', 'ERROR') OR p.mergeable = 'CONFLICTING')
      AND (p.review_decision = 'APPROVED' AND p.checks_state IN ('SUCCESS', ''))) AS mine_ready,
    (SELECT count(*)
    FROM threads t
    JOIN pulls p USING (repo_id, number)
    JOIN repos r ON r.id = t.repo_id
    WHERE t.repo_id = ANY (@allowed::bigint[])
      AND t.kind = 'pull'
      AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
      AND (@repo::text = '' OR lower(r.name) = lower(@repo::text))
      AND (@author::text = '' OR (@author::text = 'bots') = (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)))
      AND t.state = 'open'
      AND t.author_id = @user_id::bigint
      AND p.draft) AS mine_drafts,
    (SELECT count(*)
    FROM threads t
    JOIN pulls p USING (repo_id, number)
    JOIN repos r ON r.id = t.repo_id
    WHERE t.repo_id = ANY (@allowed::bigint[])
      AND t.kind = 'pull'
      AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
      AND (@repo::text = '' OR lower(r.name) = lower(@repo::text))
      AND (@author::text = '' OR (@author::text = 'bots') = (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)))
      AND ((t.state = 'merged' AND lower(p.merged_by_login) = lower(@login::text) AND p.merged_at > @since::timestamptz)
        OR (t.state = 'closed' AND t.author_id = @user_id::bigint AND t.closed_at > @since::timestamptz)
        OR EXISTS (SELECT 1 FROM entries e WHERE e.kind = 'review' AND e.author_id = @user_id::bigint AND e.repo_id = t.repo_id AND e.number = t.number AND e.deleted_at IS NULL AND e.state = 'APPROVED' AND e.created_at > @since::timestamptz AND (t.state <> 'open' OR e.commit_sha = p.head_sha)))) AS done;

-- name: InboxRepositories :many
-- The repositories one view holds threads of, and how many of those a
-- person opened and how many a bot did: what the view can be narrowed
-- to. It repeats each view's predicate, as InboxCounts does, and the same
-- store test holds it to the rows the view pages through.
SELECT r.id AS repo_id, r.owner_login, r.name AS repo_name,
       count(*) FILTER (WHERE NOT (t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot))) AS people,
       count(*) FILTER (WHERE t.author_login LIKE '%[bot]' OR EXISTS (SELECT 1 FROM users u WHERE u.id = t.author_id AND u.is_bot)) AS bots
FROM threads t
JOIN pulls p USING (repo_id, number)
JOIN repos r ON r.id = t.repo_id
WHERE t.repo_id = ANY (@allowed::bigint[])
  AND t.kind = 'pull'
  AND ((@view::text = 'needs-review' AND t.state = 'open'
      AND NOT p.draft
      AND t.author_id IS DISTINCT FROM @user_id::bigint
      AND EXISTS (
          SELECT 1
          FROM review_requests q
          WHERE q.repo_id = t.repo_id
            AND q.number = t.number
            AND ((q.reviewer_kind = 'user' AND q.reviewer_id = @user_id::bigint)
              OR (q.reviewer_kind = 'team' AND EXISTS (
                  SELECT 1 FROM team_members m WHERE m.team_id = q.reviewer_id AND m.user_id = @user_id::bigint))))
      AND NOT EXISTS (SELECT 1 FROM entries e WHERE e.kind = 'review' AND e.author_id = @user_id::bigint AND e.repo_id = t.repo_id AND e.number = t.number AND e.deleted_at IS NULL AND e.state IN ('APPROVED', 'CHANGES_REQUESTED', 'COMMENTED') AND e.commit_sha = p.head_sha))
    OR (@view::text = 'changed-since' AND t.state = 'open'
      AND t.author_id IS DISTINCT FROM @user_id::bigint
      AND (
          SELECT e.commit_sha FROM entries e
          WHERE e.kind = 'review' AND e.author_id = @user_id::bigint AND e.repo_id = t.repo_id AND e.number = t.number AND e.deleted_at IS NULL AND e.state IN ('APPROVED', 'CHANGES_REQUESTED', 'COMMENTED')
          ORDER BY e.created_at DESC LIMIT 1) <> p.head_sha
      AND NOT EXISTS (
          SELECT 1
          FROM review_requests q
          WHERE q.repo_id = t.repo_id
            AND q.number = t.number
            AND ((q.reviewer_kind = 'user' AND q.reviewer_id = @user_id::bigint)
              OR (q.reviewer_kind = 'team' AND EXISTS (
                  SELECT 1 FROM team_members m WHERE m.team_id = q.reviewer_id AND m.user_id = @user_id::bigint)))))
    OR (@view::text = 'mine-attention' AND t.state = 'open'
      AND t.author_id = @user_id::bigint
      AND NOT p.draft
      AND (p.review_decision = 'CHANGES_REQUESTED' OR p.checks_state IN ('FAILURE', 'ERROR') OR p.mergeable = 'CONFLICTING'))
    OR (@view::text = 'mine-waiting' AND t.state = 'open'
      AND t.author_id = @user_id::bigint
      AND NOT p.draft
      AND NOT (p.review_decision = 'CHANGES_REQUESTED' OR p.checks_state IN ('FAILURE', 'ERROR') OR p.mergeable = 'CONFLICTING')
      AND NOT (p.review_decision = 'APPROVED' AND p.checks_state IN ('SUCCESS', '')))
    OR (@view::text = 'mine-ready' AND t.state = 'open'
      AND t.author_id = @user_id::bigint
      AND NOT p.draft
      AND NOT (p.review_decision = 'CHANGES_REQUESTED' OR p.checks_state IN ('FAILURE', 'ERROR') OR p.mergeable = 'CONFLICTING')
      AND (p.review_decision = 'APPROVED' AND p.checks_state IN ('SUCCESS', '')))
    OR (@view::text = 'mine-drafts' AND t.state = 'open'
      AND t.author_id = @user_id::bigint
      AND p.draft)
    OR (@view::text = 'done' AND ((t.state = 'merged' AND lower(p.merged_by_login) = lower(@login::text) AND p.merged_at > @since::timestamptz)
        OR (t.state = 'closed' AND t.author_id = @user_id::bigint AND t.closed_at > @since::timestamptz)
        OR EXISTS (SELECT 1 FROM entries e WHERE e.kind = 'review' AND e.author_id = @user_id::bigint AND e.repo_id = t.repo_id AND e.number = t.number AND e.deleted_at IS NULL AND e.state = 'APPROVED' AND e.created_at > @since::timestamptz AND (t.state <> 'open' OR e.commit_sha = p.head_sha)))))
GROUP BY r.id, r.owner_login, r.name
ORDER BY lower(r.owner_login), lower(r.name), r.id;

-- name: InboxThreads :many
-- What an inbox row shows, for the threads a view answered with.
SELECT t.repo_id, t.number, t.title, t.state, t.author_login, t.updated_at,
       (COALESCE(u.is_bot, false) OR t.author_login LIKE '%[bot]')::boolean AS author_is_bot,
       r.owner_login, r.name AS repo_name,
       p.draft, p.head_sha, p.head_changed_at, p.additions, p.deletions, p.changed_files,
       p.mergeable, p.review_decision, p.checks_state,
       COALESCE((
           SELECT jsonb_agg(jsonb_build_object('name', l.name, 'color', l.color) ORDER BY l.name)
           FROM thread_labels l WHERE l.repo_id = t.repo_id AND l.number = t.number), '[]'::jsonb)::jsonb AS labels
FROM threads t
JOIN pulls p USING (repo_id, number)
JOIN repos r ON r.id = t.repo_id
LEFT JOIN users u ON u.id = t.author_id
WHERE t.repo_id = ANY (@allowed::bigint[])
  -- @keys is a JSON array of [repo_id, number] pairs.
  AND (t.repo_id, t.number) IN (
      SELECT (k.pair ->> 0)::bigint, (k.pair ->> 1)::integer
      FROM jsonb_array_elements(@keys::jsonb) AS k (pair));
