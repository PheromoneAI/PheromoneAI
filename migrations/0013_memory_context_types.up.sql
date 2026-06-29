-- 0012: relax agent_memories.memory_type CHECK to accept the spec's 6 context
-- sub-types (add-memory-system). Migration 0004's CHECK allowed only
-- preference/knowledge/context/behavior/goal/fact/identity, but the
-- memory-system spec stores the 6 narrative context fields as
-- work_context/personal_context/top_of_mind/recent_months/earlier_context/
-- long_term_background (one row each, content_md5='context'). The new CHECK
-- accepts BOTH sets so existing rows (if any) and the spec's context types
-- coexist. fact_category is unchanged (still preference/knowledge/context/
-- behavior/goal for fact rows only).

ALTER TABLE agent_memories DROP CONSTRAINT IF EXISTS chk_am_memory_type;

ALTER TABLE agent_memories ADD CONSTRAINT chk_am_memory_type CHECK (memory_type IN (
    'work_context','personal_context','top_of_mind','recent_months',
    'earlier_context','long_term_background',
    'preference','knowledge','context','behavior','goal',
    'fact','identity'
));
