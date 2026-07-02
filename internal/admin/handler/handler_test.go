package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/admin/handler"
	"github.com/PheromoneAI/pheromoneai/internal/auth"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
)

// fakeAdminUserStore is an in-memory admin.UserStore for the self-harm tests.
type fakeAdminUserStore struct {
	users map[string]auth.User
}

func newFakeAdminUserStore() *fakeAdminUserStore {
	return &fakeAdminUserStore{users: map[string]auth.User{}}
}

func (s *fakeAdminUserStore) ListAllUsers(_ context.Context, _ bool) ([]auth.User, error) {
	out := make([]auth.User, 0, len(s.users))
	for _, u := range s.users {
		out = append(out, u)
	}
	return out, nil
}

func (s *fakeAdminUserStore) SetUserPlatformAdmin(_ context.Context, userID string, isAdmin bool) (auth.User, error) {
	u, ok := s.users[userID]
	if !ok {
		return auth.User{}, auth.ErrUserNotFound
	}
	u.IsPlatformAdmin = isAdmin
	s.users[userID] = u
	return u, nil
}

func (s *fakeAdminUserStore) BanUser(_ context.Context, userID, reason string) (auth.User, error) {
	u, ok := s.users[userID]
	if !ok {
		return auth.User{}, auth.ErrUserNotFound
	}
	u.IsBanned = true
	u.BannedReason = reason
	s.users[userID] = u
	return u, nil
}

func (s *fakeAdminUserStore) SoftDeleteUser(_ context.Context, userID string) (auth.User, error) {
	u, ok := s.users[userID]
	if !ok {
		return auth.User{}, auth.ErrUserNotFound
	}
	t := time.Now()
	u.DeletedAt = &t
	s.users[userID] = u
	return u, nil
}

// adminTestRouter wires the admin handler behind a JWT-shim injecting the
// caller's identity + admin flag. RequirePlatformAdmin is bypassed by setting
// CtxIsAdmin=true so the self-harm check is the only gate.
func adminTestRouter(h *handler.Handler, userID string) *gin.Engine {
	r := gin.New()
	g := r.Group("")
	g.Use(func(c *gin.Context) {
		c.Set(middleware.CtxUserID, userID)
		c.Set(middleware.CtxIsAdmin, true)
		c.Next()
	})
	h.Register(g)
	return r
}

func adminDoJSON(t *testing.T, r http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body != "" {
		req = httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequestWithContext(context.Background(), method, path, nil)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func adminErrCode(b []byte) string {
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return ""
	}
	c, _ := m["error"].(string)
	return c
}

// Scenario (§5.6): 禁止自损 — ban/delete/demote 自己 → 403 cannot_modify_self；
// 操作他人成功；未知用户 → 404 not_found。
func TestAdminUser_CannotModifySelf(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := newFakeAdminUserStore()
	store.users["u_admin"] = auth.User{UserID: "u_admin", IsPlatformAdmin: true}
	store.users["u_bob"] = auth.User{UserID: "u_bob", IsPlatformAdmin: false}

	// rbac is only used for RequirePlatformAdmin (bypassed via shim) + InvalidateAll.
	// rbac.New accepts a nil store: RequirePlatformAdmin reads the ctx flag, and
	// InvalidateAll only clears the in-process cache.
	rbacMW := rbac.New(nil)
	h := handler.NewHandler(store, rbacMW)
	r := adminTestRouter(h, "u_admin")

	// Ban self → 403.
	w := adminDoJSON(t, r, http.MethodPost, "/api/admin/users/u_admin/ban", `{"reason":"x"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("ban self = %d, want 403; body=%s", w.Code, w.Body.String())
	}
	if c := adminErrCode(w.Body.Bytes()); c != "cannot_modify_self" {
		t.Fatalf("ban self error = %q, want cannot_modify_self", c)
	}

	// Delete self → 403.
	w = adminDoJSON(t, r, http.MethodDelete, "/api/admin/users/u_admin", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("delete self = %d, want 403", w.Code)
	}

	// Demote self → 403.
	w = adminDoJSON(t, r, http.MethodPatch, "/api/admin/users/u_admin", `{"is_platform_admin":false}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("demote self = %d, want 403", w.Code)
	}

	// Ban another user → 200.
	w = adminDoJSON(t, r, http.MethodPost, "/api/admin/users/u_bob/ban", `{"reason":"abuse"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("ban bob = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if !store.users["u_bob"].IsBanned {
		t.Fatal("bob not banned after ban")
	}

	// Promote another user → 200.
	w = adminDoJSON(t, r, http.MethodPatch, "/api/admin/users/u_bob", `{"is_platform_admin":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("promote bob = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if !store.users["u_bob"].IsPlatformAdmin {
		t.Fatal("bob not promoted")
	}

	// Delete another user → 200 (soft-delete).
	w = adminDoJSON(t, r, http.MethodDelete, "/api/admin/users/u_bob", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete bob = %d, want 200", w.Code)
	}
	if store.users["u_bob"].DeletedAt == nil {
		t.Fatal("bob not soft-deleted")
	}

	// Unknown user → 404 not_found.
	w = adminDoJSON(t, r, http.MethodPost, "/api/admin/users/u_ghost/ban", `{"reason":"x"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("ban ghost = %d, want 404", w.Code)
	}
}
