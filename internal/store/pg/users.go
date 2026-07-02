package pg

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/auth"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
)

// ErrUserNotFound is returned when a user/identity lookup matches no row. It is
// aliased to auth.ErrUserNotFound so errors.Is crosses the package boundary
// transparently.
var ErrUserNotFound = auth.ErrUserNotFound

// ErrUsernameTaken is returned when an UpdateUserProfile sets a username already
// owned by another user (ix_users_username trips with SQLSTATE 23505). Aliased
// to auth.ErrUsernameTaken.
var ErrUsernameTaken = auth.ErrUsernameTaken

// UserStore wraps the sqlc-generated Queries for the users/user_identities
// tables. It implements auth.UserRepository (interface defined at the consumer,
// per project convention). Each method converts the sqlc pgtype row into the
// auth-layer domain types so callers never touch sqlc types.
type UserStore struct {
	q *gen.Queries
}

// NewUserStore builds a UserStore against the given pool. The pool satisfies
// gen.DBTX (pgxpool.Pool implements Exec/Query/QueryRow).
func NewUserStore(pool *pgxpool.Pool) *UserStore {
	return &UserStore{q: gen.New(pool)}
}

// Compile-time check: *UserStore satisfies auth.UserRepository.
var _ auth.UserRepository = (*UserStore)(nil)

// GetUserByID returns the user with the given id, or auth.ErrUserNotFound.
func (s *UserStore) GetUserByID(ctx context.Context, userID string) (auth.User, error) {
	u, err := s.q.GetUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.User{}, auth.ErrUserNotFound
		}
		return auth.User{}, err
	}
	return toAuthUser(u.UserID, u.DisplayName, u.AvatarUrl, u.IsPlatformAdmin, u.Username, u.PasswordHash, u.IsBanned, u.BannedReason, u.DeletedAt), nil
}

// GetUserByUsername resolves a user by their password-login username for
// POST /api/auth/login. The returned User carries PasswordHash for bcrypt
// verification. An empty username or no match resolves to auth.ErrUserNotFound
// so the handler can answer a unified 401 (avoiding username enumeration).
func (s *UserStore) GetUserByUsername(ctx context.Context, username string) (auth.User, error) {
	if username == "" {
		return auth.User{}, auth.ErrUserNotFound
	}
	u, err := s.q.GetUserByUsername(ctx, &username)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.User{}, auth.ErrUserNotFound
		}
		return auth.User{}, err
	}
	return toAuthUser(u.UserID, u.DisplayName, u.AvatarUrl, u.IsPlatformAdmin, u.Username, u.PasswordHash, u.IsBanned, u.BannedReason, u.DeletedAt), nil
}

// FindUserByIdentity resolves a user by their (provider, subject) binding.
func (s *UserStore) FindUserByIdentity(ctx context.Context, provider, subject string) (auth.User, error) {
	u, err := s.q.FindUserByIdentity(ctx, gen.FindUserByIdentityParams{
		Provider: provider,
		Subject:  subject,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.User{}, auth.ErrUserNotFound
		}
		return auth.User{}, err
	}
	return toAuthUser(u.UserID, u.DisplayName, u.AvatarUrl, u.IsPlatformAdmin, u.Username, u.PasswordHash, u.IsBanned, u.BannedReason, u.DeletedAt), nil
}

// CreateUser inserts a new user and returns the stored row.
func (s *UserStore) CreateUser(ctx context.Context, p auth.CreateUserParams) (auth.User, error) {
	u, err := s.q.CreateUser(ctx, gen.CreateUserParams{
		UserID:          p.UserID,
		DisplayName:     ptrIfSet(p.DisplayName),
		AvatarUrl:       ptrIfSet(p.AvatarURL),
		IsPlatformAdmin: p.IsPlatformAdmin,
	})
	if err != nil {
		return auth.User{}, err
	}
	return toAuthUser(u.UserID, u.DisplayName, u.AvatarUrl, u.IsPlatformAdmin, u.Username, u.PasswordHash, u.IsBanned, u.BannedReason, u.DeletedAt), nil
}

// CreateIdentity binds a (provider, subject) onto userID.
func (s *UserStore) CreateIdentity(ctx context.Context, userID, provider, subject, displayName string) error {
	return s.q.CreateIdentity(ctx, gen.CreateIdentityParams{
		UserID:      userID,
		Provider:    provider,
		Subject:     subject,
		DisplayName: ptrIfSet(displayName),
	})
}

// TouchLastLogin stamps last_login_at and syncs display_name/avatar_url.
func (s *UserStore) TouchLastLogin(ctx context.Context, userID, displayName, avatarURL string) error {
	return s.q.UpdateLastLogin(ctx, gen.UpdateLastLoginParams{
		UserID:      userID,
		DisplayName: ptrIfSet(displayName),
		AvatarUrl:   ptrIfSet(avatarURL),
	})
}

// AdminHasIdentity reports whether the seeded u_admin already has any identity
// binding. Used by the admin first-bind guard.
func (s *UserStore) AdminHasIdentity(ctx context.Context) (bool, error) {
	n, err := s.q.CountAdminIdentities(ctx)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// IsPlatformAdmin reports whether the given user carries the platform-admin
// flag. It satisfies middleware.AdminChecker; unknown users resolve to false
// rather than erroring so the JWT middleware fails closed without 500ing.
func (s *UserStore) IsPlatformAdmin(ctx context.Context, userID string) (bool, error) {
	u, err := s.GetUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, auth.ErrUserNotFound) {
			return false, nil
		}
		return false, err
	}
	return u.IsPlatformAdmin, nil
}

// UpdateUserProfile partially patches the current user's username,
// password_hash, display_name, and/or avatar_url (PATCH /api/auth/me). Each
// *string in p is nil = leave the column untouched, non-nil = overwrite (empty
// string clears username/password_hash/avatar_url). p.PasswordHash is the
// already-bcrypt-hashed value. A username clash trips ix_users_username (23505)
// → auth.ErrUsernameTaken; no matching user_id → pgx.ErrNoRows is surfaced as
// auth.ErrUserNotFound.
func (s *UserStore) UpdateUserProfile(ctx context.Context, p auth.UpdateUserProfileParams) (auth.User, error) {
	u, err := s.q.UpdateUserProfile(ctx, gen.UpdateUserProfileParams{
		UserID:       p.UserID,
		Username:     p.Username,
		PasswordHash: p.PasswordHash,
		DisplayName:  p.DisplayName,
		AvatarUrl:    p.Avatar,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
			return auth.User{}, auth.ErrUsernameTaken
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.User{}, auth.ErrUserNotFound
		}
		return auth.User{}, err
	}
	return toAuthUser(u.UserID, u.DisplayName, u.AvatarUrl, u.IsPlatformAdmin, u.Username, u.PasswordHash, u.IsBanned, u.BannedReason, u.DeletedAt), nil
}

// ListIdentities returns all identities bound to userID.
func (s *UserStore) ListIdentities(ctx context.Context, userID string) ([]auth.Identity, error) {
	rows, err := s.q.ListIdentitiesByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]auth.Identity, 0, len(rows))
	for _, r := range rows {
		out = append(out, auth.Identity{
			Provider:    r.Provider,
			Subject:     r.Subject,
			DisplayName: valOrEmpty(r.DisplayName),
			LinkedAt:    r.LinkedAt.Time,
		})
	}
	return out, nil
}

// toAuthUser maps the nullable columns shared by gen.User, GetUserByUsernameRow,
// and UpdateUserProfileRow into the auth-layer User. Username/PasswordHash
// flatten to "" when NULL (the user has not enabled password login).
// isBanned/bannedReason/deletedAt carry the admin ban / soft-delete state.
func toAuthUser(userID string, displayName, avatarURL *string, isPlatformAdmin bool, username, passwordHash *string, isBanned bool, bannedReason *string, deletedAt pgtype.Timestamptz) auth.User {
	u := auth.User{
		UserID:          userID,
		DisplayName:     valOrEmpty(displayName),
		AvatarURL:       valOrEmpty(avatarURL),
		IsPlatformAdmin: isPlatformAdmin,
		Username:        valOrEmpty(username),
		PasswordHash:    valOrEmpty(passwordHash),
		IsBanned:        isBanned,
		BannedReason:    valOrEmpty(bannedReason),
	}
	if deletedAt.Valid {
		t := deletedAt.Time
		u.DeletedAt = &t
	}
	return u
}

func ptrIfSet(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func valOrEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// --- admin user management (§5) ---
//
// These methods back the /api/admin/users console. They are defined on
// *UserStore (which already implements auth.UserRepository) rather than a new
// type, since they share the same users table + sqlc Queries. The admin
// handler depends on the consumer-side admin.UserStore interface, which
// *UserStore also satisfies.

// ListAllUsers returns every non-soft-deleted user (or every user incl. deleted
// when includeDeleted). Newest first.
func (s *UserStore) ListAllUsers(ctx context.Context, includeDeleted bool) ([]auth.User, error) {
	rows, err := s.q.ListAllUsers(ctx, includeDeleted)
	if err != nil {
		return nil, err
	}
	out := make([]auth.User, 0, len(rows))
	for _, r := range rows {
		out = append(out, toAuthUser(r.UserID, r.DisplayName, r.AvatarUrl, r.IsPlatformAdmin, r.Username, nil, r.IsBanned, r.BannedReason, r.DeletedAt))
	}
	return out, nil
}

// SetUserPlatformAdmin grants/revokes the platform-admin flag. Returns the
// updated user, or auth.ErrUserNotFound when the user_id is missing.
func (s *UserStore) SetUserPlatformAdmin(ctx context.Context, userID string, isAdmin bool) (auth.User, error) {
	u, err := s.q.SetUserPlatformAdmin(ctx, gen.SetUserPlatformAdminParams{
		UserID:          userID,
		IsPlatformAdmin: isAdmin,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.User{}, auth.ErrUserNotFound
		}
		return auth.User{}, err
	}
	return toAuthUser(u.UserID, u.DisplayName, u.AvatarUrl, u.IsPlatformAdmin, u.Username, nil, u.IsBanned, u.BannedReason, u.DeletedAt), nil
}

// BanUser marks the user banned (is_banned=TRUE) with an optional reason.
func (s *UserStore) BanUser(ctx context.Context, userID, reason string) (auth.User, error) {
	var reasonPtr *string
	if reason != "" {
		reasonPtr = &reason
	}
	u, err := s.q.BanUser(ctx, gen.BanUserParams{
		UserID:       userID,
		BannedReason: reasonPtr,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.User{}, auth.ErrUserNotFound
		}
		return auth.User{}, err
	}
	return toAuthUser(u.UserID, u.DisplayName, u.AvatarUrl, u.IsPlatformAdmin, u.Username, nil, u.IsBanned, u.BannedReason, u.DeletedAt), nil
}

// SoftDeleteUser soft-deletes the user (deleted_at=NOW()). References from
// team/skill/mcp/agent are preserved (created_by is audit-only, no FK).
func (s *UserStore) SoftDeleteUser(ctx context.Context, userID string) (auth.User, error) {
	u, err := s.q.SoftDeleteUser(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.User{}, auth.ErrUserNotFound
		}
		return auth.User{}, err
	}
	return toAuthUser(u.UserID, u.DisplayName, u.AvatarUrl, u.IsPlatformAdmin, u.Username, nil, u.IsBanned, u.BannedReason, u.DeletedAt), nil
}

// UserStatus returns the user's access status (admin flag + banned + deleted)
// for the JWT middleware. Satisfies middleware.UserStatusChecker. Unknown users
// resolve to (false, false, true, nil) — fail closed (deleted=true denies) so a
// stale JWT for a removed user is rejected rather than 500ing.
func (s *UserStore) UserStatus(ctx context.Context, userID string) (isAdmin, isBanned, deleted bool, err error) {
	u, err := s.GetUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, auth.ErrUserNotFound) {
			return false, false, true, nil
		}
		return false, false, true, err
	}
	return u.IsPlatformAdmin, u.IsBanned, u.DeletedAt != nil, nil
}
