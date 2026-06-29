package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/agentmesh/agentmesh/internal/crypto"
)

func testSigner(t *testing.T) *crypto.Signer {
	t.Helper()
	s, err := crypto.NewSigner(crypto.SignerConfig{
		Secret:   []byte("test-jwt-secret-0123456789abcdef0123456789"),
		Issuer:   "agentmesh",
		Audience: "agentmesh-web",
	})
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	return s
}

type fakeAdminChecker struct {
	mu      sync.Mutex
	calls   int
	isAdmin bool
	err     error
	byUser  map[string]bool
}

func (f *fakeAdminChecker) IsPlatformAdmin(_ context.Context, userID string) (bool, error) {
	f.mu.Lock()
	f.calls++
	defer f.mu.Unlock()
	if f.err != nil {
		return false, f.err
	}
	if f.byUser != nil {
		return f.byUser[userID], nil
	}
	return f.isAdmin, nil
}

func newJWTRequest(t *testing.T, signer *crypto.Signer, userID string) *http.Request {
	t.Helper()
	tok, err := signer.Sign(crypto.Claims{UserID: userID, Type: "access"}, time.Hour)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	return req
}

// Scenario: 缺 Authorization → 401 unauthorized。
func TestJWT_MissingToken(t *testing.T) {
	signer := testSigner(t)
	r := gin.New()
	r.Use(NewJWT(signer, nil))
	r.GET("/x", func(c *gin.Context) { c.Status(200) })

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

// Scenario: 无效 token → 401。
func TestJWT_InvalidToken(t *testing.T) {
	signer := testSigner(t)
	r := gin.New()
	r.Use(NewJWT(signer, nil))
	r.GET("/x", func(c *gin.Context) { c.Status(200) })

	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
	req.Header.Set("Authorization", "Bearer garbage")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

// Scenario: 合法 token → 200，ctx 含 user_id。
func TestJWT_ValidTokenSetsContext(t *testing.T) {
	signer := testSigner(t)
	var gotUserID, gotIsAdmin interface{}
	r := gin.New()
	r.Use(NewJWT(signer, &fakeAdminChecker{isAdmin: true}))
	r.GET("/x", func(c *gin.Context) {
		gotUserID, _ = c.Get(CtxUserID)
		gotIsAdmin, _ = c.Get(CtxIsAdmin)
		c.Status(200)
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, newJWTRequest(t, signer, "u_123"))
	if w.Code != 200 {
		t.Errorf("status = %d, want 200", w.Code)
	}
	if gotUserID != "u_123" {
		t.Errorf("CtxUserID = %v, want u_123", gotUserID)
	}
	if gotIsAdmin != true {
		t.Errorf("CtxIsAdmin = %v, want true", gotIsAdmin)
	}
}

// Scenario: admin flag 缓存 — 多次请求只查一次 DB。
func TestJWT_AdminFlagCached(t *testing.T) {
	signer := testSigner(t)
	checker := &fakeAdminChecker{isAdmin: true}
	r := gin.New()
	r.Use(NewJWT(signer, checker))
	r.GET("/x", func(c *gin.Context) { c.Status(200) })

	req := newJWTRequest(t, signer, "u_cached")
	for i := 0; i < 5; i++ {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("req %d: status = %d, want 200", i, w.Code)
		}
		req = newJWTRequest(t, signer, "u_cached") // fresh request each iteration
	}
	if checker.calls != 1 {
		t.Errorf("checker calls = %d, want 1 (cached)", checker.calls)
	}
}

// Scenario: checker 出错 → fail closed（非 admin），不 500。
func TestJWT_CheckerErrorFailsClosed(t *testing.T) {
	signer := testSigner(t)
	checker := &fakeAdminChecker{err: context.DeadlineExceeded}
	var gotIsAdmin interface{}
	r := gin.New()
	r.Use(NewJWT(signer, checker))
	r.GET("/x", func(c *gin.Context) {
		gotIsAdmin, _ = c.Get(CtxIsAdmin)
		c.Status(200)
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, newJWTRequest(t, signer, "u_err"))
	if w.Code != 200 {
		t.Fatalf("status = %d, want 200 (fail closed, not 500)", w.Code)
	}
	if gotIsAdmin != false {
		t.Errorf("CtxIsAdmin = %v, want false on checker error", gotIsAdmin)
	}
}

// Scenario: Bearer 前缀缺失（纯 token）→ 401。
func TestJWT_RequiresBearerPrefix(t *testing.T) {
	signer := testSigner(t)
	r := gin.New()
	r.Use(NewJWT(signer, nil))
	r.GET("/x", func(c *gin.Context) { c.Status(200) })

	tok, _ := signer.Sign(crypto.Claims{UserID: "u"}, time.Hour)
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
	req.Header.Set("Authorization", tok) // no "Bearer " prefix
	r.ServeHTTP(w, req)
	// TrimPrefix leaves the raw token; Parse fails → 401
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 (no Bearer prefix)", w.Code)
	}
}
