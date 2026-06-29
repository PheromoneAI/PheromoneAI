-- agent_mcp_servers link-table queries (add-plugin-registry).
-- agent_mcp_servers is the Agent<->MCP many-to-many (CASCADE both sides) with a
-- per-agent override_config JSONB. The capability handler does full-replace
-- (PUT): DELETE all links then INSERT the new set + overrides in one tx.

-- name: DeleteAgentMCPServersByAgent :exec
-- Drop every MCP link for the agent. First half of the PUT full-replace.
DELETE FROM agent_mcp_servers WHERE agent_id = $1;

-- name: CreateAgentMcpServer :exec
-- Insert one agent_mcp_servers link with an optional override_config. Called in
-- a loop within the replace tx. override_config may be NULL (no overrides).
INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, override_config, created_at)
VALUES ($1, $2, $3, NOW())
ON CONFLICT (agent_id, mcp_server_id) DO NOTHING;

-- name: ListMCPServerIDsForAgent :many
-- The mcp_server_ids linked to an agent (echo current set without joining).
SELECT mcp_server_id FROM agent_mcp_servers WHERE agent_id = $1;
