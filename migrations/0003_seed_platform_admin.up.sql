-- 0003_seed_platform_admin: seed the platform admin account.
--
-- Inserts a single users row (user_id='u_admin', is_platform_admin=TRUE) with
-- NO user_identities binding. After first deploy the admin signs in via GitHub
-- OIDC; the add-oidc-github-login flow detects the configured admin subject and
-- binds that GitHub identity onto u_admin. From then on the admin reuses this
-- pre-seeded account. See design §"平台管理员预置策略".

INSERT INTO users (user_id, display_name, is_platform_admin)
VALUES ('u_admin', 'Platform Admin', TRUE)
ON CONFLICT (user_id) DO NOTHING;
