-- mcp_servers CRUD queries (add-plugin-registry).
-- mcp_servers is the global MCP Hub registry. transport_type is CHECK-constrained
-- to stdio/sse/streamable_http. headers/env/args are JSONB; sensitive header
-- fields (Authorization/X-API-Key/X-Auth-Token/Cookie) are AES-256-GCM
-- encrypted by the handler before storage, marked {"_encrypted":true,"value":...}.
-- The worker loader decrypts them at LoadCapabilities time.

-- name: CreateMCPServer :one
-- status + created_by decided by the handler (platform admin → published, no
-- created_by; else pending with created_by = uploader).
INSERT INTO mcp_servers (
    mcp_server_id, name, description, transport_type,
    command, args, env, server_url, headers,
    oauth_config, callback_enabled, callback_param_name,
    tool_search_enabled, enabled, status, created_by,
    created_at, updated_at
) VALUES (
    $1, $2, $3, $4,
    $5, $6, $7, $8, $9,
    $10, $11, $12,
    $13, $14, $15, $16,
    NOW(), NOW()
)
RETURNING *;

-- name: GetMCPServerByID :one
SELECT * FROM mcp_servers WHERE mcp_server_id = $1;

-- name: GetMCPServerByName :one
-- Name-collision detection (mcp_servers.name is UNIQUE).
SELECT * FROM mcp_servers WHERE name = $1;

-- name: ListPublishedMCPServers :many
-- Hub default view: published AND enabled. Sensitive headers are redacted by
-- the handler for non-admin callers. Newest first.
SELECT * FROM mcp_servers
WHERE status = 'published' AND enabled = TRUE
ORDER BY created_at DESC;

-- name: ListMCPServersByOwner :many
-- scope=mine: every status owned by the given user.
SELECT * FROM mcp_servers
WHERE created_by = $1
ORDER BY created_at DESC;

-- name: ListMCPServers :many
-- Admin view: every MCP server regardless of status/enabled (RequirePlatformAdmin).
-- Newest first.
SELECT * FROM mcp_servers
ORDER BY created_at DESC;

-- name: UpdateMCPServer :one
-- Full-row patch. All mutable fields except mcp_server_id. headers/env/args are
-- re-marshaled JSONB (handler re-encrypts sensitive headers on each write).
-- status is immutable here (use ReviewMCPServer). updated_at bumped.
UPDATE mcp_servers
SET description          = $2,
    transport_type       = $3,
    command              = $4,
    args                 = $5,
    env                  = $6,
    server_url           = $7,
    headers              = $8,
    oauth_config         = $9,
    callback_enabled     = $10,
    callback_param_name  = $11,
    tool_search_enabled  = $12,
    enabled              = $13,
    updated_at           = NOW()
WHERE mcp_server_id = $1
RETURNING *;

-- name: ReviewMCPServer :one
-- Admin review: pending→published/rejected, stamp reviewer + time + reason.
UPDATE mcp_servers
SET status        = $2,
    reviewed_by   = $3,
    reviewed_at   = NOW(),
    reject_reason = $4,
    updated_at    = NOW()
WHERE mcp_server_id = $1
RETURNING *;

-- name: SetMCPVisibility :one
-- Admin take-down switch: enabled TRUE/FALSE.
UPDATE mcp_servers
SET enabled    = $2,
    updated_at = NOW()
WHERE mcp_server_id = $1
RETURNING *;

-- name: DeleteMCPServer :exec
DELETE FROM mcp_servers WHERE mcp_server_id = $1;

-- name: CountAgentMCPServers :one
-- Active agents linking this MCP server. Drives the 409 resource_in_use guard.
SELECT COUNT(*) FROM agent_mcp_servers m
JOIN agents a ON a.agent_id = m.agent_id
WHERE m.mcp_server_id = $1 AND a.deleted_at IS NULL;

-- name: ListAgentsUsingMCPServer :many
-- Up to 20 active agents using the MCP server, for the 409 body.
SELECT a.agent_id, a.name FROM agent_mcp_servers m
JOIN agents a ON a.agent_id = m.agent_id
WHERE m.mcp_server_id = $1 AND a.deleted_at IS NULL
ORDER BY a.created_at DESC
LIMIT 20;

-- name: DeleteAgentMCPServers :exec
-- Force-delete path: drop every agent_mcp_servers link (platform admin ?force).
DELETE FROM agent_mcp_servers WHERE mcp_server_id = $1;

-- name: ListEnabledMCPServersForAgent :many
-- Worker capability load: published + enabled MCP servers linked to the agent,
-- with the per-agent override_config. pending/rejected are never loaded. The
-- loader merges override_config into the base env/headers and decrypts
-- sensitive header fields.
SELECT m.*, ams.override_config AS override_config
FROM agent_mcp_servers ams
JOIN mcp_servers m ON m.mcp_server_id = ams.mcp_server_id
WHERE ams.agent_id = $1 AND m.enabled = TRUE AND m.status = 'published'
ORDER BY ams.created_at ASC;

-- name: GetEnabledMCPByName :one
-- Import validation: resolve an MCP server by name (published + enabled) to its
-- id, so an import can link the new agent to it. No rows → 422 mcp_not_found.
-- mcp_servers.name is UNIQUE.
SELECT mcp_server_id, name FROM mcp_servers
WHERE name = $1 AND enabled = TRUE AND status = 'published';
