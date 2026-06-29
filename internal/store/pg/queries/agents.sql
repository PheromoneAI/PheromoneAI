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
