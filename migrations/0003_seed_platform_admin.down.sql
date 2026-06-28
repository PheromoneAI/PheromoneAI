-- 0003_seed_platform_admin.down: remove the seeded platform admin row.

DELETE FROM users WHERE user_id = 'u_admin';
