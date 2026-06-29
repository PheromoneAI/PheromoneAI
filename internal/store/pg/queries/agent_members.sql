-- agent_members queries for RBAC (add-rbac-middleware).
-- role ∈ admin / write / read (CHECK constrained in 0002_identity_and_org).
-- agent_id FK to agents(agent_id) is added by add-schema-agents via ALTER.

-- name: GetAgentMemberRole :one
-- Return the user's role on the agent, or no rows when the user has no
-- agent-level role.
SELECT role
FROM agent_members
WHERE agent_id = $1 AND user_id = $2;

-- name: AddAgentMember :exec
-- Grant an agent-level role. Called inside the create/duplicate/import
-- transaction to make the creator an 'admin' of the new agent (spec: Agent
-- 创建 Handler 事务 / 复制 Handler 关联表). added_at defaults to NOW().
INSERT INTO agent_members (agent_id, user_id, role, added_by, added_at)
VALUES ($1, $2, $3, $4, NOW())
ON CONFLICT (agent_id, user_id) DO NOTHING;
