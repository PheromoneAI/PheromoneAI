-- 0011_runs_callback_index: async-MCP-callback dedup indexes.
--
-- The async-callback change (add-async-mcp-callback) dedups callbacks by
-- (thread_id, metadata_json.tool_call_id): the gateway's FindRunByToolCallID
-- query looks up whether an inflight or already-succeeded inject run exists for
-- the same tool_call. migration 0005 only added a COMMENT listing tool_call_id
-- as a metadata convention key — it did not index it. This migration adds the
-- two indexes that query depends on.
--
-- ix_runs_metadata_tool_call (GIN): accelerates the
-- `metadata_json->>'tool_call_id' = $1` predicate. A GIN on the JSONB value is
-- the natural index for `->` / `?` lookups; the dedup query filters a single
-- thread's runs (a thread holds < 1000 rows), so this is belt-and-suspenders
-- but cheap.
--
-- uq_runs_thread_tool_call (partial UNIQUE expression index): the dedup SELECT
-- + INSERT is not atomic across two gateway replicas receiving the same
-- callback concurrently — both could pass the SELECT and both INSERT. This
-- unique index makes the second INSERT fail with 23505 (unique_violation),
-- which the store maps to callback_already_inflight (409). It is PARTIAL
-- (WHERE metadata_json ? 'tool_call_id') so ordinary runs without a
-- tool_call_id are unaffected. The expression index on
-- (thread_id, (metadata_json->>'tool_call_id')) is the dedup key.

CREATE INDEX IF NOT EXISTS ix_runs_metadata_tool_call
    ON runs USING gin ((metadata_json->'tool_call_id'));

CREATE UNIQUE INDEX IF NOT EXISTS uq_runs_thread_tool_call
    ON runs (thread_id, (metadata_json->>'tool_call_id'))
    WHERE metadata_json ? 'tool_call_id';
