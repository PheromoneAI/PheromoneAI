-- Revert 0009: re-impose NOT NULL on agents.tool_groups.
--
-- Any NULL values written under 0009 are normalized to '[]' BEFORE the
-- constraint is re-added, otherwise SET NOT NULL would fail on existing NULLs.
-- After this down migration the column is again NOT NULL DEFAULT '[]' and the
-- three-state semantics are no longer representable (NULL -> [] collapse).

UPDATE agents SET tool_groups = '[]'::jsonb WHERE tool_groups IS NULL;
ALTER TABLE agents ALTER COLUMN tool_groups SET NOT NULL;
