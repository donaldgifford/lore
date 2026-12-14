-- What a person keeps while reviewing: a draft review and the files they
-- have marked viewed, per head commit. The api role writes these. None
-- of it is thread data: the caller resolves the pull request through a
-- read that filters on what the person may see before using its key.

-- name: GetReviewDraft :one
SELECT body, comments, updated_at
FROM review_drafts
WHERE user_id = @user_id AND repo_id = @repo_id AND number = @number AND head_sha = @head_sha;

-- name: UpsertReviewDraft :exec
INSERT INTO review_drafts (user_id, repo_id, number, head_sha, body, comments, updated_at)
VALUES (@user_id, @repo_id, @number, @head_sha, @body, @comments, @now)
ON CONFLICT (user_id, repo_id, number, head_sha)
DO UPDATE SET body = EXCLUDED.body, comments = EXCLUDED.comments, updated_at = EXCLUDED.updated_at;

-- name: DeleteReviewDraft :exec
DELETE FROM review_drafts
WHERE user_id = @user_id AND repo_id = @repo_id AND number = @number AND head_sha = @head_sha;

-- name: ListViewedFiles :many
SELECT path
FROM viewed_files
WHERE user_id = @user_id AND repo_id = @repo_id AND number = @number AND head_sha = @head_sha
ORDER BY path;

-- name: InsertViewedFile :exec
INSERT INTO viewed_files (user_id, repo_id, number, head_sha, path, viewed_at)
VALUES (@user_id, @repo_id, @number, @head_sha, @path, @now)
ON CONFLICT DO NOTHING;

-- name: DeleteViewedFile :exec
DELETE FROM viewed_files
WHERE user_id = @user_id AND repo_id = @repo_id AND number = @number AND head_sha = @head_sha AND path = @path;
