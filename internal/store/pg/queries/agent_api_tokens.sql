-- agent_api_tokens queries (add-agent-credentials).
-- One row per credential: bearer rows (token_type='bearer') hold token_hash +
-- token_prefix for SHA-256 lookup; aksk rows (token_type='aksk') hold plaintext
-- access_key + AES-256-GCM secret_key_encrypted. Plaintext secrets are never
-- persisted (bearer token body is discarded; the SK is encrypted before write).
-- The agents table has no access_key/secret_key_encrypted columns — AK/SK live
-- here (the design.md "agents.access_key" wording is a known typo).

-- name: InsertAgentToken :one
-- Insert one credential row. token_type selects the layout: 'bearer' fills
-- token_hash/token_prefix (token_name optional); 'aksk' fills access_key +
-- secret_key_encrypted. scopes is JSONB; the caller passes []byte (jsonbBytes).
-- expires_at is NULL for non-expiring tokens.
INSERT INTO agent_api_tokens (
    id, agent_id, token_type, token_name, token_prefix, token_hash,
    scopes, access_key, secret_key_encrypted, expires_at
) VALUES (
    $1, $2, $3, $4, $5, $6,
    $7, $8, $9, $10
)
RETURNING *;

-- name: GetBearerByHash :one
-- Lookup a non-revoked, non-expired bearer token by its SHA-256 hash. Used by
-- the Authenticator on the Bearer path. expires_at IS NULL means never expires.
SELECT * FROM agent_api_tokens
WHERE token_hash = $1
  AND token_type = 'bearer'
  AND revoked_at IS NULL
  AND (expires_at IS NULL OR expires_at > NOW());

-- name: GetAKSKByAccessKey :one
-- Lookup the (single) AK/SK row for an access key. There is at most one aksk
-- row per agent; access_key is unique in practice (64-bit random). Used by the
-- Authenticator on the HMAC path to fetch secret_key_encrypted for decryption.
SELECT * FROM agent_api_tokens
WHERE access_key = $1
  AND token_type = 'aksk'
  AND revoked_at IS NULL;

-- name: GetAgentAKSK :one
-- Return the agent's current AK/SK row (the single non-revoked aksk row).
-- Used by reveal (decrypt SK) and reset (overwrite). Returns no rows when the
-- agent has never been published.
SELECT * FROM agent_api_tokens
WHERE agent_id = $1
  AND token_type = 'aksk'
  AND revoked_at IS NULL;

-- name: HasAgentAKSK :one
-- First-publish check: does the agent already have a non-revoked aksk row?
-- Returns a bool (1/0). publish only mints credentials when this is false.
SELECT EXISTS (
    SELECT 1 FROM agent_api_tokens
    WHERE agent_id = $1
      AND token_type = 'aksk'
      AND revoked_at IS NULL
) AS has;

-- name: ListAgentTokens :many
-- All credentials for an agent (bearer + aksk), for the admin list endpoint.
-- The handler masks token_hash / secret_key_encrypted / access_key before
-- responding; this returns the raw rows. Newest first.
SELECT * FROM agent_api_tokens
WHERE agent_id = $1
ORDER BY created_at DESC;

-- name: GetAgentTokenByID :one
-- Fetch one credential row by id + agent_id (scoped so a caller cannot operate
-- on another agent's token by id guessing). Used by revoke.
SELECT * FROM agent_api_tokens
WHERE id = $1 AND agent_id = $2;

-- name: RevokeAgentToken :exec
-- Soft-delete: set revoked_at = NOW(). The row is retained for audit; the
-- partial-unique token_hash index keeps the SHA-256 from being reused.
UPDATE agent_api_tokens
SET revoked_at = NOW()
WHERE id = $1 AND agent_id = $2 AND revoked_at IS NULL;

-- name: ResetAgentAKSK :exec
-- Overwrite the agent's current AK/SK row with a new access_key + encrypted
-- secret_key (design: 重置时直接 UPDATE 覆盖; AK/SK does not keep history).
-- Old SK is unrecoverable once overwritten. Created_at is preserved.
UPDATE agent_api_tokens
SET access_key          = $3,
    secret_key_encrypted = $4,
    last_used_at         = NULL
WHERE id = $1
  AND agent_id = $2
  AND token_type = 'aksk'
  AND revoked_at IS NULL;

-- name: BatchUpdateTokenLastUsedAt :exec
-- Bulk-bump last_used_at for a set of bearer token ids touched in the last
-- flush window. Called by the async last_used_at goroutine (5s batch). The id
-- list is passed as a text[]; ids not present are no-ops.
UPDATE agent_api_tokens
SET last_used_at = NOW()
WHERE id = ANY($1::text[])
  AND token_type = 'bearer'
  AND revoked_at IS NULL;

-- name: GetAgentStatusByID :one
-- Return the agent's lifecycle status + soft-delete tombstone for the
-- Authenticator's agent_disabled check. Read from agents (the credentials
-- package stays decoupled from the agent store by issuing its own query).
-- deleted_at is returned directly (Valid=true means soft-deleted) because sqlc
-- types a bare boolean expression alias as interface{}.
SELECT status, deleted_at FROM agents
WHERE agent_id = $1;
