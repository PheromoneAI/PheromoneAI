-- teams CRUD queries (add-team-management).
-- A team is soft-deleted via deleted_at; deleted rows are invisible to all
-- business reads. created_by is audit-only (no FK) so a creator's removal
-- never orphans the team. Roles live in team_members, not on teams.

-- name: CreateTeam :one
-- Insert a team row. The owner team_members row is written in the same
-- transaction by the caller (AddTeamMember) so a partial "team without owner"
-- state can never persist.
INSERT INTO teams (team_id, name, description, avatar, created_by, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, NOW(), NOW())
RETURNING *;

-- name: GetTeamByID :one
-- Return the active (non-soft-deleted) team by id. deleted rows surface as
-- no-rows so callers can map to team_not_found.
SELECT * FROM teams
WHERE team_id = $1 AND deleted_at IS NULL;

-- name: GetTeamByIDOrDeleted :one
-- Like GetTeamByID but returns soft-deleted teams too. Used by the platform
-- admin cross-team view with include_deleted=true.
SELECT * FROM teams
WHERE team_id = $1;

-- name: GetTeamByName :one
-- Resolve the live (non-deleted) team by name. Used by createTeam to
-- distinguish a name clash (409 team_name_taken) from a team_id PK collision
-- (retry), backed by the ix_teams_name partial unique index.
SELECT * FROM teams
WHERE name = $1 AND deleted_at IS NULL;

-- name: ListTeamsByUser :many
-- Teams the user belongs to (active only), with the user's role and live
-- member / agent counts. JOIN team_members filters to membership; the LEFT
-- JOIN counts tolerate teams with zero members/agents.
SELECT
    t.team_id,
    t.name,
    t.description,
    t.avatar,
    t.created_by,
    t.created_at,
    t.updated_at,
    tm.role AS role,
    (SELECT COUNT(*) FROM team_members tm2 WHERE tm2.team_id = t.team_id) AS member_count,
    (SELECT COUNT(*) FROM agents a WHERE a.team_id = t.team_id AND a.deleted_at IS NULL) AS agent_count
FROM teams t
JOIN team_members tm ON tm.team_id = t.team_id
WHERE tm.user_id = $1 AND t.deleted_at IS NULL
ORDER BY t.created_at DESC;

-- name: ListAllTeamsForAdmin :many
-- Every active team in the platform (no membership filter), for the platform
-- admin cross-team view. Pagination via LIMIT/OFFSET. The caller resolves the
-- operator's own role separately when needed.
SELECT
    t.team_id,
    t.name,
    t.description,
    t.avatar,
    t.created_by,
    t.created_at,
    t.updated_at,
    (SELECT COUNT(*) FROM team_members tm WHERE tm.team_id = t.team_id) AS member_count,
    (SELECT COUNT(*) FROM agents a WHERE a.team_id = t.team_id AND a.deleted_at IS NULL) AS agent_count
FROM teams t
WHERE t.deleted_at IS NULL
ORDER BY t.created_at DESC
LIMIT $1 OFFSET $2;

-- name: CountAllTeamsForAdmin :one
-- Total active team count, for the admin list pagination envelope.
SELECT COUNT(*) FROM teams WHERE deleted_at IS NULL;

-- name: ListAllTeamsForAdminWithDeleted :many
-- Admin variant including soft-deleted teams (include_deleted=true). Exposes
-- deleted_at so the admin UI can flag tombstoned teams.
SELECT
    t.team_id,
    t.name,
    t.description,
    t.avatar,
    t.created_by,
    t.created_at,
    t.updated_at,
    t.deleted_at,
    (SELECT COUNT(*) FROM team_members tm WHERE tm.team_id = t.team_id) AS member_count,
    (SELECT COUNT(*) FROM agents a WHERE a.team_id = t.team_id AND a.deleted_at IS NULL) AS agent_count
FROM teams t
ORDER BY t.deleted_at IS NULL DESC, t.created_at DESC
LIMIT $1 OFFSET $2;

-- name: CountAllTeamsForAdminWithDeleted :one
SELECT COUNT(*) FROM teams;

-- name: UpdateTeam :one
-- Patch name/description/avatar for an active team. updated_at bumped to NOW.
UPDATE teams
SET name = $2,
    description = $3,
    avatar = $4,
    updated_at = NOW()
WHERE team_id = $1 AND deleted_at IS NULL
RETURNING *;

-- name: SoftDeleteTeam :exec
-- Tombstone a team. team_members are cleared later by the physical-cleanup
-- cronjob via ON DELETE CASCADE once the row is hard-deleted (30d window).
UPDATE teams
SET deleted_at = NOW(), updated_at = NOW()
WHERE team_id = $1 AND deleted_at IS NULL;

-- name: CountAgentsByTeam :one
-- Active (non-soft-deleted) agent count under a team. Drives the 409
-- team_has_agents guard: a team cannot be deleted while it owns live agents.
SELECT COUNT(*) FROM agents
WHERE team_id = $1 AND deleted_at IS NULL;
