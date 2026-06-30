-- Reverse 0016: drop the review-lifecycle columns from skills_registry /
-- mcp_servers and the ban/soft-delete columns from users.
--
-- NOTE: the status backfill (enabled=TRUE → published) is irreversible — a row
-- that was pending and then published cannot be demoted back to pending because
-- the original pending state is lost. The down step therefore only drops the
-- columns; it does not (and cannot) restore prior status values. In a fresh
-- rollback scenario (no business rows) this is a no-op data-wise. Per the
-- reversibility convention, the down step assumes no blocking data.

ALTER TABLE skills_registry
    DROP CONSTRAINT IF EXISTS chk_skills_status;
ALTER TABLE skills_registry
    DROP COLUMN IF EXISTS status,
    DROP COLUMN IF EXISTS reviewed_by,
    DROP COLUMN IF EXISTS reviewed_at,
    DROP COLUMN IF EXISTS reject_reason;

ALTER TABLE mcp_servers
    DROP CONSTRAINT IF EXISTS chk_mcp_status;
ALTER TABLE mcp_servers
    DROP COLUMN IF EXISTS status,
    DROP COLUMN IF EXISTS reviewed_by,
    DROP COLUMN IF EXISTS reviewed_at,
    DROP COLUMN IF EXISTS reject_reason,
    DROP COLUMN IF EXISTS created_by;

ALTER TABLE users
    DROP COLUMN IF EXISTS is_banned,
    DROP COLUMN IF EXISTS banned_at,
    DROP COLUMN IF EXISTS banned_reason,
    DROP COLUMN IF EXISTS deleted_at;
