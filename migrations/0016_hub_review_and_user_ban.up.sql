-- 0016: review lifecycle for the Skill/MCP Hub + user ban/soft-delete.
--
-- Adds a `status` column (pending/published/rejected) to skills_registry and
-- mcp_servers to express the review lifecycle, separate from `enabled` (the
-- take-down switch). `enabled` keeps its old meaning ("published but temporarily
-- taken down"); `status` is the review state. Pending/rejected rows are never
-- loaded by the worker (store queries filter status='published').
--
-- Also adds the review audit columns (reviewed_by/reviewed_at/reject_reason) and
-- `created_by` on mcp_servers (0004 did not have it — needed for "scope=mine"
-- and creator-scoped edit/delete). users gets ban/soft-delete columns.
--
-- Backfill: existing enabled=TRUE rows become status='published' (they were
-- already live); existing skill_source='builtin' rows become 'published'
-- (platform-owned skills are implicitly trusted). Everything else (disabled or
-- non-builtin with enabled=FALSE) stays 'pending' — but in v0.1 there are no
-- such rows, so the backfill is exhaustive in practice.

-- ----------------------------------------------------------------------------
-- skills_registry: review lifecycle columns.
-- ----------------------------------------------------------------------------
ALTER TABLE skills_registry
    ADD COLUMN status        VARCHAR(16)  NOT NULL DEFAULT 'pending',
    ADD COLUMN reviewed_by   VARCHAR(64),
    ADD COLUMN reviewed_at   TIMESTAMPTZ,
    ADD COLUMN reject_reason TEXT;

ALTER TABLE skills_registry
    ADD CONSTRAINT chk_skills_status CHECK (status IN ('pending','published','rejected'));

-- Backfill: enabled=TRUE → published; builtin → published (platform-owned).
UPDATE skills_registry SET status = 'published' WHERE enabled = TRUE;
UPDATE skills_registry SET status = 'published' WHERE skill_source = 'builtin';

COMMENT ON COLUMN skills_registry.status        IS 'review lifecycle: pending / published / rejected (CHECK constrained); pending/rejected never loaded by worker';
COMMENT ON COLUMN skills_registry.reviewed_by   IS 'reviewer user_id; NULL until first review';
COMMENT ON COLUMN skills_registry.reviewed_at   IS 'review timestamp; NULL until first review';
COMMENT ON COLUMN skills_registry.reject_reason IS 'rejection reason; NULL unless status=rejected';

-- ----------------------------------------------------------------------------
-- mcp_servers: review lifecycle columns + created_by (0004 omitted it).
-- ----------------------------------------------------------------------------
ALTER TABLE mcp_servers
    ADD COLUMN status        VARCHAR(16)  NOT NULL DEFAULT 'pending',
    ADD COLUMN reviewed_by   VARCHAR(64),
    ADD COLUMN reviewed_at   TIMESTAMPTZ,
    ADD COLUMN reject_reason TEXT,
    ADD COLUMN created_by    VARCHAR(64);

ALTER TABLE mcp_servers
    ADD CONSTRAINT chk_mcp_status CHECK (status IN ('pending','published','rejected'));

-- Backfill: enabled=TRUE → published.
UPDATE mcp_servers SET status = 'published' WHERE enabled = TRUE;

COMMENT ON COLUMN mcp_servers.status        IS 'review lifecycle: pending / published / rejected (CHECK constrained); pending/rejected never loaded by worker';
COMMENT ON COLUMN mcp_servers.reviewed_by   IS 'reviewer user_id; NULL until first review';
COMMENT ON COLUMN mcp_servers.reviewed_at   IS 'review timestamp; NULL until first review';
COMMENT ON COLUMN mcp_servers.reject_reason IS 'rejection reason; NULL unless status=rejected';
COMMENT ON COLUMN mcp_servers.created_by    IS 'creator user_id; audit-only, intentionally no FK (allow dangling after user removal)';

-- ----------------------------------------------------------------------------
-- users: ban + soft-delete columns.
--   is_banned/banned_at/banned_reason: admin ban; JWT middleware rejects banned
--   users with 403 user_banned. deleted_at: soft-delete; banned/deleted users
--   cannot log in. Both are checked together (is_banned=TRUE OR deleted_at IS
--   NOT NULL). References from team/skill/mcp/agent are NOT cascaded —
--   created_by rows are preserved and shown as "deleted user".
-- ----------------------------------------------------------------------------
ALTER TABLE users
    ADD COLUMN is_banned    BOOLEAN     NOT NULL DEFAULT FALSE,
    ADD COLUMN banned_at    TIMESTAMPTZ,
    ADD COLUMN banned_reason TEXT,
    ADD COLUMN deleted_at   TIMESTAMPTZ;

COMMENT ON COLUMN users.is_banned     IS 'admin ban flag; banned users cannot log in and existing JWTs return 403 user_banned';
COMMENT ON COLUMN users.banned_at     IS 'ban timestamp; NULL unless is_banned=TRUE';
COMMENT ON COLUMN users.banned_reason IS 'ban reason; NULL unless is_banned=TRUE';
COMMENT ON COLUMN users.deleted_at    IS 'soft-delete timestamp; null = active; soft-deleted users cannot log in and are hidden from user lists';
