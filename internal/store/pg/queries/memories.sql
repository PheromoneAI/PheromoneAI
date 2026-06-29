-- memories queries (add-memory-system).
-- The agent_memories table (migration 0004) unifies 6 context sub-types (one
-- row per (uid, agent_id, memory_type) with a fixed content_md5='context' token)
-- and N fact rows (content_md5 = md5(content) for UPSERT dedup). The UNIQUE
-- (uid, agent_id, memory_type, content_md5) constraint is the third dedup layer;
-- embedding is VECTOR(1536) (pgvector-go), NULL for context rows. The vector
-- extension was enabled by 0001_init; the <=> cosine operator and
-- to_tsvector/plainto_tsquery full-text search are used by the retriever's
-- hybrid (keyword + vector + RRF) fact search. HNSW index is NOT created here
-- (brute-force beats HNSW below ~10K rows; the monitoring proposal adds it).

-- name: UpsertContext :exec
-- Upsert one context sub-type row for (uid, agent_id). content_md5 is the fixed
-- 'context' token so each sub-type occupies exactly one row; ON CONFLICT
-- rewrites content + source_thread_id. The 6 context types are: work_context,
-- personal_context, top_of_mind, recent_months, earlier_context,
-- long_term_background.
INSERT INTO agent_memories (uid, agent_id, memory_type, fact_category, content, content_md5, confidence, source_thread_id)
VALUES ($1, $2, $3, NULL, $4, 'context', 1.0, $5)
ON CONFLICT (uid, agent_id, memory_type, content_md5)
DO UPDATE SET content = EXCLUDED.content,
              source_thread_id = EXCLUDED.source_thread_id,
              updated_at = NOW();

-- name: UpsertFact :exec
-- Upsert one fact row. content_md5 = md5(content) (caller computes); embedding
-- is the pgvector.Vector for the content. ON CONFLICT keeps the higher
-- confidence (GREATEST) and preserves a non-null embedding if the new one is
-- null (a re-extraction that failed to embed should not wipe the vector).
INSERT INTO agent_memories (uid, agent_id, memory_type, fact_category, content, content_md5, confidence, embedding, source_thread_id)
VALUES ($1, $2, 'fact', $3, $4, $5, $6, $7, $8)
ON CONFLICT (uid, agent_id, memory_type, content_md5)
DO UPDATE SET confidence = GREATEST(EXCLUDED.confidence, agent_memories.confidence),
              embedding = COALESCE(EXCLUDED.embedding, agent_memories.embedding),
              fact_category = COALESCE(EXCLUDED.fact_category, agent_memories.fact_category),
              updated_at = NOW();

-- name: UpdateFactConfidence :execrows
-- Bump an existing fact's confidence (LLM update_existing path: merge into an
-- old fact rather than create a new row). Returns rows affected (0 = id gone).
UPDATE agent_memories
SET confidence = $2, updated_at = NOW()
WHERE id = $1 AND memory_type = 'fact';

-- name: SelectRecentMemoriesByUserAgent :many
-- The extraction Prompt's dedup reference: the most-recently-updated memories
-- for (uid, agent_id), so the LLM can flag update_existing on a near-duplicate
-- rather than emit a new fact. LIMIT 50 per the spec.
SELECT * FROM agent_memories
WHERE uid = $1 AND agent_id = $2
ORDER BY updated_at DESC
LIMIT $3;

-- name: SelectContextByUserAgent :many
-- The retriever's context branch: all non-fact rows for (uid, agent_id),
-- injected verbatim into the system prompt (at most 6 — one per sub-type).
SELECT * FROM agent_memories
WHERE uid = $1 AND agent_id = $2 AND memory_type != 'fact'
ORDER BY updated_at DESC
LIMIT $3;

-- name: SearchFactsKeyword :many
-- The retriever's keyword branch: full-text search over fact content using the
-- 'simple' tsvector (no stemming — preserves CJK/tokenized content). ts_rank
-- orders by relevance; LIMIT 30 feeds the RRF fuser. No GIN index yet (seq-scan
-- acceptable <10K rows per design; the monitoring proposal adds it).
SELECT * FROM agent_memories
WHERE uid = $1 AND agent_id = $2 AND memory_type = 'fact'
  AND to_tsvector('simple', content) @@ plainto_tsquery('simple', $3)
ORDER BY ts_rank(to_tsvector('simple', content), plainto_tsquery('simple', $3)) DESC
LIMIT $4;

-- name: SearchFactsVector :many
-- The retriever's vector branch: pgvector cosine distance (<=>) from the query
-- embedding to each fact embedding. Only rows with a non-null embedding
-- participate. LIMIT 30 feeds the RRF fuser. $3 is the query pgvector.Vector.
SELECT * FROM agent_memories
WHERE uid = $1 AND agent_id = $2 AND memory_type = 'fact' AND embedding IS NOT NULL
ORDER BY embedding <=> $3
LIMIT $4;

-- name: DeleteMemoriesByUserAgent :execrows
-- The management API's DELETE: clear all memories for (uid, agent_id). Returns
-- rows deleted for the audit log.
DELETE FROM agent_memories
WHERE uid = $1 AND agent_id = $2;
