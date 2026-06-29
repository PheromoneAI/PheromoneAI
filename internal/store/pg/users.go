package pg

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agentmesh/agentmesh/internal/auth"
	"github.com/agentmesh/agentmesh/internal/store/pg/gen"
)

// ErrUserNotFound is returned when a user/identity lookup matches no row. It is
// aliased to auth.ErrUserNotFound so errors.Is crosses the package boundary
// transparently.
var ErrUserNotFound = auth.ErrUserNotFound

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
	return toAuthUser(u), nil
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
	return toAuthUser(u), nil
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
	return toAuthUser(u), nil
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

func toAuthUser(u gen.User) auth.User {
	return auth.User{
		UserID:          u.UserID,
		DisplayName:     valOrEmpty(u.DisplayName),
		AvatarURL:       valOrEmpty(u.AvatarUrl),
		IsPlatformAdmin: u.IsPlatformAdmin,
	}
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
