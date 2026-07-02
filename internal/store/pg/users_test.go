//go:build integration

package pg_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5" // registers pgx5
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"

	"github.com/PheromoneAI/pheromoneai/internal/auth"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg"
	"github.com/PheromoneAI/pheromoneai/migrations"
	"github.com/PheromoneAI/pheromoneai/test/dbtest"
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

// --- migration 0015 + password login store (add-password-auth) --------------

// columnExists checks information_schema for a column on users.
func columnExists(ctx context.Context, t *testing.T, dsn, table, column string) bool {
	t.Helper()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var n int
	err = conn.QueryRow(ctx,
		`SELECT 1 FROM information_schema.columns WHERE table_name=$1 AND column_name=$2`,
		table, column).Scan(&n)
	return err == nil && n == 1
}

// indexExists checks pg_indexes for a named index.
func indexExists(ctx context.Context, t *testing.T, dsn, indexName string) bool {
	t.Helper()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var n int
	err = conn.QueryRow(ctx,
		`SELECT 1 FROM pg_indexes WHERE indexname=$1`, indexName).Scan(&n)
	return err == nil && n == 1
}

// Scenario: migration 0015 给 users 表追加 username/password_hash 列 + ix_users_username，
// 存量 u_admin 行两列均为 NULL。
func TestMigration_0015_AddsPasswordColumns(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	if !columnExists(ctx, t, h.ConnString, "users", "username") {
		t.Error("users.username column should exist after migrate up")
	}
	if !columnExists(ctx, t, h.ConnString, "users", "password_hash") {
		t.Error("users.password_hash column should exist after migrate up")
	}
	if !indexExists(ctx, t, h.ConnString, "ix_users_username") {
		t.Error("ix_users_username index should exist after migrate up")
	}

	// seeded u_admin row keeps both columns NULL (existing GitHub login unaffected)
	c, err := pg.Open(ctx, configFromConnString(t, h.ConnString))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer c.Close()
	s := pg.NewUserStore(c.Pool)
	admin, err := s.GetUserByID(ctx, "u_admin")
	if err != nil {
		t.Fatalf("GetUserByID(u_admin): %v", err)
	}
	if admin.Username != "" || admin.PasswordHash != "" {
		t.Errorf("seeded u_admin should have empty username/password_hash, got %+v", admin)
	}
}

// Scenario: migration 0015 可逆 — down 删除列与索引。
func TestMigration_0015_Reversible(t *testing.T) {
	ctx := context.Background()
	h := dbtest.NewPostgres(ctx, t)
	dbtest.Migrate(t, h.ConnString)

	// roll back the 0016 step (hub_review_and_user_ban) then the 0015 step
	// (users_password_hash). 0015 is no longer the last migration now that 0016
	// exists, so a single Steps(-1) would only undo 0016; we undo both to
	// verify 0015 itself is reversible.
	src, err := iofs.New(migrations.Files, ".")
	if err != nil {
		t.Fatalf("source: %v", err)
	}
	dbDriver, err := database.Open(pgx5URL(h.ConnString))
	if err != nil {
		t.Fatalf("open driver: %v", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "pgx5", dbDriver)
	if err != nil {
		t.Fatalf("init migrate: %v", err)
	}
	if err := m.Steps(-2); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate down two steps: %v", err)
	}
	_, _ = m.Close()

	if columnExists(ctx, t, h.ConnString, "users", "username") {
		t.Error("users.username should be dropped after 0015 down")
	}
	if columnExists(ctx, t, h.ConnString, "users", "password_hash") {
		t.Error("users.password_hash should be dropped after 0015 down")
	}
	if indexExists(ctx, t, h.ConnString, "ix_users_username") {
		t.Error("ix_users_username should be dropped after 0015 down")
	}
}

// Scenario: GetUserByUsername — 未设 username 的用户查不到（ErrUserNotFound）；
// 设后能按 username 取回含 password_hash 的 user。
func TestUserStore_GetUserByUsername(t *testing.T) {
	c := newMigratedClient(t)
	s := pg.NewUserStore(c.Pool)
	ctx := context.Background()

	if _, err := s.CreateUser(ctx, auth.CreateUserParams{UserID: "u_byname"}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	// not set yet → not found
	if _, err := s.GetUserByUsername(ctx, "someone"); !errors.Is(err, auth.ErrUserNotFound) {
		t.Fatalf("before setting username: want ErrUserNotFound, got %v", err)
	}
	// empty username → not found (defensive, avoids WHERE username = NULL no-match confusion)
	if _, err := s.GetUserByUsername(ctx, ""); !errors.Is(err, auth.ErrUserNotFound) {
		t.Fatalf("empty username: want ErrUserNotFound, got %v", err)
	}

	uname := "alice"
	hash := "$2a$10$abcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcd"
	if _, err := s.UpdateUserProfile(ctx, auth.UpdateUserProfileParams{
		UserID:       "u_byname",
		Username:     &uname,
		PasswordHash: &hash,
	}); err != nil {
		t.Fatalf("UpdateUserProfile: %v", err)
	}

	got, err := s.GetUserByUsername(ctx, "alice")
	if err != nil {
		t.Fatalf("GetUserByUsername: %v", err)
	}
	if got.UserID != "u_byname" {
		t.Errorf("user_id = %q, want u_byname", got.UserID)
	}
	if got.Username != "alice" {
		t.Errorf("username = %q, want alice", got.Username)
	}
	if got.PasswordHash != hash {
		t.Errorf("password_hash not returned for bcrypt verify")
	}
}

// Scenario: UpdateUserProfile 部分更新 — 设用户名密码、改显示名、不碰未传字段；
// username 重名 → ErrUsernameTaken。
func TestUserStore_UpdateUserProfile(t *testing.T) {
	c := newMigratedClient(t)
	s := pg.NewUserStore(c.Pool)
	ctx := context.Background()

	// two users; u_a claims username "shared"
	if _, err := s.CreateUser(ctx, auth.CreateUserParams{UserID: "u_a", DisplayName: "A"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser(ctx, auth.CreateUserParams{UserID: "u_b", DisplayName: "B"}); err != nil {
		t.Fatal(err)
	}
	shared := "shared"
	pw := "$2a$10$hashhashhashhashhashhashhashhashhashhashhashhashhashhash"
	if _, err := s.UpdateUserProfile(ctx, auth.UpdateUserProfileParams{
		UserID:       "u_a",
		Username:     &shared,
		PasswordHash: &pw,
	}); err != nil {
		t.Fatalf("set u_a profile: %v", err)
	}

	// u_b taking the same username → 23505 → ErrUsernameTaken
	if _, err := s.UpdateUserProfile(ctx, auth.UpdateUserProfileParams{
		UserID:   "u_b",
		Username: &shared,
	}); !errors.Is(err, auth.ErrUsernameTaken) {
		t.Fatalf("duplicate username: want ErrUsernameTaken, got %v", err)
	}

	// u_b can still take a free username + update display_name only (partial patch)
	free := "bob"
	newName := "B New"
	updated, err := s.UpdateUserProfile(ctx, auth.UpdateUserProfileParams{
		UserID:      "u_b",
		Username:    &free,
		DisplayName: &newName,
	})
	if err != nil {
		t.Fatalf("update u_b: %v", err)
	}
	if updated.Username != "bob" || updated.DisplayName != "B New" {
		t.Errorf("updated user = %+v, want username=bob display_name=B New", updated)
	}
	// u_b's password_hash should still be empty (we never set it)
	if updated.PasswordHash != "" {
		t.Errorf("u_b password_hash should be empty, got %q", updated.PasswordHash)
	}

	// re-setting u_a's own username to "shared" is NOT a conflict (same row)
	if _, err := s.UpdateUserProfile(ctx, auth.UpdateUserProfileParams{
		UserID:   "u_a",
		Username: &shared,
	}); err != nil {
		t.Errorf("re-set own username should not conflict, got %v", err)
	}

	// patching a non-existent user → ErrUserNotFound
	missing := "u_missing"
	if _, err := s.UpdateUserProfile(ctx, auth.UpdateUserProfileParams{
		UserID:   missing,
		Username: &free,
	}); !errors.Is(err, auth.ErrUserNotFound) {
		t.Errorf("patch missing user: want ErrUserNotFound, got %v", err)
	}

	// all three nil → no-op patch returns the unchanged user
	noop, err := s.UpdateUserProfile(ctx, auth.UpdateUserProfileParams{UserID: "u_a"})
	if err != nil {
		t.Fatalf("no-op patch: %v", err)
	}
	if noop.Username != "shared" {
		t.Errorf("no-op patch changed username to %q, want shared", noop.Username)
	}

	// clearing username with empty string frees it for another user (partial unique index)
	empty := ""
	if _, err := s.UpdateUserProfile(ctx, auth.UpdateUserProfileParams{
		UserID:   "u_a",
		Username: &empty,
	}); err != nil {
		t.Fatalf("clear u_a username: %v", err)
	}
	// now u_b can claim "shared" since u_a cleared it
	if _, err := s.UpdateUserProfile(ctx, auth.UpdateUserProfileParams{
		UserID:   "u_b",
		Username: &shared,
	}); err != nil {
		t.Errorf("claiming freed username should succeed, got %v", err)
	}
}

// pgx5URL swaps postgres:// for pgx5:// so database.Open selects the pgx/v5
// driver. (Mirrors migrations_test.go; defined here so this file is self-
// contained for the reversibility test.)
func pgx5URL(u string) string {
	const prefix = "postgres://"
	if len(u) > len(prefix) && strings.HasPrefix(u, prefix) {
		return "pgx5://" + u[len(prefix):]
	}
	return u
}
