package auth

import (
	"context"
	"sync"
)

// fakeRepo is an in-memory UserRepository for unit-testing the Binder without a
// database. It emulates the UNIQUE(provider, subject) constraint and the
// seeded u_admin row.
type fakeRepo struct {
	mu    sync.Mutex
	users map[string]User
	ident map[identityKey]string // (provider,subject) → userID
	last  map[string]bool        // userID → last_login stamped
}

type identityKey struct {
	provider, subject string
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		users: map[string]User{"u_admin": {UserID: "u_admin", IsPlatformAdmin: true, DisplayName: "Platform Admin"}},
		ident: map[identityKey]string{},
		last:  map[string]bool{},
	}
}

func (r *fakeRepo) FindUserByIdentity(_ context.Context, provider, subject string) (User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	uid, ok := r.ident[identityKey{provider, subject}]
	if !ok {
		return User{}, ErrUserNotFound
	}
	return r.users[uid], nil
}

func (r *fakeRepo) GetUserByID(_ context.Context, userID string) (User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.users[userID]
	if !ok {
		return User{}, ErrUserNotFound
	}
	return u, nil
}

func (r *fakeRepo) CreateUser(_ context.Context, p CreateUserParams) (User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.users[p.UserID]; exists {
		return User{}, errFake("duplicate user_id")
	}
	u := User(p)
	r.users[p.UserID] = u
	return u, nil
}

func (r *fakeRepo) CreateIdentity(_ context.Context, userID, provider, subject, displayName string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.users[userID]; !ok {
		return errFake("unknown user_id")
	}
	key := identityKey{provider, subject}
	if _, dup := r.ident[key]; dup {
		return errFake("duplicate identity")
	}
	r.ident[key] = userID
	r.users[userID] = User{
		UserID:          r.users[userID].UserID,
		DisplayName:     displayName,
		AvatarURL:       r.users[userID].AvatarURL,
		IsPlatformAdmin: r.users[userID].IsPlatformAdmin,
	}
	return nil
}

func (r *fakeRepo) TouchLastLogin(_ context.Context, userID, displayName, avatarURL string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.users[userID]
	if !ok {
		return errFake("unknown user_id")
	}
	u.DisplayName = displayName
	u.AvatarURL = avatarURL
	r.users[userID] = u
	r.last[userID] = true
	return nil
}

func (r *fakeRepo) AdminHasIdentity(_ context.Context) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, uid := range r.ident {
		if uid == adminUserID {
			return true, nil
		}
	}
	return false, nil
}

func (r *fakeRepo) ListIdentities(_ context.Context, userID string) ([]Identity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Identity
	for k, uid := range r.ident {
		if uid == userID {
			out = append(out, Identity{Provider: k.provider, Subject: k.subject})
		}
	}
	return out, nil
}

type errFake string

func (e errFake) Error() string { return string(e) }
