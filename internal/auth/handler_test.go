package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"

	"github.com/PheromoneAI/pheromoneai/internal/crypto"
)

// stubProvider is a controllable Provider for handler tests: it returns a fixed
// AuthCodeURL, and lets each test decide whether ExchangeCode/FetchUserInfo
// succeed or fail.
type stubProvider struct {
	exchangeErr error
	fetchErr    error
	user        RemoteUser
}

func (s *stubProvider) AuthCodeURL(state string) string {
	return "https://github.com/auth?state=" + state
}
func (s *stubProvider) ExchangeCode(_ context.Context, _ string) (*oauth2.Token, error) {
	if s.exchangeErr != nil {
		return nil, s.exchangeErr
	}
	return &oauth2.Token{AccessToken: "stub-token"}, nil
}
func (s *stubProvider) FetchUserInfo(_ context.Context, _ *oauth2.Token) (RemoteUser, error) {
	if s.fetchErr != nil {
		return RemoteUser{}, s.fetchErr
	}
	return s.user, nil
}

func testHandlerSigner(t *testing.T) *crypto.Signer {
	t.Helper()
	s, err := crypto.NewSigner(crypto.SignerConfig{
		Secret:   []byte("test-jwt-secret-0123456789abcdef0123456789"),
		Issuer:   "pheromoneai",
		Audience: "pheromoneai-web",
	})
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	return s
}

func newAuthHandler(t *testing.T, provider Provider, repo *fakeRepo) (*Handler, *crypto.Signer) {
	t.Helper()
	signer := testHandlerSigner(t)
	binder := NewBinder(repo, "12345").WithIDGen(func() (string, error) { return "newid", nil })
	h := NewHandler(provider, binder, signer, repo, HandlerConfig{
		StateCookieName:      "_oidc_state",
		StateTTL:             5 * time.Minute,
		PostLoginRedirectURL: "/auth/success",
	})
	return h, signer
}

func setupRouter(h *Handler) *gin.Engine {
	r := gin.New()
	g := r.Group("")
	h.Routes(g)
	return r
}

// Scenario: /start 设置 state cookie + 302 到 GitHub。
func TestHandler_StartSetsStateCookieAndRedirects(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _ := newAuthHandler(t, &stubProvider{}, newFakeRepo())
	r := setupRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/auth/github/start", nil))
	if w.Code != http.StatusFound {
		t.Errorf("status = %d, want 302", w.Code)
	}
	loc := w.Header().Get("Location")
	if !strings.Contains(loc, "state=") {
		t.Errorf("redirect %q missing state", loc)
	}
	if !strings.Contains(loc, "github.com") {
		t.Errorf("redirect %q should go to github", loc)
	}
	var hasStateCookie bool
	for _, c := range w.Result().Cookies() {
		if c.Name == "_oidc_state" && c.Value != "" {
			hasStateCookie = true
			if !c.HttpOnly {
				t.Error("state cookie must be HttpOnly")
			}
		}
	}
	if !hasStateCookie {
		t.Error("missing _oidc_state cookie")
	}
}

// Scenario: callback state mismatch → 400 state_mismatch + 清 cookie。
func TestHandler_CallbackStateMismatch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _ := newAuthHandler(t, &stubProvider{}, newFakeRepo())
	r := setupRouter(h)

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/auth/callback?code=c&state=evil", nil)
	req.AddCookie(&http.Cookie{Name: "_oidc_state", Value: "good"})
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
	if !strings.Contains(w.Body.String(), "state_mismatch") {
		t.Errorf("body %q should contain state_mismatch", w.Body.String())
	}
}

// Scenario: callback state cookie 缺失 → 400 state_expired。
func TestHandler_CallbackStateExpired(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _ := newAuthHandler(t, &stubProvider{}, newFakeRepo())
	r := setupRouter(h)

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/auth/callback?code=c&state=s", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
	if !strings.Contains(w.Body.String(), "state_expired") {
		t.Errorf("body %q should contain state_expired", w.Body.String())
	}
}

// Scenario: 完整成功 — callback 绑定 + 签 JWT + 重定向带 token。
func TestHandler_CallbackSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	provider := &stubProvider{user: RemoteUser{Subject: "9999", Login: "octo", Name: "Octo", AvatarURL: "https://ava.test/o.png"}}
	h, signer := newAuthHandler(t, provider, newFakeRepo())
	r := setupRouter(h)

	w := httptest.NewRecorder()
	// state matching: cookie + query both "good"
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/auth/callback?code=c&state=good", nil)
	req.AddCookie(&http.Cookie{Name: "_oidc_state", Value: "good"})
	r.ServeHTTP(w, req)

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302; body: %s", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	if !strings.Contains(loc, "/auth/success") {
		t.Errorf("redirect %q should target post-login url", loc)
	}
	if !strings.Contains(loc, "token=") {
		t.Errorf("redirect %q missing token", loc)
	}

	// extract token and verify it parses to the new user id
	idx := strings.Index(loc, "token=")
	tok := loc[idx+len("token="):]
	claims, err := signer.Parse(tok)
	if err != nil {
		t.Fatalf("signed token should parse: %v", err)
	}
	if claims.UserID != "u_newid" {
		t.Errorf("token user_id = %q, want u_newid", claims.UserID)
	}
}

// Scenario: GitHub 拒绝 exchange → 401 oauth_exchange_failed。
func TestHandler_CallbackExchangeFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	provider := &stubProvider{exchangeErr: errOAuthExchange}
	h, _ := newAuthHandler(t, provider, newFakeRepo())
	r := setupRouter(h)

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/auth/callback?code=c&state=good", nil)
	req.AddCookie(&http.Cookie{Name: "_oidc_state", Value: "good"})
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
	if !strings.Contains(w.Body.String(), "oauth_exchange_failed") {
		t.Errorf("body %q should contain oauth_exchange_failed", w.Body.String())
	}
}

// Scenario: logout → 204。
func TestHandler_Logout(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _ := newAuthHandler(t, &stubProvider{}, newFakeRepo())
	r := setupRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/auth/logout", nil))
	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", w.Code)
	}
}

// Scenario: /me 缺 user_id（无 JWT 中间件）→ 401。
func TestHandler_MeWithoutUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _ := newAuthHandler(t, &stubProvider{}, newFakeRepo())
	r := gin.New()
	h.MeRoute(r.Group(""))

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/auth/me", nil))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

// Scenario: /me 带合法 user_id（模拟 JWT 中间件已设 ctx）→ 200 + user 信息。
func TestHandler_MeReturnsUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newFakeRepo()
	if _, err := repo.CreateUser(context.Background(), CreateUserParams{UserID: "u_me", DisplayName: "Me"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateIdentity(context.Background(), "u_me", "github", "555", "Me"); err != nil {
		t.Fatal(err)
	}
	h, _ := newAuthHandler(t, &stubProvider{}, repo)
	r := gin.New()
	// simulate the JWT middleware setting the user id
	r.Use(func(c *gin.Context) { c.Set("user_id", "u_me"); c.Next() })
	h.MeRoute(r.Group(""))

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/auth/me", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `"user_id":"u_me"`) {
		t.Errorf("body %q should contain user_id u_me", body)
	}
	if !strings.Contains(body, `"identities"`) {
		t.Errorf("body %q should contain identities", body)
	}
}
