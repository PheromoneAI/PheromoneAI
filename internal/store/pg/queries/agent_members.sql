-- agent_members queries for RBAC (add-rbac-middleware).
-- role ∈ admin / write / read (CHECK constrained in 0002_identity_and_org).
-- agent_id FK to agents(agent_id) is added by add-schema-agents via ALTER.

-- name: GetAgentMemberRole :one
-- Return the user's role on the agent, or no rows when the user has no
-- agent-level role.
SELECT role
FROM agent_members
WHERE agent_id = $1 AND user_id = $2;
