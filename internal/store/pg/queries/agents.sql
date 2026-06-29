-- agents queries for RBAC name→id resolution + team lookup (add-rbac-middleware).
-- agents.name is unique within a team (partial unique index ix_agents_team_name
-- WHERE deleted_at IS NULL), so a name resolves unambiguously when a team is
-- given and may be ambiguous across teams when it is not.

-- name: GetAgentTeamID :one
-- Return the team an agent belongs to. No rows → agent does not exist (or is
-- soft-deleted); the RBAC middleware maps that to 404 agent_not_found.
SELECT team_id
FROM agents
WHERE agent_id = $1 AND deleted_at IS NULL;

-- name: ResolveAgentByNameInTeam :one
-- Resolve a name to an agent_id within one team. Used when the URL carries a
-- team path segment: /api/teams/{tid}/agents/{name}/...
SELECT agent_id
FROM agents
WHERE team_id = $1 AND name = $2 AND deleted_at IS NULL;

-- name: ResolveAgentByName :many
-- Resolve a name with no team context. Returns every (agent_id, team_id) pair
-- matching the name across teams; the caller treats >1 as ambiguous and 0 as
-- not found.
SELECT agent_id, team_id
FROM agents
WHERE name = $1 AND deleted_at IS NULL;

-- name: GetAgentToolGroups :one
-- Read the agent's tool_groups JSONB for LoadCapabilities three-state semantics.
-- After 0009 the column is nullable: NULL -> load all groups, [] -> none,
-- ["web"] -> subset. sqlc returns []byte; nil byte slice == NULL.
SELECT tool_groups FROM agents
WHERE agent_id = $1 AND deleted_at IS NULL;

-- name: UpdateAgentToolGroups :exec
-- Write the agent's tool_groups JSONB (PATCH /tool-groups). Pass NULL to clear
-- to "all groups", '[]' for none, or a JSON array for a subset. updated_at bumped.
UPDATE agents
SET tool_groups = $2, updated_at = NOW()
WHERE agent_id = $1 AND deleted_at IS NULL;

-- ===========================================================================
-- Agent CRUD + lifecycle (add-agent-crud-lifecycle). Below this point the
-- queries serve the admin agent handler. tool_groups/extra_config are JSONB
-- ([]byte at the sqlc layer); the store marshals/unmarshals at the boundary.
-- agents.name is unique within a team WHERE deleted_at IS NULL (0004 partial
-- index ix_agents_team_name), so a duplicate insert raises 23505 → 409
-- agent_name_taken (the handler does NOT pre-SELECT, to avoid a race).
-- ===========================================================================

-- name: CreateAgent :one
-- Insert an agents row. Called inside the create/duplicate/import transaction
-- alongside AddAgentMember. avatar/model_name/tool_groups/extra_config take
-- nullable params (NULL allowed). status defaults to 'draft' at the DB layer;
-- the handler passes it explicitly for duplicate/import clarity.
INSERT INTO agents (
    agent_id, name, description, soul, avatar, model_name, tool_groups,
    thinking_enabled, reasoning_effort, status, team_id, visibility,
    subagent_enabled, max_concurrent_subagents, extra_config, created_by
) VALUES (
    $1, $2, $3, $4, $5, $6, $7,
    $8, $9, $10, $11, $12,
    $13, $14, $15, $16
)
RETURNING *;

-- name: GetAgentByID :one
-- Return an agent by id, WITHOUT filtering deleted_at. The caller decides
-- whether a tombstoned row is a 404 (public list) or usable (admin restore
-- path). RBAC's GetAgentTeamID already filters deleted_at for the live path.
SELECT * FROM agents WHERE agent_id = $1;

-- name: GetAgentByTeamAndName :one
-- Resolve the live (non-deleted) agent by team + name. Used by the admin detail
-- / patch / lifecycle handlers after RBAC resolves the name → id (the middleware
-- re-resolves, so the handler re-resolves too rather than trusting context).
SELECT * FROM agents
WHERE team_id = $1 AND name = $2 AND deleted_at IS NULL;

-- name: ListAgentsByTeam :many
-- Page of live agents for a team, joined with the team name, with optional
-- status + keyword filters. status_filter = '' matches any status; q matches
-- name OR description case-insensitively (LIKE; v0.1 volume makes tsvector
-- overkill). Default ordering is updated_at DESC (spec: 列表过滤与分页).
SELECT a.*, t.name AS team_name
FROM agents a
JOIN teams t ON t.team_id = a.team_id
WHERE a.team_id = @team_id
  AND (@status_filter::text = '' OR a.status = @status_filter)
  AND (@q::text = '' OR LOWER(a.name) LIKE LOWER('%' || @q || '%') OR LOWER(a.description) LIKE LOWER('%' || @q || '%'))
ORDER BY a.updated_at DESC
LIMIT sqlc.arg('limit') OFFSET sqlc.arg('offset');

-- name: CountAgentsByTeamFiltered :one
-- Total live agents matching the same status + keyword filters, for pagination.
SELECT COUNT(*)
FROM agents a
WHERE a.team_id = @team_id
  AND a.deleted_at IS NULL
  AND (@status_filter::text = '' OR a.status = @status_filter)
  AND (@q::text = '' OR LOWER(a.name) LIKE LOWER('%' || @q || '%') OR LOWER(a.description) LIKE LOWER('%' || @q || '%'));

-- name: ListPublicAgents :many
-- Platform catalog: published + public + live agents, optionally filtered to one
-- team. Joined with the team name. Returns only the public-view columns (the
-- store maps to PublicAgentResponse; SOUL/model/extra_config are NOT selected).
SELECT a.agent_id, a.name, a.team_id, t.name AS team_name,
       a.description, a.avatar, a.updated_at
FROM agents a
JOIN teams t ON t.team_id = a.team_id
WHERE a.status = 'published'
  AND a.visibility = 'public'
  AND a.deleted_at IS NULL
  AND (@team_id_filter::text = '' OR a.team_id = @team_id_filter)
ORDER BY a.updated_at DESC
LIMIT sqlc.arg('limit') OFFSET sqlc.arg('offset');

-- name: UpdateAgent :one
-- Full-row patch (handler loads current + substitutes changed fields, like the
-- team/model stores). Mutable business fields only; agent_id/team_id/status/
-- created_by/deleted_at are NOT in the SET list (status moves via
-- UpdateAgentStatus). tool_groups/extra_config are re-marshaled JSONB.
-- avatar/model_name are nullable pointers. updated_at bumped.
UPDATE agents
SET name                    = $2,
    description             = $3,
    soul                    = $4,
    avatar                  = $5,
    model_name              = $6,
    tool_groups             = $7,
    thinking_enabled        = $8,
    reasoning_effort        = $9,
    visibility              = $10,
    subagent_enabled        = $11,
    max_concurrent_subagents = $12,
    extra_config            = $13,
    updated_at              = NOW()
WHERE agent_id = $1 AND deleted_at IS NULL
RETURNING *;

-- name: UpdateAgentStatus :exec
-- Move an agent through the lifecycle (publish/disable/archive/restore). The
-- handler validates the transition via agent.CanTransition before calling.
-- updated_at bumped so list ordering reflects recent activity.
UPDATE agents
SET status = $2, updated_at = NOW()
WHERE agent_id = $1 AND deleted_at IS NULL;

-- name: SoftDeleteAgent :exec
-- Tombstone: deleted_at = NOW(). Frees the (team_id, name) partial-unique slot
-- immediately so a same-named agent can be recreated. 30-day physical purge is
-- a Phase 10 cronjob. Returns no rows.
UPDATE agents
SET deleted_at = NOW(), updated_at = NOW()
WHERE agent_id = $1 AND deleted_at IS NULL;

-- name: GetAgentModelRef :one
-- Export: resolve the agent's model_name (a team_models.id) to its portable
-- (provider, model_name) pair. Returns no rows when the agent has no model.
SELECT tm.provider, tm.model_name
FROM agents a
JOIN team_models tm ON tm.id = a.model_name
WHERE a.agent_id = $1 AND a.deleted_at IS NULL;

-- name: ListAgentSkillRefs :many
-- Export: the (name, version) of skills linked to the agent, joined through
-- agent_skills → skills_registry. Ordered for stable export output.
SELECT s.name, s.version
FROM agent_skills aks
JOIN skills_registry s ON s.skill_id = aks.skill_id
WHERE aks.agent_id = $1
ORDER BY aks.created_at ASC;

-- name: ListAgentMCPRefs :many
-- Export: the names of MCP servers linked to the agent, joined through
-- agent_mcp_servers → mcp_servers. Ordered for stable export output.
SELECT m.name
FROM agent_mcp_servers ams
JOIN mcp_servers m ON m.mcp_server_id = ams.mcp_server_id
WHERE ams.agent_id = $1
ORDER BY ams.created_at ASC;

-- name: CopyAgentSkills :exec
-- Duplicate: clone every skill link from one agent to another inside the
-- duplicate transaction. Preserves load_strategy. INSERT...SELECT avoids a
-- read-then-write round-trip and the associated race. ON CONFLICT guards a
-- re-duplicate of the same source. src/dst params disambiguate the agent_id
-- column (present on both the source and target tables).
INSERT INTO agent_skills (agent_id, skill_id, load_strategy, created_at)
SELECT $2, skill_id, load_strategy, NOW()
FROM agent_skills src
WHERE src.agent_id = $1
ON CONFLICT (agent_id, skill_id) DO NOTHING;

-- name: CopyAgentMcpServers :exec
-- Duplicate: clone every MCP link (with override_config) from one agent to
-- another inside the duplicate transaction. See CopyAgentSkills.
INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, override_config, created_at)
SELECT $2, mcp_server_id, override_config, NOW()
FROM agent_mcp_servers src
WHERE src.agent_id = $1
ON CONFLICT (agent_id, mcp_server_id) DO NOTHING;

-- name: GetTeamModelByProviderAndName :one
-- Import validation: resolve a team's enabled model by the portable
-- (provider, model_name) pair from an export. No rows → 422 model_not_matched.
SELECT * FROM team_models
WHERE team_id = $1 AND provider = $2 AND model_name = $3 AND enabled = TRUE;
