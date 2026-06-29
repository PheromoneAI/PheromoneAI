-- Revert 0011: drop the async-MCP-callback dedup indexes.
--
-- Dropping these indexes only degrades callback dedup performance and removes
-- the cross-replica uniqueness guarantee; no business data is lost. The
-- callback handler's FindRunByToolCallID query still works (seq scan within a
-- thread), and the rare concurrent-duplicate-insert race reverts to "two inject
-- runs, both processed" (benign — eino Resume of the external_event is
-- idempotent-ish).

DROP INDEX IF EXISTS uq_runs_thread_tool_call;
DROP INDEX IF EXISTS ix_runs_metadata_tool_call;
