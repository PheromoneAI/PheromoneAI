-- team_members queries (add-rbac-middleware added the role/owner lookups;
-- add-team-management adds the CRUD needed by the Team member handler).
-- role ∈ owner / admin / member (CHECK constrained in 0002_identity_and_org).
-- PK (team_id, user_id); ON DELETE CASCADE from teams.

-- name: GetTeamMemberRole :one
-- Return the user's role in the team, or no rows when the user is not a member.
SELECT role
FROM team_members
WHERE team_id = $1 AND user_id = $2;

-- name: IsTeamOwner :one
-- True when the user is the team owner. Used for the agent-RBAC short-circuit
-- (owners bypass agent-level roles) and for the last-owner protection.
SELECT EXISTS (
    SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2 AND role = 'owner'
);

-- name: ListTeamMembers :many
-- All members of a team with their public profile (login name + avatar) via a
-- JOIN on users. display_name falls back to NULL when unset; the handler
-- substitutes login-derived text.
SELECT
    tm.user_id,
    tm.role,
    tm.joined_at,
    u.display_name,
    u.avatar_url
FROM team_members tm
JOIN users u ON u.user_id = tm.user_id
WHERE tm.team_id = $1
ORDER BY
    CASE tm.role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 ELSE 2 END,
    tm.joined_at;

-- name: GetTeamMember :one
-- A single (team, user) membership row, or no rows. Drives the last-owner and
-- cannot-remove-owner guards before a role change or removal.
SELECT * FROM team_members
WHERE team_id = $1 AND user_id = $2;

-- name: AddTeamMember :exec
-- Insert a membership row. joined_at defaults to NOW() in the schema. The
-- caller checks target user existence and existing-membership first.
INSERT INTO team_members (team_id, user_id, role, joined_at)
VALUES ($1, $2, $3, NOW());

-- name: UpsertTeamMemberOwner :exec
-- Ensure a user is an owner of the team: UPDATE if already a member, INSERT
-- otherwise. Used by the platform admin "appoint owner" endpoint so a single
-- statement handles both the "promote existing member" and "add new owner"
-- cases inside the admin transaction.
INSERT INTO team_members (team_id, user_id, role, joined_at)
VALUES ($1, $2, 'owner', NOW())
ON CONFLICT (team_id, user_id) DO UPDATE SET role = 'owner';

-- name: UpdateTeamMemberRole :exec
-- Change a member's role. The last-owner guard is checked by the caller before
-- invoking this so a demotion of the sole owner never reaches the DB.
UPDATE team_members
SET role = $3
WHERE team_id = $1 AND user_id = $2;

-- name: RemoveTeamMember :exec
-- Delete a membership row. The last-owner guard is checked by the caller first.
DELETE FROM team_members
WHERE team_id = $1 AND user_id = $2;

-- name: CountTeamOwners :one
-- Number of owners on a team. Drives the last-owner protection: a role change
-- or removal that would leave zero owners is rejected with 409 last_owner.
SELECT COUNT(*) FROM team_members
WHERE team_id = $1 AND role = 'owner';

-- name: CountTeamsByUser :one
-- Number of teams a user belongs to (active teams only). Drives the onboarding
-- endpoint: has_team = count > 0.
SELECT COUNT(*)
FROM team_members tm
JOIN teams t ON t.team_id = tm.team_id
WHERE tm.user_id = $1 AND t.deleted_at IS NULL;
