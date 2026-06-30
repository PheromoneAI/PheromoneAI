-- 0015 down: drop the username/password_hash columns added by 0015. Reversible —
-- GitHub OIDC login is unaffected; users who had set a password lose password
-- login (they must re-set it after a re-apply).

DROP INDEX IF EXISTS ix_users_username;

ALTER TABLE users
    DROP COLUMN IF EXISTS password_hash,
    DROP COLUMN IF EXISTS username;
