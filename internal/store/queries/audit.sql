-- What people attempted through lore (ADR-0005). The api role writes a
-- row before it calls GitHub and completes it after; it can change
-- nothing else of a row, and remove none.

-- name: InsertAuditIntent :one
INSERT INTO audit_log (user_id, login, action, surface, repo_id, number, commit_sha, request_id, detail, created_at)
VALUES (@user_id, @login, @action, @surface, sqlc.narg('repo_id'), sqlc.narg('number'), @commit_sha, @request_id, @detail, @now)
RETURNING id;

-- name: CompleteAudit :execrows
UPDATE audit_log
SET outcome = @outcome, github_status = sqlc.narg('github_status'), error = @error,
    detail = detail || @detail::jsonb, completed_at = @now
WHERE id = @id AND outcome = 'intent';

-- name: ListAuditOfUser :many
SELECT id, user_id, login, action, surface, repo_id, number, commit_sha, request_id, detail, outcome,
       github_status, error, created_at, completed_at
FROM audit_log
WHERE user_id = @user_id
ORDER BY id DESC
LIMIT @max_rows;
