-- Reverse of 0008: drop the deferred agents FK, then the team_models table.

ALTER TABLE agents
    DROP CONSTRAINT IF EXISTS fk_agents_model;

DROP TABLE IF EXISTS team_models;
