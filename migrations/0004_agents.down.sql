-- 0004_agents.down: reverse-dependency DROP.
--
-- Drop children before parents. agent_skills / agent_mcp_servers depend on both
-- agents and skills_registry / mcp_servers, so they go first. agent_members' FK
-- is dropped before agents can be dropped (the table itself belongs to 0002).
--
-- Drop order:
--   1. fk_agent_members_agent constraint (agent_members table stays, owned by 0002)
--   2. agent_channels -> agent_quotas -> agent_memories (FK to agents)
--      -> agent_mcp_servers -> agent_skills (M:N, depend on agents + hubs)
--      -> mcp_servers / skills_registry (hubs)
--      -> agent_api_tokens -> agents (root)
-- Indexes and CHECK constraints drop implicitly with their tables.

ALTER TABLE agent_members DROP CONSTRAINT IF EXISTS fk_agent_members_agent;

DROP TABLE IF EXISTS agent_channels;
DROP TABLE IF EXISTS agent_quotas;
DROP TABLE IF EXISTS agent_memories;
DROP TABLE IF EXISTS agent_mcp_servers;
DROP TABLE IF EXISTS agent_skills;
DROP TABLE IF EXISTS mcp_servers;
DROP TABLE IF EXISTS skills_registry;
DROP TABLE IF EXISTS agent_api_tokens;
DROP TABLE IF EXISTS agents;
