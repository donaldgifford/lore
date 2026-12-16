-- name: SearchThreads :many
-- What a search hit on a thread shows: an inbox row's fields, for a pull
-- request or an issue, for the threads the index answered with and that
-- are in the set. One the set does not hold is not read.
SELECT t.repo_id, t.number, t.kind, t.title, t.state, t.author_login, t.created_at, t.updated_at,
       (COALESCE(u.is_bot, false) OR t.author_login LIKE '%[bot]')::boolean AS author_is_bot,
       r.owner_login, r.name AS repo_name,
       COALESCE(p.draft, false)::boolean AS draft, COALESCE(p.head_sha, '')::text AS head_sha,
       p.head_changed_at, COALESCE(p.additions, 0)::integer AS additions,
       COALESCE(p.deletions, 0)::integer AS deletions, COALESCE(p.changed_files, 0)::integer AS changed_files,
       COALESCE(p.mergeable, '')::text AS mergeable, COALESCE(p.review_decision, '')::text AS review_decision,
       COALESCE(p.checks_state, '')::text AS checks_state,
       COALESCE((
           SELECT jsonb_agg(jsonb_build_object('name', l.name, 'color', l.color) ORDER BY l.name)
           FROM thread_labels l WHERE l.repo_id = t.repo_id AND l.number = t.number), '[]'::jsonb)::jsonb AS labels
FROM threads t
JOIN repos r ON r.id = t.repo_id
LEFT JOIN pulls p USING (repo_id, number)
LEFT JOIN users u ON u.id = t.author_id
WHERE t.repo_id = ANY (@allowed::bigint[])
  -- @keys is a JSON array of [repo_id, number] pairs.
  AND (t.repo_id, t.number) IN (
      SELECT (k.pair ->> 0)::bigint, (k.pair ->> 1)::integer
      FROM jsonb_array_elements(@keys::jsonb) AS k (pair));

-- name: SearchEntries :many
-- What a search hit on an entry shows, for the entries the index
-- answered with that are in the set and not deleted.
SELECT e.kind, e.id, e.repo_id, e.number, e.author_login, e.created_at, e.updated_at,
       (COALESCE(u.is_bot, false) OR e.author_login LIKE '%[bot]')::boolean AS author_is_bot,
       t.title, t.state, t.kind AS thread_kind, r.owner_login, r.name AS repo_name
FROM entries e
JOIN threads t USING (repo_id, number)
JOIN repos r ON r.id = e.repo_id
LEFT JOIN users u ON u.id = e.author_id
WHERE e.repo_id = ANY (@allowed::bigint[])
  AND e.deleted_at IS NULL
  -- @keys is a JSON array of [kind, id] pairs.
  AND (e.kind, e.id) IN (
      SELECT k.pair ->> 0, (k.pair ->> 1)::bigint
      FROM jsonb_array_elements(@keys::jsonb) AS k (pair));

-- name: LookupThreads :many
-- The threads numbered @number in the set's repositories, narrowed to an
-- owner and a name when they are given: what acme/api#418, #418 or a
-- GitHub URL names. Names match as GitHub's do, without regard to case.
SELECT t.repo_id, t.number
FROM threads t
JOIN repos r ON r.id = t.repo_id
WHERE t.repo_id = ANY (@allowed::bigint[])
  AND t.number = @number
  AND (@owner::text = '' OR lower(r.owner_login) = lower(@owner::text))
  AND (@name::text = '' OR lower(r.name) = lower(@name::text))
ORDER BY t.updated_at DESC, t.repo_id
LIMIT 10;

-- name: RepoNames :many
-- The owner and name of each repository of the set.
SELECT id, owner_login, name FROM repos WHERE id = ANY (@allowed::bigint[]) ORDER BY owner_login, name;
