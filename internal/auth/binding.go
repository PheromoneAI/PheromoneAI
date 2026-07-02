package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// adminUserID is the seeded platform-admin user id (migration 0003).
const adminUserID = "u_admin"

// BindResult is the outcome of BindOrCreate, telling the caller whether a new
// user/identity was created so the handler can log/audit it.
type BindResult struct {
	User       User
	CreatedNew bool // a new users row was inserted
	AdminBound bool // the github identity was bound onto the seeded u_admin
}

// Binder resolves a RemoteUser (from a provider) to a platform User, creating
// and/or binding as needed. It owns the admin first-bind guard: only the first
// login matching BootstrapAdminSubject binds onto u_admin; later ones create a
// normal user (design.md "平台 Admin 首次绑定").
type Binder struct {
	store                 UserRepository
	bootstrapAdminSubject string
	idGen                 func() (string, error) // generates the u_xxx suffix; default crypto-based
}

// NewBinder builds a Binder. bootstrapAdminSubject is the deployer's GitHub user
// id (string); empty disables admin auto-bind.
func NewBinder(store UserRepository, bootstrapAdminSubject string) *Binder {
	return &Binder{
		store:                 store,
		bootstrapAdminSubject: bootstrapAdminSubject,
		idGen:                 defaultUserIDSuffix,
	}
}

// WithIDGen overrides the user-id suffix generator (tests use fixed ids).
func (b *Binder) WithIDGen(fn func() (string, error)) *Binder {
	b.idGen = fn
	return b
}

// BindOrCreate runs the login resolution flow. It is idempotent for returning
// users and creates exactly one user + one identity for first-timers. The
// display_name/avatar from the provider are synced on every login.
func (b *Binder) BindOrCreate(ctx context.Context, provider string, u RemoteUser) (BindResult, error) {
	// 1. Returning user: an identity already binds this (provider, subject).
	existing, err := b.store.FindUserByIdentity(ctx, provider, u.Subject)
	switch {
	case err == nil:
		return b.touchReturning(ctx, existing, u)
	case !errors.Is(err, ErrUserNotFound):
		return BindResult{}, fmt.Errorf("find identity: %w", err)
	}

	// 2. First-time login. Admin first-bind: subject matches the configured
	//    admin AND u_admin has no identity yet → bind onto u_admin.
	if b.bootstrapAdminSubject != "" && u.Subject == b.bootstrapAdminSubject {
		adminHas, err := b.store.AdminHasIdentity(ctx)
		if err != nil {
			return BindResult{}, fmt.Errorf("check admin identity: %w", err)
		}
		if !adminHas {
			return b.bindAdmin(ctx, provider, u)
		}
		// u_admin already bound → fall through to normal new-user creation.
	}

	// 3. Normal first-time user: mint a new user_id and bind the identity.
	return b.createNewUser(ctx, provider, u)
}

// touchReturning syncs the profile of an already-known user and stamps login.
func (b *Binder) touchReturning(ctx context.Context, existing User, u RemoteUser) (BindResult, error) {
	if err := b.store.TouchLastLogin(ctx, existing.UserID, displayName(u), u.AvatarURL); err != nil {
		return BindResult{}, fmt.Errorf("touch last login: %w", err)
	}
	res := BindResult{User: existing}
	// re-read so the returned User carries the synced name/avatar
	if refreshed, err := b.store.GetUserByID(ctx, existing.UserID); err == nil {
		res.User = refreshed
	}
	return res, nil
}

// bindAdmin binds the provider identity onto the seeded u_admin (first bind only).
func (b *Binder) bindAdmin(ctx context.Context, provider string, u RemoteUser) (BindResult, error) {
	if err := b.store.CreateIdentity(ctx, adminUserID, provider, u.Subject, displayName(u)); err != nil {
		return BindResult{}, fmt.Errorf("bind admin identity: %w", err)
	}
	if err := b.store.TouchLastLogin(ctx, adminUserID, displayName(u), u.AvatarURL); err != nil {
		return BindResult{}, fmt.Errorf("touch admin last login: %w", err)
	}
	admin, err := b.store.GetUserByID(ctx, adminUserID)
	if err != nil {
		return BindResult{}, fmt.Errorf("reload admin: %w", err)
	}
	return BindResult{User: admin, AdminBound: true}, nil
}

// createNewUser mints a fresh user_id, binds the identity, and stamps login.
func (b *Binder) createNewUser(ctx context.Context, provider string, u RemoteUser) (BindResult, error) {
	suffix, err := b.idGen()
	if err != nil {
		return BindResult{}, fmt.Errorf("generate user id: %w", err)
	}
	userID := "u_" + suffix
	created, err := b.store.CreateUser(ctx, CreateUserParams{
		UserID:      userID,
		DisplayName: displayName(u),
		AvatarURL:   u.AvatarURL,
	})
	if err != nil {
		return BindResult{}, fmt.Errorf("create user: %w", err)
	}
	if err := b.store.CreateIdentity(ctx, userID, provider, u.Subject, displayName(u)); err != nil {
		return BindResult{}, fmt.Errorf("create identity: %w", err)
	}
	if err := b.store.TouchLastLogin(ctx, userID, displayName(u), u.AvatarURL); err != nil {
		return BindResult{}, fmt.Errorf("touch new user last login: %w", err)
	}
	return BindResult{User: created, CreatedNew: true}, nil
}

// displayName picks the best display name from the provider profile: the
// display name, else the login handle, else empty.
func displayName(u RemoteUser) string {
	if u.Name != "" {
		return u.Name
	}
	return u.Login
}

// defaultUserIDSuffix generates an 8-byte URL-safe random suffix for user ids.
// 8 bytes → ~43 bits of entropy, ample for collision-free ids within a company.
func defaultUserIDSuffix() (string, error) {
	return crypto.RandomURLSafe(8)
}
