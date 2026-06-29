-- Reverse 0012: restore the original 0004 CHECK. NOTE: rows with the spec's 6
-- context types (work_context etc.) would violate the original CHECK, so this
-- down-step only succeeds when no such rows exist. The agent_memories table is
-- populated exclusively by add-memory-system; in a fresh rollback scenario the
-- table is empty and this succeeds. (Per the reversibility convention, the down
-- step assumes no blocking data.)

ALTER TABLE agent_memories DROP CONSTRAINT IF EXISTS chk_am_memory_type;

ALTER TABLE agent_memories ADD CONSTRAINT chk_am_memory_type CHECK (memory_type IN (
    'preference','knowledge','context','behavior','goal','fact','identity'
));
