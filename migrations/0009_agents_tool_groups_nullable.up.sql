-- 0009_agents_tool_groups_nullable: allow NULL on agents.tool_groups.
--
-- agents.tool_groups was created NOT NULL DEFAULT '[]' by 0004. The
-- plugin-registry spec (LoadCapabilities) defines THREE states for the column:
--   NULL  -> load ALL registered tool groups
--   []    -> load NONE
--   [...] -> load the named subset
-- A NOT NULL column cannot represent the first state, so this migration drops
-- the NOT NULL constraint. The DEFAULT '[]' is retained: a freshly inserted
-- Agent still gets [] (no groups) unless an explicit NULL is written by the
-- PATCH /tool-groups handler (body {"tool_groups": null}).
--
-- This is a metadata-only change; no data is rewritten. Existing rows keep
-- their '[]' (or explicit array) values.

ALTER TABLE agents ALTER COLUMN tool_groups DROP NOT NULL;
