package handler

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/httpserver/middleware"
	"github.com/PheromoneAI/pheromoneai/internal/model"
	"github.com/PheromoneAI/pheromoneai/internal/rbac"
	"github.com/PheromoneAI/pheromoneai/internal/team"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Handler serves all /api/teams/:tid/models routes. A single instance is
// constructed at admin startup; the rbac instance guards sub-groups, the
// KeyManager encrypts/decrypts API keys, and the loader is invalidated on
// config changes so the worker picks up new keys without restart.
type Handler struct {
	store  model.Store
	rbac   *rbac.RBAC
	km     *model.KeyManager
	loader *model.Loader
	idGen  func() (string, error)
	logger *slog.Logger
}

// HandlerConfig carries optional overrides for the handler.
type HandlerConfig struct {
	// IDGen generates the random suffix of a new model id. Defaults to
	// crypto.RandomBase62(modelIDRandomBytes). Tests inject a deterministic gen.
	IDGen func() (string, error)
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

// NewHandler builds a model handler. loader may be nil in tests that don't
// exercise cache invalidation; production wires the shared loader.
func NewHandler(store model.Store, r *rbac.RBAC, km *model.KeyManager, loader *model.Loader, cfg HandlerConfig) *Handler {
	h := &Handler{store: store, rbac: r, km: km, loader: loader, idGen: cfg.IDGen, logger: cfg.Logger}
	if h.idGen == nil {
		h.idGen = defaultModelIDGen
	}
	if h.logger == nil {
		h.logger = slog.Default()
	}
	return h
}

// Register mounts every model route onto the JWT-protected group g. Sub-groups
// carry the rbac guards; the leaf handlers run only after the guard passes.
func (h *Handler) Register(g *gin.RouterGroup) {
	models := g.Group("/api/teams/:tid/models")
	models.GET("", h.rbac.RequireTeamRole(team.RoleOwner, team.RoleAdmin, team.RoleMember), h.listModels)
	models.POST("", h.rbac.RequireTeamRole(team.RoleOwner, team.RoleAdmin), h.createModel)
	models.PATCH("/:id", h.rbac.RequireTeamRole(team.RoleOwner, team.RoleAdmin), h.updateModel)
	models.DELETE("/:id", h.rbac.RequireTeamRole(team.RoleOwner, team.RoleAdmin), h.deleteModel)
}

// --- helpers --------------------------------------------------------------

func (h *Handler) userID(c *gin.Context) string  { return middleware.ParseUserID(c) }
func (h *Handler) tid(c *gin.Context) string     { return c.Param("tid") }
func (h *Handler) idParam(c *gin.Context) string { return c.Param("id") }

// decryptForPreview decrypts the row's API key for masking in a response. A
// decryption failure is surfaced as model_decryption_failed (500) — the row is
// unreadable, so the response cannot be rendered safely.
func (h *Handler) decryptForPreview(c *gin.Context, m model.ModelRow) (string, bool) {
	plain, err := h.km.DecryptAPIKey(m.APIKeyEncrypted)
	if err != nil {
		httperr.Respond(c, httperr.New(http.StatusInternalServerError, "model_decryption_failed", "failed to decrypt api key"))
		return "", false
	}
	return plain, true
}

// invalidate drops the loader cache for a model after a config change. Safe to
// call when the handler has no loader (tests).
func (h *Handler) invalidate(id string) {
	if h.loader != nil {
		h.loader.Invalidate(id)
	}
}

// audit writes the model_changed audit log. fields_changed lists the mutated
// field names but MUST NEVER contain api_key / api_key_encrypted (spec: 审计
// 字段合规). The rotate_key action stands in for an api_key change without
// naming the field.
func (h *Handler) audit(action, teamID, modelID, operator string, fieldsChanged []string) {
	h.logger.Info("model_changed",
		"action", action,
		"team_id", teamID,
		"model_id", modelID,
		"operator_user_id", operator,
		"fields_changed", fieldsChanged,
	)
}

// auditUpdate emits the model_changed audit log for a PATCH, choosing the
// action verb by what changed: rotate_key (api_key present), enable/disable
// (enabled toggled), or update (other fields). A no-op PATCH logs nothing.
func (h *Handler) auditUpdate(teamID, modelID, operator string, req model.UpdateModelRequest, nowEnabled, enabledChanged bool, fieldsChanged []string) {
	switch {
	case req.APIKey != nil && *req.APIKey != "":
		h.audit("rotate_key", teamID, modelID, operator, fieldsChanged)
	case enabledChanged && !nowEnabled:
		h.audit("disable", teamID, modelID, operator, fieldsChanged)
	case enabledChanged && nowEnabled:
		h.audit("enable", teamID, modelID, operator, fieldsChanged)
	default:
		if len(fieldsChanged) > 0 {
			h.audit("update", teamID, modelID, operator, fieldsChanged)
		}
	}
}

// changedFields returns the names of the non-api_key fields a PATCH touches, for
// the audit log. api_key is deliberately excluded (logged as action=rotate_key).
func changedFields(req model.UpdateModelRequest) []string {
	var out []string
	if req.Name != nil {
		out = append(out, "name")
	}
	if req.APIBaseURL != nil {
		out = append(out, "api_base_url")
	}
	if req.DefaultMaxTokens != nil {
		out = append(out, "default_max_tokens")
	}
	if req.DefaultTemperature != nil {
		out = append(out, "default_temperature")
	}
	if req.DefaultTopP != nil {
		out = append(out, "default_top_p")
	}
	if req.RateLimitPerMin != nil {
		out = append(out, "rate_limit_per_min")
	}
	if req.MaxTokensPerDay != nil {
		out = append(out, "max_tokens_per_day")
	}
	return out
}

// --- CRUD -----------------------------------------------------------------

func (h *Handler) listModels(c *gin.Context) {
	rows, err := h.store.ListModels(c.Request.Context(), h.tid(c))
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	items := make([]model.ModelResponse, 0, len(rows))
	for _, r := range rows {
		plain, ok := h.decryptForPreview(c, r)
		if !ok {
			return
		}
		items = append(items, toModelResponse(r, plain))
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

func (h *Handler) createModel(c *gin.Context) {
	var req model.CreateModelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, model.ErrInvalidRequest)
		return
	}
	if req.Name == "" || req.ModelName == "" || req.APIKey == "" {
		httperr.Respond(c, model.ErrInvalidRequest)
		return
	}
	if len(req.Name) > model.NameMaxLen || len(req.ModelName) > model.ModelNameMaxLen || len(req.APIBaseURL) > model.BaseURLMaxLen {
		httperr.Respond(c, model.ErrInvalidRequest)
		return
	}
	if _, ok := model.GetProvider(req.Provider); !ok {
		httperr.Respond(c, model.ErrInvalidProvider.WithDetail("provider", req.Provider))
		return
	}

	enc, err := h.km.EncryptAPIKey(req.APIKey)
	if err != nil {
		httperr.Respond(c, httperr.New(http.StatusInternalServerError, "model_encryption_failed", "failed to encrypt api key"))
		return
	}

	tid := h.tid(c)
	uid := h.userID(c)
	base := buildCreateParams(req, tid, uid, enc)

	// Retry once on a PK id collision.
	var row model.ModelRow
	for attempt := 0; attempt < 2; attempt++ {
		id, idErr := h.idGen()
		if idErr != nil {
			httperr.Respond(c, httperr.New(http.StatusInternalServerError, "id_gen_failed", "could not generate model id"))
			return
		}
		base.ID = model.IDPrefix + id
		row, err = h.store.CreateModel(c.Request.Context(), base)
		if err == nil {
			break
		}
		if isUniqueViolation(err) && attempt == 0 {
			continue
		}
		httperr.Respond(c, err)
		return
	}

	h.audit("add", tid, row.ID, uid, []string{"name", "provider", "model_name"})
	c.JSON(http.StatusCreated, model.CreateModelResponse{
		ID:            row.ID,
		APIKeyPreview: model.MaskAPIKey(req.APIKey),
	})
}

// buildCreateParams resolves a CreateModelRequest into a CreateModelParams,
// applying model defaults for unset numeric/toggle fields. ID is set by the
// caller (it retries on collision).
func buildCreateParams(req model.CreateModelRequest, tid, uid, enc string) model.CreateModelParams {
	maxTokens := model.DefaultMaxTokens
	if req.DefaultMaxTokens != nil {
		maxTokens = int(*req.DefaultMaxTokens)
	}
	temperature := model.DefaultTemperature
	if req.DefaultTemperature != nil {
		temperature = *req.DefaultTemperature
	}
	topP := model.DefaultTopP
	if req.DefaultTopP != nil {
		topP = *req.DefaultTopP
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	var rpm int32
	if req.RateLimitPerMin != nil {
		rpm = *req.RateLimitPerMin
	}
	var tpd int64
	if req.MaxTokensPerDay != nil {
		tpd = *req.MaxTokensPerDay
	}
	return model.CreateModelParams{
		TeamID:             tid,
		Name:               req.Name,
		Provider:           req.Provider,
		ModelName:          req.ModelName,
		APIBaseURL:         req.APIBaseURL,
		APIKeyEncrypted:    enc,
		DefaultMaxTokens:   int32(maxTokens),
		DefaultTemperature: temperature,
		DefaultTopP:        topP,
		RateLimitPerMin:    rpm,
		MaxTokensPerDay:    tpd,
		Enabled:            enabled,
		CreatedBy:          uid,
	}
}

func (h *Handler) updateModel(c *gin.Context) {
	var req model.UpdateModelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httperr.Respond(c, model.ErrInvalidRequest)
		return
	}
	if req.Provider != nil {
		httperr.Respond(c, model.ErrProviderImmutable)
		return
	}
	tid := h.tid(c)
	id := h.idParam(c)
	current, err := h.store.GetModel(c.Request.Context(), tid, id)
	if err != nil {
		httperr.Respond(c, err)
		return
	}

	patch := model.UpdateModelParams{
		Name:               req.Name,
		APIBaseURL:         req.APIBaseURL,
		DefaultMaxTokens:   req.DefaultMaxTokens,
		DefaultTemperature: req.DefaultTemperature,
		DefaultTopP:        req.DefaultTopP,
		RateLimitPerMin:    req.RateLimitPerMin,
		MaxTokensPerDay:    req.MaxTokensPerDay,
		Enabled:            req.Enabled,
	}

	// Track which fields changed for the audit log. api_key is never named;
	// a key rotation is logged as action=rotate_key with no field entry.
	fieldsChanged := changedFields(req)
	enabledChanged := req.Enabled != nil && *req.Enabled != current.Enabled

	if req.APIKey != nil && *req.APIKey != "" {
		enc, encErr := h.km.EncryptAPIKey(*req.APIKey)
		if encErr != nil {
			httperr.Respond(c, httperr.New(http.StatusInternalServerError, "model_encryption_failed", "failed to encrypt api key"))
			return
		}
		patch.APIKeyEncrypted = &enc
	}

	row, err := h.store.UpdateModel(c.Request.Context(), tid, id, patch)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	h.invalidate(id)

	uid := h.userID(c)
	h.auditUpdate(tid, id, uid, req, row.Enabled, enabledChanged, fieldsChanged)

	plain, ok := h.decryptForPreview(c, row)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, toModelResponse(row, plain))
}

func (h *Handler) deleteModel(c *gin.Context) {
	tid := h.tid(c)
	id := h.idParam(c)
	// Confirm the model exists in this team before the in-use check (a 404 is
	// more useful than a 0-count 409 for a wrong id).
	if _, err := h.store.GetModel(c.Request.Context(), tid, id); err != nil {
		httperr.Respond(c, err)
		return
	}
	count, err := h.store.CountAgentsUsingModel(c.Request.Context(), id)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	if count > 0 {
		agents, _ := h.store.ListAgentsUsingModel(c.Request.Context(), id)
		if agents == nil {
			agents = []model.AgentRef{}
		}
		httperr.Respond(c, model.ErrModelInUse.WithDetail("agent_count", count).WithDetail("agents", agents))
		return
	}
	if err := h.store.DeleteModel(c.Request.Context(), tid, id); err != nil {
		httperr.Respond(c, err)
		return
	}
	h.invalidate(id)
	h.audit("delete", tid, id, h.userID(c), nil)
	c.Status(http.StatusNoContent)
}
