-- eval_share_links queries (add-eval-system).
-- Login-free eval report sharing. share_token is the PK (URL-safe random,
-- queried only by token). Optional password protection (bcrypt hash). expires_at
-- is mandatory (default 30 days). The public /share/eval/{token} endpoint reads
-- by token WITHOUT JWT; access_count/last_accessed_at are bumped async.

-- name: CreateEvalShareLink :one
-- Insert a share link. require_password=false → password_hash is NULL. The
-- store generates the token + bcrypt hash (when password set) before calling.
INSERT INTO eval_share_links (
    share_token, eval_run_id, created_by, expires_at, require_password, password_hash
) VALUES (
    $1, $2, $3, $4, $5, $6
)
RETURNING *;

-- name: GetEvalShareLink :one
-- Fetch a share link by token (the public endpoint's only lookup path). No rows
-- → share_token_invalid (401). Expiry is checked in Go (IsExpired) so the handler
-- can return 410 share_token_expired with the row's expires_at in the message.
SELECT * FROM eval_share_links WHERE share_token = $1;

-- name: IncrementEvalShareAccess :exec
-- Bump access_count + last_accessed_at. Called async (goroutine) after a
-- successful share response so the bookkeeping never blocks the response.
UPDATE eval_share_links
SET access_count = access_count + 1, last_accessed_at = NOW()
WHERE share_token = $1;

-- name: ListEvalShareLinksByRun :many
-- List share links for a run (admin view of who shared what). Backs an optional
-- management surface; not on the v0.1 critical path but cheap to have.
SELECT * FROM eval_share_links
WHERE eval_run_id = $1
ORDER BY created_at DESC;
