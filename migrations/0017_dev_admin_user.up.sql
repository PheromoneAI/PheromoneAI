-- 0017_dev_admin_user: seed development admin user for testing.
--
-- Creates a development admin user with username 'admin' and password 'admin123'.
-- This is for local development only and should be removed in production.

UPDATE users
SET username = 'admin',
    password_hash = '$2a$10$a7y3RzssAMe9zVk2dpUvBOmu3KJmjkhjXFp1CxUcgpUgqG/FG7Za2'
WHERE user_id = 'u_admin';
