-- 0002_identity_and_org.down: reverse-dependency DROP.
--
-- Drop children before parents: agent_members -> team_members -> teams ->
-- user_mappings -> user_identities -> users. Indexes and CHECK constraints
-- are dropped implicitly with their tables.

DROP TABLE IF EXISTS agent_members;
DROP TABLE IF EXISTS team_members;
DROP TABLE IF EXISTS teams;
DROP TABLE IF EXISTS user_mappings;
DROP TABLE IF EXISTS user_identities;
DROP TABLE IF EXISTS users;
