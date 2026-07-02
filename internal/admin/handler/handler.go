// Package handler implements the /api/admin/users console: list users,
// grant/revoke platform admin, ban, and soft-delete. Every route is guarded by
// rbac.RequirePlatformAdmin (mounted in cmd/admin). Self-harm (ban/delete/demote
// the caller themselves) is rejected with 403 cannot_modify_self.
package handler

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/auth"
	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// ErrCannotModifySelf is returned when an admin tries to ban/delete/demote
// themselves (spec: 禁止自损操作).
var ErrCannotModifySelf = httperr.New(http.StatusForbidden, "cannot_modify_self", "cannot ban, delete, or demote yourself")

// UserStore is the consumer-side persistence interface for the admin user
// console. It is defined here (the consumer) and implemented by
// *internal/store/pg.UserStore, per the project's "interface at the consumer"
// convention — this keeps the admin package free of a store/pg import.
type UserStore interface {
	ListAllUsers(ctx context.Context, includeDeleted bool) ([]auth.User, error)
	SetUserPlatformAdmin(ctx context.Context, userID string, isAdmin bool) (auth.User, error)
	BanUser(ctx context.Context, userID, reason string) (auth.User, error)
	SoftDeleteUser(ctx context.Context, userID string) (auth.User, error)
}

// Handler serves the /api/admin/users routes.
type Handler struct {
	store UserStore
	rbac  *rbac.RBAC // guards the group with RequirePlatformAdmin
}

// NewHandler builds an admin user handler. rbac guards the route group
// (RequirePlatformAdmin); the self-harm check is in-handler.
func NewHandler(store UserStore, rbacMW *rbac.RBAC) *Handler {
	return &Handler{store: store, rbac: rbacMW}
}

// Register mounts /api/admin/users (RequirePlatformAdmin) onto the JWT-protected
// group g.
func (h *Handler) Register(g *gin.RouterGroup) {
	users := g.Group("/api/admin/users", h.rbac.RequirePlatformAdmin())
	users.GET("", h.listUsers)
	users.PATCH("/:uid", h.patchUser)
	users.POST("/:uid/ban", h.banUser)
	users.DELETE("/:uid", h.deleteUser)
}

// --- handlers ---

func (h *Handler) listUsers(c *gin.Context) {
	includeDeleted := c.Query("include_deleted") == "true"
	users, err := h.store.ListAllUsers(c.Request.Context(), includeDeleted)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	items := make([]userResponse, 0, len(users))
	for _, u := range users {
		items = append(items, toUserResponse(u))
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

// patchUserRequest is the PATCH /api/admin/users/:uid body.
type patchUserRequest struct {
	IsPlatformAdmin *bool `json:"is_platform_admin"`
}

func (h *Handler) patchUser(c *gin.Context) {
	uid := c.Param("uid")
	if uid == middleware.ParseUserID(c) {
		// Granting admin to self is harmless, but revoking is self-harm. Reject any
		// self-patch to keep the rule simple and auditable.
		httperr.Respond(c, ErrCannotModifySelf)
		return
	}
	var req patchUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request", "request body is invalid"))
		return
	}
	if req.IsPlatformAdmin == nil {
		httperr.Respond(c, httperr.New(http.StatusBadRequest, "invalid_request", "is_platform_admin is required"))
		return
	}
	updated, err := h.store.SetUserPlatformAdmin(c.Request.Context(), uid, *req.IsPlatformAdmin)
	if err != nil {
		httperr.Respond(c, mapUserErr(err))
		return
	}
	// Invalidate the caller's rbac cache for the target so the flag flip lands
	// promptly (the JWT middleware's 60s admin cache still applies).
	h.rbac.InvalidateAll()
	c.JSON(http.StatusOK, toUserResponse(updated))
}

// banUserRequest is the POST /api/admin/users/:uid/ban body.
type banUserRequest struct {
	Reason string `json:"reason"`
}

func (h *Handler) banUser(c *gin.Context) {
	uid := c.Param("uid")
	if uid == middleware.ParseUserID(c) {
		httperr.Respond(c, ErrCannotModifySelf)
		return
	}
	var req banUserRequest
	_ = c.ShouldBindJSON(&req) // body optional (reason may be empty)
	updated, err := h.store.BanUser(c.Request.Context(), uid, req.Reason)
	if err != nil {
		httperr.Respond(c, mapUserErr(err))
		return
	}
	h.rbac.InvalidateAll()
	c.JSON(http.StatusOK, toUserResponse(updated))
}

func (h *Handler) deleteUser(c *gin.Context) {
	uid := c.Param("uid")
	if uid == middleware.ParseUserID(c) {
		httperr.Respond(c, ErrCannotModifySelf)
		return
	}
	updated, err := h.store.SoftDeleteUser(c.Request.Context(), uid)
	if err != nil {
		httperr.Respond(c, mapUserErr(err))
		return
	}
	h.rbac.InvalidateAll()
	c.JSON(http.StatusOK, toUserResponse(updated))
}

// mapUserErr maps a store error to an httperr. auth.ErrUserNotFound → 404
// not_found; anything else passes through (httperr.Respond surfaces non-*Error
// as 500 internal_error).
func mapUserErr(err error) error {
	if errors.Is(err, auth.ErrUserNotFound) {
		return httperr.ErrNotFound
	}
	return err
}

// --- response ---

type userResponse struct {
	UserID          string `json:"user_id"`
	DisplayName     string `json:"display_name"`
	AvatarURL       string `json:"avatar_url"`
	IsPlatformAdmin bool   `json:"is_platform_admin"`
	Username        string `json:"username"`
	IsBanned        bool   `json:"is_banned"`
	BannedReason    string `json:"banned_reason,omitempty"`
	Deleted         bool   `json:"deleted"`
}

func toUserResponse(u auth.User) userResponse {
	return userResponse{
		UserID:          u.UserID,
		DisplayName:     u.DisplayName,
		AvatarURL:       u.AvatarURL,
		IsPlatformAdmin: u.IsPlatformAdmin,
		Username:        u.Username,
		IsBanned:        u.IsBanned,
		BannedReason:    u.BannedReason,
		Deleted:         u.DeletedAt != nil,
	}
}
