package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
)

// hashPassword hashes a plaintext password for test fixtures using the same
// bcrypt cost as the handler.
func hashPassword(t *testing.T, plain string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(plain), bcryptCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	return string(h)
}

// newLoginRouter wires only the public routes (login) onto a fresh engine.
func newLoginRouter(h *Handler) *gin.Engine {
	r := gin.New()
	h.Routes(r.Group(""))
	return r
}

// newMeRouter wires the JWT-protected /api/auth/me routes; the optional middleware
// simulates the JWT middleware setting user_id.
func newMeRouter(h *Handler, userID string) *gin.Engine {
	r := gin.New()
	if userID != "" {
		r.Use(func(c *gin.Context) { c.Set("user_id", userID); c.Next() })
	}
	h.MeRoute(r.Group(""))
	return r
}

// --- POST /api/auth/login ---------------------------------------------------

// Scenario: 登录成功 → 200 + token，token 解析出 user_id。
func TestHandler_LoginSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newFakeRepo()
	u, err := repo.CreateUser(context.Background(), CreateUserParams{UserID: "u_pw", DisplayName: "PW"})
	if err != nil {
		t.Fatal(err)
	}
	u.Username = "zhangsan"
	u.PasswordHash = hashPassword(t, "secret")
	repo.users[u.UserID] = u

	h, signer := newAuthHandler(t, &stubProvider{}, repo)
	r := newLoginRouter(h)

	w := httptest.NewRecorder()
	body := `{"username":"zhangsan","password":"secret"}`
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/auth/login", strings.NewReader(body)))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"token"`) {
		t.Errorf("body %q should contain token", w.Body.String())
	}
	tok := extractJSONString(t, w.Body.String(), "token")
	claims, err := signer.Parse(tok)
	if err != nil {
		t.Fatalf("token should parse: %v", err)
	}
	if claims.UserID != "u_pw" {
		t.Errorf("token user_id = %q, want u_pw", claims.UserID)
	}
}

// Scenario: 用户不存在 → 401 invalid_credentials。
func TestHandler_LoginUnknownUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _ := newAuthHandler(t, &stubProvider{}, newFakeRepo())
	r := newLoginRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"nobody","password":"x"}`)))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
	if !strings.Contains(w.Body.String(), "invalid_credentials") {
		t.Errorf("body %q should contain invalid_credentials", w.Body.String())
	}
}

// Scenario: 密码错 → 401 invalid_credentials（与用户不存在同码）。
func TestHandler_LoginWrongPassword(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newFakeRepo()
	u, _ := repo.CreateUser(context.Background(), CreateUserParams{UserID: "u_pw2"})
	u.Username = "lisi"
	u.PasswordHash = hashPassword(t, "secret")
	repo.users[u.UserID] = u

	h, _ := newAuthHandler(t, &stubProvider{}, repo)
	r := newLoginRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"lisi","password":"wrong"}`)))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
	if !strings.Contains(w.Body.String(), "invalid_credentials") {
		t.Errorf("body %q should contain invalid_credentials", w.Body.String())
	}
}

// Scenario: 用户存在但未设密码（GitHub 用户）→ 401 invalid_credentials。
func TestHandler_LoginNoPasswordSet(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newFakeRepo()
	u, _ := repo.CreateUser(context.Background(), CreateUserParams{UserID: "u_gh"})
	u.Username = "ghonly"
	// PasswordHash intentionally empty
	repo.users[u.UserID] = u

	h, _ := newAuthHandler(t, &stubProvider{}, repo)
	r := newLoginRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"ghonly","password":"x"}`)))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
	if !strings.Contains(w.Body.String(), "invalid_credentials") {
		t.Errorf("body %q should contain invalid_credentials", w.Body.String())
	}
}

// Scenario: 字段缺失（无 username/password）→ 400 invalid_request。
func TestHandler_LoginMissingFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _ := newAuthHandler(t, &stubProvider{}, newFakeRepo())
	r := newLoginRouter(h)

	cases := []string{
		`{"username":"zhangsan"}`,
		`{"password":"secret"}`,
		`{}`,
	}
	for _, body := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/auth/login", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest {
			t.Errorf("body %q: status = %d, want 400", body, w.Code)
		}
		if !strings.Contains(w.Body.String(), "invalid_request") {
			t.Errorf("body %q: response %q should contain invalid_request", body, w.Body.String())
		}
	}
}

// --- PATCH /api/auth/me -----------------------------------------------------

// Scenario: 设用户名与密码 → 200，返回更新后用户信息（不含 password_hash），可密码登录。
func TestHandler_UpdateMeSetUsernamePassword(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newFakeRepo()
	if _, err := repo.CreateUser(context.Background(), CreateUserParams{UserID: "u_set", DisplayName: "Old"}); err != nil {
		t.Fatal(err)
	}
	h, _ := newAuthHandler(t, &stubProvider{}, repo)
	r := newMeRouter(h, "u_set")

	w := httptest.NewRecorder()
	body := `{"username":"wangwu","password":"p@ss"}`
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPatch, "/api/auth/me", strings.NewReader(body)))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", w.Code, w.Body.String())
	}
	resp := w.Body.String()
	if !strings.Contains(resp, `"username":"wangwu"`) {
		t.Errorf("body %q should contain username wangwu", resp)
	}
	if strings.Contains(resp, "p@ss") || strings.Contains(resp, "password_hash") {
		t.Errorf("body %q must not leak plaintext password or password_hash", resp)
	}

	// password login now works against the same user
	got, err := repo.GetUserByUsername(context.Background(), "wangwu")
	if err != nil {
		t.Fatalf("GetUserByUsername after set: %v", err)
	}
	if got.UserID != "u_set" {
		t.Errorf("username resolved to %q, want u_set", got.UserID)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(got.PasswordHash), []byte("p@ss")); err != nil {
		t.Errorf("stored hash does not match password: %v", err)
	}
}

// Scenario: 用户名重复 → 409 username_taken。
func TestHandler_UpdateMeUsernameTaken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newFakeRepo()
	// first user owns the username
	a, _ := repo.CreateUser(context.Background(), CreateUserParams{UserID: "u_a"})
	a.Username = "taken"
	repo.users["u_a"] = a
	if _, err := repo.CreateUser(context.Background(), CreateUserParams{UserID: "u_b"}); err != nil {
		t.Fatal(err)
	}

	h, _ := newAuthHandler(t, &stubProvider{}, repo)
	r := newMeRouter(h, "u_b")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPatch, "/api/auth/me", strings.NewReader(`{"username":"taken"}`)))
	if w.Code != http.StatusConflict {
		t.Errorf("status = %d, want 409; body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "username_taken") {
		t.Errorf("body %q should contain username_taken", w.Body.String())
	}
}

// Scenario: 改显示名 → 200，display_name 更新。
func TestHandler_UpdateMeDisplayName(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newFakeRepo()
	if _, err := repo.CreateUser(context.Background(), CreateUserParams{UserID: "u_dn", DisplayName: "Old"}); err != nil {
		t.Fatal(err)
	}
	h, _ := newAuthHandler(t, &stubProvider{}, repo)
	r := newMeRouter(h, "u_dn")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPatch, "/api/auth/me", strings.NewReader(`{"display_name":"新名字"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"display_name":"新名字"`) {
		t.Errorf("body %q should contain updated display_name", w.Body.String())
	}
	// username/password_hash untouched (still unset)
	got, _ := repo.GetUserByID(context.Background(), "u_dn")
	if got.Username != "" || got.PasswordHash != "" {
		t.Errorf("username/password_hash should remain empty, got %+v", got)
	}
}

// Scenario: 未认证（无 user_id）→ 401。
func TestHandler_UpdateMeUnauthenticated(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _ := newAuthHandler(t, &stubProvider{}, newFakeRepo())
	r := newMeRouter(h, "") // no user_id set → no JWT middleware

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPatch, "/api/auth/me", strings.NewReader(`{"display_name":"x"}`)))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

// Scenario: 同一 user 把 username 设成自己当前的值不算冲突（幂等重设）。
func TestHandler_UpdateMeSameUsernameNoConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newFakeRepo()
	u, _ := repo.CreateUser(context.Background(), CreateUserParams{UserID: "u_self"})
	u.Username = "mine"
	u.PasswordHash = hashPassword(t, "old")
	repo.users["u_self"] = u

	h, _ := newAuthHandler(t, &stubProvider{}, repo)
	r := newMeRouter(h, "u_self")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPatch, "/api/auth/me", strings.NewReader(`{"username":"mine","password":"new"}`)))
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (re-setting own username is not a conflict); body: %s", w.Code, w.Body.String())
	}
}

// --- PATCH /api/auth/me avatar ---------------------------------------------
// avatar 走 UpdateUserProfile 的 avatar 维度（与 username/password/display_name
// 同一查询），校验为空/http(s) URL/`/api/uploads/` 开头（非则 400 invalid_avatar_url）。

// Scenario: PATCH /me 设置合法 avatar（/api/uploads/ 相对路径、http、https）→
// 200 + 响应 avatar_url 落库 + store 反映新值。
func TestHandler_UpdateMeAvatarSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newFakeRepo()
	if _, err := repo.CreateUser(context.Background(), CreateUserParams{UserID: "u_me", DisplayName: "Me"}); err != nil {
		t.Fatal(err)
	}
	h, _ := newAuthHandler(t, &stubProvider{}, repo)
	r := newMeRouter(h, "u_me")

	cases := []struct {
		name   string
		body   string
		expect string
	}{
		{"uploads relative path", `{"avatar":"/api/uploads/abc.png"}`, "/api/uploads/abc.png"},
		{"https url", `{"avatar":"https://avatars.test/u.png"}`, "https://avatars.test/u.png"},
		{"http url", `{"avatar":"http://localhost:9000/x.png"}`, "http://localhost:9000/x.png"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPatch, "/api/auth/me", strings.NewReader(tc.body)))
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body: %s", w.Code, w.Body.String())
			}
			if got := extractJSONString(t, w.Body.String(), "avatar_url"); got != tc.expect {
				t.Errorf("response avatar_url = %q, want %s", got, tc.expect)
			}
			u, err := repo.GetUserByID(context.Background(), "u_me")
			if err != nil {
				t.Fatal(err)
			}
			if u.AvatarURL != tc.expect {
				t.Errorf("store avatar = %q, want %s", u.AvatarURL, tc.expect)
			}
		})
	}
}

// Scenario: PATCH /me 清空 avatar（空字符串）→ 200 + avatar_url 为空 + store 清空。
func TestHandler_UpdateMeAvatarClear(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newFakeRepo()
	if _, err := repo.CreateUser(context.Background(), CreateUserParams{
		UserID: "u_me", DisplayName: "Me", AvatarURL: "https://ava.test/o.png",
	}); err != nil {
		t.Fatal(err)
	}
	h, _ := newAuthHandler(t, &stubProvider{}, repo)
	r := newMeRouter(h, "u_me")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPatch, "/api/auth/me", strings.NewReader(`{"avatar":""}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", w.Code, w.Body.String())
	}
	if got := extractJSONString(t, w.Body.String(), "avatar_url"); got != "" {
		t.Errorf("response avatar_url = %q, want empty", got)
	}
	u, err := repo.GetUserByID(context.Background(), "u_me")
	if err != nil {
		t.Fatal(err)
	}
	if u.AvatarURL != "" {
		t.Errorf("store avatar = %q, want empty", u.AvatarURL)
	}
}

// Scenario: PATCH /me 提交非法 avatar（既非 http(s) 也非 /api/uploads/，或含
// 路径穿越，或 http:///path 无 host）→ 400 invalid_avatar_url + store 不变。
func TestHandler_UpdateMeAvatarInvalid(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newFakeRepo()
	if _, err := repo.CreateUser(context.Background(), CreateUserParams{UserID: "u_me", DisplayName: "Me"}); err != nil {
		t.Fatal(err)
	}
	h, _ := newAuthHandler(t, &stubProvider{}, repo)
	r := newMeRouter(h, "u_me")

	cases := []string{
		`{"avatar":"ftp://evil.test/x.png"}`,
		`{"avatar":"/etc/passwd"}`,
		`{"avatar":"javascript:alert(1)"}`,
		`{"avatar":"/api/uploads/../etc"}`,
		// "http:///path" has a scheme but no host — rejected by the same rule
		// as agent.ValidateAvatar and team.ValidateAvatar.
		`{"avatar":"http:///path"}`,
	}
	for _, body := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPatch, "/api/auth/me", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400 for %s; body: %s", w.Code, body, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "invalid_avatar_url") {
			t.Errorf("body %q should contain invalid_avatar_url for %s", w.Body.String(), body)
		}
		// store must not be mutated
		u, err := repo.GetUserByID(context.Background(), "u_me")
		if err != nil {
			t.Fatal(err)
		}
		if u.AvatarURL != "" {
			t.Errorf("store avatar = %q, want empty (rejected write) for %s", u.AvatarURL, body)
		}
	}
}

// extractJSONString pulls a top-level string value for key out of a small JSON
// body. Good enough for test assertions without pulling in encoding/json.
func extractJSONString(t *testing.T, body, key string) string {
	t.Helper()
	needle := `"` + key + `":"`
	i := strings.Index(body, needle)
	if i < 0 {
		t.Fatalf("body %q does not contain key %q", body, key)
	}
	start := i + len(needle)
	end := strings.IndexByte(body[start:], '"')
	if end < 0 {
		t.Fatalf("body %q has unterminated value for %q", body, key)
	}
	return body[start : start+end]
}

// Scenario (§5.3): 封禁用户登录 → 403 user_banned（非 401）。
func TestHandler_LoginBannedRejected(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newFakeRepo()
	u, err := repo.CreateUser(context.Background(), CreateUserParams{UserID: "u_banned", DisplayName: "Banned"})
	if err != nil {
		t.Fatal(err)
	}
	u.Username = "banned"
	u.PasswordHash = hashPassword(t, "secret")
	u.IsBanned = true
	repo.users[u.UserID] = u

	h, _ := newAuthHandler(t, &stubProvider{}, repo)
	r := newLoginRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"banned","password":"secret"}`)))
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "user_banned") {
		t.Errorf("body %q should contain user_banned", w.Body.String())
	}
}

// Scenario (§5.3): 软删用户登录 → 403 user_banned。
func TestHandler_LoginDeletedRejected(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newFakeRepo()
	u, err := repo.CreateUser(context.Background(), CreateUserParams{UserID: "u_del", DisplayName: "Deleted"})
	if err != nil {
		t.Fatal(err)
	}
	u.Username = "deleted"
	u.PasswordHash = hashPassword(t, "secret")
	deletedAt := time.Now()
	u.DeletedAt = &deletedAt
	repo.users[u.UserID] = u

	h, _ := newAuthHandler(t, &stubProvider{}, repo)
	r := newLoginRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"deleted","password":"secret"}`)))
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "user_banned") {
		t.Errorf("body %q should contain user_banned", w.Body.String())
	}
}
