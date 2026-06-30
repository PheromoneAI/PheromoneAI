-- 0015: add optional username + password_hash columns to users so a single user
-- can also log in via username/password (identity model A — one user, multiple
-- login methods). Both columns are nullable: GitHub OIDC users stay NULL until
-- they set a password via PATCH /api/auth/me. A partial unique index on username
-- (WHERE username IS NOT NULL) mirrors teams.ix_teams_name and keeps multiple
-- NULL usernames from clashing.

ALTER TABLE users
    ADD COLUMN username      VARCHAR(64),
    ADD COLUMN password_hash VARCHAR(128);

CREATE UNIQUE INDEX ix_users_username
    ON users (username)
    WHERE username IS NOT NULL;

COMMENT ON COLUMN users.username      IS 'username/password login handle; NULL means password login not enabled; partial-unique WHERE username IS NOT NULL';
COMMENT ON COLUMN users.password_hash IS 'bcrypt password hash; NULL means no password set';
