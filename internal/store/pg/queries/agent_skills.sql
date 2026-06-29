-- agent_skills link-table queries (add-plugin-registry).
-- agent_skills is the Agent<->Skill many-to-many (CASCADE both sides). The
-- capability handler does full-replace (PUT): DELETE all links for the agent
-- then INSERT the new set inside one transaction.

-- name: DeleteAgentSkillsByAgent :exec
-- Drop every skill link for the agent. First half of the PUT full-replace.
DELETE FROM agent_skills WHERE agent_id = $1;

-- name: CreateAgentSkill :exec
-- Insert one agent_skills link. load_strategy defaults to on_demand (the
-- loader fetches SKILL.md lazily). Called in a loop within the replace tx.
INSERT INTO agent_skills (agent_id, skill_id, load_strategy, created_at)
VALUES ($1, $2, $3, NOW())
ON CONFLICT (agent_id, skill_id) DO NOTHING;

-- name: ListSkillIDsForAgent :many
-- The skill_ids linked to an agent (used by the capability handler to echo the
-- current set without joining skills_registry).
SELECT skill_id FROM agent_skills WHERE agent_id = $1;
