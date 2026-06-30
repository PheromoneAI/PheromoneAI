-- 0014: enforce global uniqueness of team names among live (non-deleted) teams.
-- Mirrors agents.ix_agents_team_name: a partial unique index so soft-deleted
-- teams free up their name for reuse. createTeam distinguishes a name clash
-- (409 team_name_taken) from a team_id PK collision (retry) via GetTeamByName.

CREATE UNIQUE INDEX ix_teams_name
  ON teams (name)
  WHERE deleted_at IS NULL;
