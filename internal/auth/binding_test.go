package auth

import (
	"context"
	"errors"
	"testing"
)

func ghUser(id string) RemoteUser {
	return RemoteUser{Subject: id, Login: "octocat", Name: "The Octocat", AvatarURL: "https://ava.test/o.png"}
}

// Scenario: 回来用户 — identity 已存在 → 返回该 user，不创建，sync profile。
func TestBinder_ReturningUser(t *testing.T) {
	repo := newFakeRepo()
	// seed an existing user + identity
	if _, err := repo.CreateUser(context.Background(), CreateUserParams{UserID: "u_existing", DisplayName: "Old"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateIdentity(context.Background(), "u_existing", "github", "100", "Old"); err != nil {
		t.Fatal(err)
	}
	b := NewBinder(repo, "").WithIDGen(func() (string, error) { return "shouldnotrun", nil })

	res, err := b.BindOrCreate(context.Background(), "github", ghUser("100"))
	if err != nil {
		t.Fatalf("BindOrCreate: %v", err)
	}
	if res.CreatedNew {
		t.Error("returning user must not set CreatedNew")
	}
	if res.User.UserID != "u_existing" {
		t.Errorf("user_id = %q, want u_existing", res.User.UserID)
	}
	// display_name synced from GitHub profile
	if res.User.DisplayName != "The Octocat" {
		t.Errorf("display_name = %q, want The Octocat", res.User.DisplayName)
	}
}

// Scenario: 普通新用户首次登录 → 创建新 user + identity。
func TestBinder_NewUserCreated(t *testing.T) {
	repo := newFakeRepo()
	b := NewBinder(repo, "").WithIDGen(func() (string, error) { return "xyz12345", nil })

	res, err := b.BindOrCreate(context.Background(), "github", ghUser("200"))
	if err != nil {
		t.Fatalf("BindOrCreate: %v", err)
	}
	if !res.CreatedNew {
		t.Error("new user should set CreatedNew")
	}
	if res.User.UserID != "u_xyz12345" {
		t.Errorf("user_id = %q, want u_xyz12345", res.User.UserID)
	}
	if res.User.IsPlatformAdmin {
		t.Error("new normal user must not be platform admin")
	}
	// identity recorded
	got, err := repo.FindUserByIdentity(context.Background(), "github", "200")
	if err != nil {
		t.Fatalf("identity not recorded: %v", err)
	}
	if got.UserID != "u_xyz12345" {
		t.Errorf("recorded identity points to %q", got.UserID)
	}
}

// Scenario: Admin 首次绑定 — subject 匹配 bootstrap + u_admin 无 identity → 绑 u_admin。
func TestBinder_AdminFirstBind(t *testing.T) {
	repo := newFakeRepo()
	b := NewBinder(repo, "12345").WithIDGen(func() (string, error) { return "shouldnotrun", nil })

	res, err := b.BindOrCreate(context.Background(), "github", ghUser("12345"))
	if err != nil {
		t.Fatalf("BindOrCreate: %v", err)
	}
	if !res.AdminBound {
		t.Error("AdminBound should be true on first admin bind")
	}
	if res.CreatedNew {
		t.Error("admin bind must not create a new user")
	}
	if res.User.UserID != "u_admin" {
		t.Errorf("user_id = %q, want u_admin", res.User.UserID)
	}
	if !res.User.IsPlatformAdmin {
		t.Error("bound admin should remain platform admin")
	}
}

// Scenario: Admin 已绑定 — 后续同 subject 登录按普通新用户处理（不重绑）。
func TestBinder_AdminAlreadyBoundDoesNotRebind(t *testing.T) {
	repo := newFakeRepo()
	// pre-bind u_admin with a DIFFERENT github subject (already claimed by someone)
	if err := repo.CreateIdentity(context.Background(), "u_admin", "github", "999", "Admin"); err != nil {
		t.Fatal(err)
	}
	b := NewBinder(repo, "12345").WithIDGen(func() (string, error) { return "newuser1", nil })

	// subject 12345 == bootstrap, but u_admin already has an identity
	res, err := b.BindOrCreate(context.Background(), "github", ghUser("12345"))
	if err != nil {
		t.Fatalf("BindOrCreate: %v", err)
	}
	if res.AdminBound {
		t.Error("must not re-bind u_admin when it already has an identity")
	}
	if !res.CreatedNew {
		t.Error("should create a new normal user instead")
	}
	if res.User.UserID != "u_newuser1" {
		t.Errorf("user_id = %q, want u_newuser1", res.User.UserID)
	}
}

// Scenario: bootstrap subject 未配置 → 即使是某 github id 也不绑 admin。
func TestBinder_NoBootstrapSubject(t *testing.T) {
	repo := newFakeRepo()
	b := NewBinder(repo, "").WithIDGen(func() (string, error) { return "newuser2", nil })

	res, err := b.BindOrCreate(context.Background(), "github", ghUser("12345"))
	if err != nil {
		t.Fatalf("BindOrCreate: %v", err)
	}
	if res.AdminBound {
		t.Error("must not admin-bind when BootstrapAdminSubject is empty")
	}
}

// Scenario: idGen 出错 → 透传 error。
func TestBinder_IDGenError(t *testing.T) {
	repo := newFakeRepo()
	wantErr := errors.New("entropy depleted")
	b := NewBinder(repo, "").WithIDGen(func() (string, error) { return "", wantErr })

	if _, err := b.BindOrCreate(context.Background(), "github", ghUser("300")); !errors.Is(err, wantErr) {
		t.Errorf("expected idGen error to propagate, got: %v", err)
	}
}

// Scenario: displayName 回退 — Name 空时用 Login。
func TestBinder_DisplayNameFallbackToLogin(t *testing.T) {
	repo := newFakeRepo()
	b := NewBinder(repo, "").WithIDGen(func() (string, error) { return "fallback", nil })

	u := RemoteUser{Subject: "400", Login: "mylogin", Name: ""}
	res, err := b.BindOrCreate(context.Background(), "github", u)
	if err != nil {
		t.Fatalf("BindOrCreate: %v", err)
	}
	if res.User.DisplayName != "mylogin" {
		t.Errorf("display_name = %q, want mylogin (login fallback)", res.User.DisplayName)
	}
}
