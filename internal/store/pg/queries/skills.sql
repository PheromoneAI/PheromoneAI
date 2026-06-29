-- skills_registry CRUD queries (add-plugin-registry).
-- SKILL.md content lives in the object store (skills_registry.storage_url is the
-- s3:// handle); this table holds metadata only. storage_size/storage_sha256
-- are computed by the skill validator at upload. skill_source is 'builtin'
-- (platform admin) or 'organization' (team admin, created_by tracked); 'custom'
-- is CHECK-allowed but unused in v0.1.

-- name: CreateSkill :one
-- Insert a skills_registry row. storage_url/size/sha256 come from the
-- ObjectStore Put + validator. skill_source decided by the handler from
-- is_platform_admin. created_by is NULL for builtin (platform-owned).
INSERT INTO skills_registry (
    skill_id, name, description, version, skill_source,
    storage_url, storage_size, storage_sha256,
    license, compatibility, allowed_tools, enabled, created_by,
    created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $8,
    $9, $10, $11, $12, $13,
    NOW(), NOW()
)
RETURNING *;

-- name: GetSkillByID :one
SELECT * FROM skills_registry WHERE skill_id = $1;

-- name: GetSkillByName :one
-- Used for name-collision detection at upload (skills_registry.name is UNIQUE).
SELECT * FROM skills_registry WHERE name = $1;

-- name: ListSkills :many
-- Enabled skills by default. include_disabled=TRUE (platform admin) adds the
-- disabled rows. Newest first.
SELECT * FROM skills_registry
WHERE enabled = TRUE OR $1::bool
ORDER BY created_at DESC;

-- name: UpdateSkill :one
-- Full-row patch (handler loads current + substitutes changed fields). Mutable:
-- description, version, storage_url/size/sha256 (re-upload), license,
-- compatibility, allowed_tools, enabled. name/skill_source/created_by are
-- immutable here (rename = delete + create). updated_at bumped.
UPDATE skills_registry
SET description     = $2,
    version         = $3,
    storage_url     = $4,
    storage_size    = $5,
    storage_sha256  = $6,
    license         = $7,
    compatibility   = $8,
    allowed_tools   = $9,
    enabled         = $10,
    updated_at      = NOW()
WHERE skill_id = $1
RETURNING *;

-- name: DeleteSkill :exec
-- Physical delete. Caller guards with CountAgentSkills; agent_skills CASCADE
-- would otherwise silently drop links — the force path deletes them explicitly
-- (with audit) and the non-force path 409s first.
DELETE FROM skills_registry WHERE skill_id = $1;

-- name: CountAgentSkills :one
-- Active agents linking this skill via agent_skills. Drives the 409
-- resource_in_use guard. Soft-deleted agents do not count.
SELECT COUNT(*) FROM agent_skills s
JOIN agents a ON a.agent_id = s.agent_id
WHERE s.skill_id = $1 AND a.deleted_at IS NULL;

-- name: ListAgentsUsingSkill :many
-- Up to 20 active agents using the skill, for the 409 resource_in_use body.
SELECT a.agent_id, a.name FROM agent_skills s
JOIN agents a ON a.agent_id = s.agent_id
WHERE s.skill_id = $1 AND a.deleted_at IS NULL
ORDER BY a.created_at DESC
LIMIT 20;

-- name: DeleteAgentSkills :exec
-- Force-delete path: drop every agent_skills link to this skill (platform admin
-- ?force=true). Runs in the same tx as DeleteSkill + ObjectStore.Delete.
DELETE FROM agent_skills WHERE skill_id = $1;

-- name: ListEnabledSkillsForAgent :many
-- Worker capability load: enabled skills linked to the agent, joined for
-- metadata (storage_url etc.). The loader fetches SKILL.md content from the
-- object store in parallel using storage_url.
SELECT s.* FROM agent_skills a
JOIN skills_registry s ON s.skill_id = a.skill_id
WHERE a.agent_id = $1 AND s.enabled = TRUE
ORDER BY a.created_at ASC;

-- name: GetEnabledSkillByName :one
-- Import validation: resolve a skill by name (enabled) to its id, so an import
-- can link the new agent to the target team's skill. No rows → 422
-- skill_not_found. skills_registry.name is UNIQUE.
SELECT skill_id, name, version FROM skills_registry
WHERE name = $1 AND enabled = TRUE;
