-- users + user_identities queries for the OIDC login flow (add-oidc-github-login).
--
-- All queries run against the 0002_identity_and_org schema. user_id is VARCHAR(64)
-- (e.g. u_xxx); user_identities.subject is the provider-scoped id stored as a
-- string (GitHub user id is int64 but stringified for provider uniformity).

-- name: GetUserByID :one
SELECT user_id, display_name, avatar_url, is_platform_admin, username, password_hash, created_at, last_login_at
FROM users
WHERE user_id = $1;

-- name: FindUserByIdentity :one
-- Resolve a user by (provider, subject). Used at login: a returning user has an
-- existing identity row; we re-read the parent user to refresh display_name/
-- avatar and stamp last_login_at.
SELECT u.user_id, u.display_name, u.avatar_url, u.is_platform_admin, u.username, u.password_hash, u.created_at, u.last_login_at
FROM users u
JOIN user_identities i ON i.user_id = u.user_id
WHERE i.provider = $1 AND i.subject = $2;

-- name: GetUserByUsername :one
-- Resolve a user by username for password login (POST /api/auth/login). Returns
-- the password_hash so the handler can bcrypt-verify. Matches the partial unique
-- index ix_users_username; the caller maps no-row to a unified 401 to avoid
-- username enumeration.
SELECT user_id, display_name, avatar_url, is_platform_admin, username, password_hash, created_at, last_login_at
FROM users
WHERE username = $1;

-- name: CreateUser :one
-- Insert a brand-new user (non-admin first login). display_name/avatar come from
-- the GitHub profile; is_platform_admin defaults to FALSE for normal users.
-- username/password_hash stay NULL until set via PATCH /api/auth/me.
INSERT INTO users (user_id, display_name, avatar_url, is_platform_admin)
VALUES ($1, $2, $3, $4)
RETURNING user_id, display_name, avatar_url, is_platform_admin, username, password_hash, created_at, last_login_at;

-- name: CreateIdentity :exec
-- Bind a (provider, subject) onto an existing user_id. The UNIQUE(provider,
-- subject) constraint makes a double-bind fail at the DB layer.
INSERT INTO user_identities (user_id, provider, subject, display_name)
VALUES ($1, $2, $3, $4);

-- name: UpdateLastLogin :exec
-- Stamp last_login_at and sync display_name/avatar_url from the latest GitHub
-- profile on every successful login (see design.md "display_name 同步策略").
UPDATE users
SET last_login_at = NOW(),
    display_name  = $2,
    avatar_url    = $3
WHERE user_id = $1;

-- name: UpdateUserProfile :one
-- Partial patch of username/password_hash/display_name/avatar_url for PATCH
-- /api/auth/me. Each nullable param: NULL (Go nil *string) leaves the column
-- untouched, a non-nil value overwrites it. A username clash trips
-- ix_users_username (23505), which the store maps to a 409 username_taken.
-- password_hash arrives already bcrypt-hashed from the handler.
UPDATE users
SET username      = COALESCE($2, username),
    password_hash = COALESCE($3, password_hash),
    display_name  = COALESCE($4, display_name),
    avatar_url    = COALESCE($5, avatar_url)
WHERE user_id = $1
RETURNING user_id, display_name, avatar_url, is_platform_admin, username, password_hash, created_at, last_login_at;

-- name: CountAdminIdentities :one
-- Count identity rows bound to u_admin. Used by the admin first-bind guard:
-- once u_admin has any identity, a later login matching BootstrapAdminSubject
-- is treated as a normal new user instead of re-binding u_admin.
SELECT count(*) FROM user_identities WHERE user_id = 'u_admin';

-- name: ListIdentitiesByUser :many
-- Return all identities bound to a user (for /api/auth/me).
SELECT id, user_id, provider, subject, display_name, linked_at
FROM user_identities
WHERE user_id = $1
ORDER BY linked_at;
