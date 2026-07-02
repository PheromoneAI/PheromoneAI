-- 0001_init: enable the extensions pheromoneai depends on.
--
-- vector:    pgvector, for agent_memories.embedding (1536-dim cosine search).
-- uuid-ossp: uuid_generate_v4(), used by surrogate keys in later migrations.
--
-- This migration is intentionally extension-only. Business tables land in
-- 0002+ (one migration per schema proposal) so each is independently reviewable
-- and reversible.

CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS "uuid-ossp";
