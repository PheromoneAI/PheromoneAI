//go:build integration

package pg_test

import (
	"context"
	"errors"
	"testing"

	"github.com/agentmesh/agentmesh/internal/auth"
	"github.com/agentmesh/agentmesh/internal/store/pg"
	"github.com/agentmesh/agentmesh/test/dbtest"
)

// newMigratedClient opens a migrated PG client for user-store tests.
func newMigratedClient(t *testing.T) *pg.Client {
	t.Helper()
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)
	c, err := pg.Open(ctx, configFromConnString(t, h.ConnString))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(c.Close)
	return c
}

// Scenario: FindUserByIdentity 未命中 → ErrUserNotFound。
func TestUserStore_FindByIdentityNotFound(t *testing.T) {
	c := newMigratedClient(t)
	s := pg.NewUserStore(c.Pool)

	if _, err := s.FindUserByIdentity(context.Background(), "github", "99999"); !errors.Is(err, auth.ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound, got: %v", err)
	}
}

// Scenario: CreateUser + CreateIdentity + FindUserByIdentity 命中往返。
func TestUserStore_CreateAndFindByIdentity(t *testing.T) {
	c := newMigratedClient(t)
	s := pg.NewUserStore(c.Pool)
	ctx := context.Background()

	u, err := s.CreateUser(ctx, auth.CreateUserParams{
		UserID:      "u_abc12345",
		DisplayName: "Alice",
		AvatarURL:   "https://avatars.example.com/alice.png",
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if u.UserID != "u_abc12345" || u.DisplayName != "Alice" {
		t.Errorf("unexpected user: %+v", u)
	}

	if err := s.CreateIdentity(ctx, "u_abc12345", "github", "4242", "Alice"); err != nil {
		t.Fatalf("CreateIdentity: %v", err)
	}

	got, err := s.FindUserByIdentity(ctx, "github", "4242")
	if err != nil {
		t.Fatalf("FindUserByIdentity: %v", err)
	}
	if got.UserID != "u_abc12345" {
		t.Errorf("found user_id = %q, want u_abc12345", got.UserID)
	}
}

// Scenario: 预置 u_admin 存在（0003 seed）→ GetUserByID 命中 + is_platform_admin=true。
func TestUserStore_SeededAdminExists(t *testing.T) {
	c := newMigratedClient(t)
	s := pg.NewUserStore(c.Pool)

	u, err := s.GetUserByID(context.Background(), "u_admin")
	if err != nil {
		t.Fatalf("GetUserByID(u_admin): %v", err)
	}
	if !u.IsPlatformAdmin {
		t.Error("seeded u_admin should have is_platform_admin=true")
	}
}

// Scenario: AdminHasIdentity — seed 后无 identity → false；绑定后 → true。
func TestUserStore_AdminHasIdentityGuard(t *testing.T) {
	c := newMigratedClient(t)
	s := pg.NewUserStore(c.Pool)
	ctx := context.Background()

	has, err := s.AdminHasIdentity(ctx)
	if err != nil {
		t.Fatalf("AdminHasIdentity (before): %v", err)
	}
	if has {
		t.Error("u_admin should have no identity right after seed")
	}

	if err := s.CreateIdentity(ctx, "u_admin", "github", "1", "Admin"); err != nil {
		t.Fatalf("CreateIdentity: %v", err)
	}
	has, err = s.AdminHasIdentity(ctx)
	if err != nil {
		t.Fatalf("AdminHasIdentity (after): %v", err)
	}
	if !has {
		t.Error("u_admin should have an identity after binding")
	}
}

// Scenario: TouchLastLogin 更新 last_login_at + display_name + avatar_url。
func TestUserStore_TouchLastLogin(t *testing.T) {
	c := newMigratedClient(t)
	s := pg.NewUserStore(c.Pool)
	ctx := context.Background()

	if err := s.TouchLastLogin(ctx, "u_admin", "New Admin Name", "https://ava.test/admin.png"); err != nil {
		t.Fatalf("TouchLastLogin: %v", err)
	}
	u, err := s.GetUserByID(ctx, "u_admin")
	if err != nil {
		t.Fatalf("GetUserByID: %v", err)
	}
	if u.DisplayName != "New Admin Name" {
		t.Errorf("display_name = %q, want New Admin Name", u.DisplayName)
	}
}

// Scenario: ListIdentities 返回某用户全部绑定。
func TestUserStore_ListIdentities(t *testing.T) {
	c := newMigratedClient(t)
	s := pg.NewUserStore(c.Pool)
	ctx := context.Background()

	if _, err := s.CreateUser(ctx, auth.CreateUserParams{UserID: "u_list"}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := s.CreateIdentity(ctx, "u_list", "github", "10", "GhUser"); err != nil {
		t.Fatalf("CreateIdentity gh: %v", err)
	}
	if err := s.CreateIdentity(ctx, "u_list", "phone", "+8612345", ""); err != nil {
		t.Fatalf("CreateIdentity phone: %v", err)
	}

	ids, err := s.ListIdentities(ctx, "u_list")
	if err != nil {
		t.Fatalf("ListIdentities: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("len(identities) = %d, want 2", len(ids))
	}
}

// Scenario: UNIQUE(provider, subject) 约束 — 重复绑定同一 identity 失败。
func TestUserStore_DuplicateIdentityRejected(t *testing.T) {
	c := newMigratedClient(t)
	s := pg.NewUserStore(c.Pool)
	ctx := context.Background()

	if _, err := s.CreateUser(ctx, auth.CreateUserParams{UserID: "u_dup"}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := s.CreateIdentity(ctx, "u_dup", "github", "777", "U"); err != nil {
		t.Fatalf("CreateIdentity first: %v", err)
	}
	if err := s.CreateIdentity(ctx, "u_dup", "github", "777", "U"); err == nil {
		t.Error("duplicate (provider, subject) bind must fail")
	}
}
