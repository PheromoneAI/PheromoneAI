-- 0017_dev_admin_user: remove development admin credentials.
--
-- Removes the development username and password from the platform admin user.

UPDATE users
SET username = NULL,
    password_hash = NULL
WHERE user_id = 'u_admin';
