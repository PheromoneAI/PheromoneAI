-- 0014 down: drop the team-name partial unique index.

DROP INDEX IF EXISTS ix_teams_name;
