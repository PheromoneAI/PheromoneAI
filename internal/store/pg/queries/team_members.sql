-- team_members queries for RBAC (add-rbac-middleware).
-- role ∈ owner / admin / member (CHECK constrained in 0002_identity_and_org).

-- name: GetTeamMemberRole :one
-- Return the user's role in the team, or no rows when the user is not a member.
SELECT role
FROM team_members
WHERE team_id = $1 AND user_id = $2;

-- name: IsTeamOwner :one
-- True when the user is the team owner. Used for the agent-RBAC short-circuit
-- (owners bypass agent-level roles).
SELECT EXISTS (
    SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2 AND role = 'owner'
);
