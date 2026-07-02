// Package auth implements pheromoneai's B-side authentication: GitHub OIDC
// login, user binding/creation, JWT minting, and the JWT verification middleware.
// It is the sole OIDC consumer (admin binary only, per ARCHITECTURE §3).
package auth

import (
	"context"
	"time"
)

// RemoteUser is the normalized profile returned by an OIDC/OAuth2 provider.
// Provider-specific clients (e.g. GithubProvider) map their raw response into
// this so the Binder stays provider-agnostic.
type RemoteUser struct {
	Subject   string // provider-scoped unique id, stringified (e.g. GitHub user id)
	Login     string // provider handle (e.g. GitHub login)
	Name      string // display name
	Email     string
	AvatarURL string
}

// User is the auth package's view of a platform user. It mirrors store/pg.User
// but is owned by auth so the auth layer never imports store/pg (the concrete
// store implements UserRepository).
//
// Username and PasswordHash are the optional local credentials for password
// login (identity model A: one user, multiple login methods). Both are empty
// when the user has not set a password — GitHub OIDC users stay empty until
// they set one via PATCH /api/auth/me. PasswordHash is the bcrypt hash, never
// the plaintext password.
//
// IsBanned/DeletedAt carry the admin ban / soft-delete state. Banned or
// soft-deleted users cannot log in and their existing JWTs are rejected by the
// middleware (403 user_banned).
type User struct {
	UserID          string
	DisplayName     string
	AvatarURL       string
	IsPlatformAdmin bool
	Username        string
	PasswordHash    string
	IsBanned        bool
	BannedReason    string
	DeletedAt       *time.Time
}

// IsBannedOrDeleted reports whether the user is currently denied access (banned
// or soft-deleted). Used by the login + JWT middleware paths.
func (u User) IsBannedOrDeleted() bool {
	return u.IsBanned || u.DeletedAt != nil
}

// Identity is one provider binding owned by a user.
type Identity struct {
	Provider    string
	Subject     string
	DisplayName string
	LinkedAt    time.Time
}

// UserRepository is the persistence interface the Binder and handlers depend
// on. It is defined here (the consumer) and implemented by internal/store/pg,
// per the project's "interface at the consumer" convention — this lets tests
// substitute an in-memory fake without a DB.
type UserRepository interface {
	// FindUserByIdentity resolves a user by (provider, subject). Returns
	// ErrUserNotFound when no identity matches.
	FindUserByIdentity(ctx context.Context, provider, subject string) (User, error)
	// GetUserByID returns the user with the given id.
	GetUserByID(ctx context.Context, userID string) (User, error)
	// GetUserByUsername resolves a user by their password-login username for
	// POST /api/auth/login. The returned User carries PasswordHash so the
	// handler can bcrypt-verify. Returns ErrUserNotFound when no user has that
	// username (the handler maps this to a unified 401 to avoid enumeration).
	GetUserByUsername(ctx context.Context, username string) (User, error)
	// CreateUser inserts a brand-new user and returns the stored row.
	CreateUser(ctx context.Context, p CreateUserParams) (User, error)
	// CreateIdentity binds a (provider, subject) onto userID.
	CreateIdentity(ctx context.Context, userID, provider, subject, displayName string) error
	// TouchLastLogin stamps last_login_at and syncs display_name/avatar_url.
	TouchLastLogin(ctx context.Context, userID, displayName, avatarURL string) error
	// AdminHasIdentity reports whether the seeded u_admin already has any binding.
	AdminHasIdentity(ctx context.Context) (bool, error)
	// ListIdentities returns all identities bound to userID.
	ListIdentities(ctx context.Context, userID string) ([]Identity, error)
	// UpdateUserProfile partially patches the current user's username,
	// password_hash, display_name, and/or avatar_url (PATCH /api/auth/me). Each
	// field is a *string: nil leaves the column untouched, a non-nil value
	// overwrites it (empty string clears it). passwordHash is the already-bcrypt-hashed value.
	// A username clash returns ErrUsernameTaken so the handler can answer 409.
	UpdateUserProfile(ctx context.Context, p UpdateUserProfileParams) (User, error)
}

// CreateUserParams is the input for creating a brand-new user.
type CreateUserParams struct {
	UserID          string
	DisplayName     string
	AvatarURL       string
	IsPlatformAdmin bool
}

// UpdateUserProfileParams is the partial-patch input for PATCH /api/auth/me.
// Each *string field is optional: nil = leave the column as-is, non-nil =
// overwrite (empty string clears username/password_hash/avatar_url).
// PasswordHash carries the bcrypt hash, never plaintext. Avatar accepts an
// empty string (clear), an http(s) URL, or a /api/uploads/ relative path; the
// handler validates it before populating this field.
type UpdateUserProfileParams struct {
	UserID       string
	Username     *string
	PasswordHash *string
	DisplayName  *string
	Avatar       *string
}

// ErrUserNotFound is returned when a user/identity lookup matches no row. The
// concrete store wraps its own ErrUserNotFound so errors.Is works across the
// boundary.
type errUserNotFound struct{}

func (errUserNotFound) Error() string { return "user not found" }

// ErrUserNotFound is the auth-layer sentinel for a missing user.
var ErrUserNotFound = errUserNotFound{}

// ErrUsernameTaken is returned by UpdateUserProfile when the requested username
// already belongs to another user (the partial unique index ix_users_username
// trips with SQLSTATE 23505). The handler maps it to 409 username_taken.
type errUsernameTaken struct{}

func (errUsernameTaken) Error() string { return "username already taken" }

// ErrUsernameTaken is the auth-layer sentinel for a username collision.
var ErrUsernameTaken = errUsernameTaken{}
