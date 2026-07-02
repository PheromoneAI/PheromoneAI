package handler

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// exportAgent handles GET /api/agents/{name}/export. Returns a portable JSON
// payload (schema_version v0.1) with references by name+version (not id), and a
// Content-Disposition attachment header (spec: 导入导出协议).
func (h *Handler) exportAgent(c *gin.Context) {
	row, ok := h.loadAgent(c)
	if !ok {
		return
	}
	data, err := h.store.BuildExport(c.Request.Context(), row.AgentID)
	if err != nil {
		httperr.Respond(c, err)
		return
	}
	groups := data.ToolGroups
	if groups == nil {
		groups = []string{}
	}
	skills := make([]agent.AgentExportSkill, 0, len(data.Skills))
	for _, s := range data.Skills {
		skills = append(skills, agent.AgentExportSkill(s))
	}
	mcps := make([]agent.AgentExportMCP, 0, len(data.MCPServers))
	for _, m := range data.MCPServers {
		mcps = append(mcps, agent.AgentExportMCP(m))
	}
	exp := agent.AgentExport{
		SchemaVersion:          agent.ExportSchemaVersion,
		Name:                   data.Name,
		Soul:                   data.Soul,
		ToolGroups:             groups,
		Skills:                 skills,
		MCPServers:             mcps,
		ThinkingEnabled:        data.ThinkingEnabled,
		ReasoningEffort:        data.ReasoningEffort,
		SubagentEnabled:        data.SubagentEnabled,
		MaxConcurrentSubagents: int(data.MaxConcurrentSubagents),
		ExtraConfig:            data.ExtraConfig,
		ExportedAt:             nowRFC3339(),
	}
	if data.Model != nil {
		exp.Model = agent.AgentExportModel{Provider: data.Model.Provider, ModelName: data.Model.ModelName}
	}
	body, err := json.MarshalIndent(exp, "", "  ")
	if err != nil {
		httperr.Respond(c, httperr.New(http.StatusInternalServerError, "export_failed", "could not serialize agent export"))
		return
	}
	c.Header("Content-Disposition", `attachment; filename="agent-`+row.Name+`-export.json"`)
	c.Data(http.StatusOK, "application/json", body)
}

// importAgent handles POST /api/teams/{tid}/agents/import. Accepts a JSON body
// (raw or multipart field "file"), validates schema_version + name uniqueness +
// that every referenced skill/mcp/model exists & is enabled in the target team,
// then inserts the agent + links in one transaction (spec: 导入导出协议).
func (h *Handler) importAgent(c *gin.Context) {
	raw, ok := readImportBody(c)
	if !ok {
		return
	}
	var exp agent.AgentExport
	if err := json.Unmarshal(raw, &exp); err != nil {
		httperr.Respond(c, agent.ErrInvalidExportSchema.WithDetail("reason", "body is not valid JSON"))
		return
	}
	if exp.SchemaVersion != agent.ExportSchemaVersion {
		httperr.Respond(c, agent.ErrInvalidExportSchema.WithDetail("schema_version", exp.SchemaVersion))
		return
	}
	if err := agent.ValidateName(exp.Name); err != nil {
		httperr.Respond(c, err)
		return
	}
	tid := h.tid(c)
	uid := h.userID(c)

	skillIDs, mcpIDs, modelID, ok := h.resolveImportRefs(c, tid, exp)
	if !ok {
		return
	}

	params := buildImportParams(exp, tid, uid, modelID)

	// Retry once on a PK collision; a name clash maps to 409 agent_name_taken.
	var row agent.AgentRow
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		id, idErr := h.idGen()
		if idErr != nil {
			httperr.Respond(c, httperr.New(http.StatusInternalServerError, "id_gen_failed", "could not generate agent id"))
			return
		}
		params.AgentID = agent.AgentIDPrefix + id
		row, err = h.store.Import(c.Request.Context(), agent.ImportParams{Create: params, SkillIDs: skillIDs, MCPIIDs: mcpIDs})
		if err == nil {
			break
		}
		if isUniqueViolation(err) && attempt == 0 {
			if existing, lookupErr := h.store.GetAgentByTeamAndName(c.Request.Context(), tid, exp.Name); lookupErr == nil && existing.AgentID != "" {
				httperr.Respond(c, agent.ErrAgentNameTaken)
				return
			}
			continue
		}
		if isUniqueViolation(err) {
			httperr.Respond(c, agent.ErrAgentNameTaken)
			return
		}
		httperr.Respond(c, err)
		return
	}
	// Imported agents get a fresh admin membership + linked skills/mcp; the new
	// capability set warrants a cache invalidate so a worker loading it next
	// does not serve stale (empty) capabilities.
	h.invalidate(row.AgentID)
	respond(c, http.StatusCreated, toAgentResponse(row))
}

// resolveImportRefs resolves the export's skill / mcp / model references against
// the target team. On any unmatched reference it responds (422) and returns
// ok=false; on success returns the resolved ids.
func (h *Handler) resolveImportRefs(c *gin.Context, tid string, exp agent.AgentExport) (skillIDs, mcpIDs []string, modelID string, ok bool) {
	skillIDs, unmatchedSkills := h.resolveSkillRefs(c, exp.Skills)
	if len(unmatchedSkills) > 0 {
		httperr.Respond(c, agent.ErrSkillNotFound.WithDetail("unmatched", gin.H{"skills": unmatchedSkills}))
		return nil, nil, "", false
	}
	mcpIDs, unmatchedMCPs := h.resolveMCPRefs(c, exp.MCPServers)
	if len(unmatchedMCPs) > 0 {
		httperr.Respond(c, agent.ErrMCPNotFound.WithDetail("unmatched", gin.H{"mcp_servers": unmatchedMCPs}))
		return nil, nil, "", false
	}
	if exp.Model.Provider != "" || exp.Model.ModelName != "" {
		mid, err := h.store.ResolveTeamModelByProviderName(c.Request.Context(), tid, exp.Model.Provider, exp.Model.ModelName)
		if err != nil {
			httperr.Respond(c, agent.ErrModelNotMatched.WithDetail("unmatched", gin.H{"model": exp.Model}))
			return nil, nil, "", false
		}
		modelID = mid
	}
	return skillIDs, mcpIDs, modelID, true
}

// buildImportParams maps an export + resolved refs to create params. Imports
// land as draft + private (the operator re-publishes after review).
func buildImportParams(exp agent.AgentExport, teamID, createdBy, modelID string) agent.CreateAgentParams {
	p := agent.CreateAgentParams{
		Name:                   exp.Name,
		Soul:                   exp.Soul,
		ModelName:              modelID,
		ThinkingEnabled:        exp.ThinkingEnabled,
		ReasoningEffort:        defaultIfEmpty(exp.ReasoningEffort, agent.DefaultReasoningEffort),
		Status:                 agent.StatusDraft,
		TeamID:                 teamID,
		Visibility:             agent.VisibilityPrivate,
		SubagentEnabled:        exp.SubagentEnabled,
		MaxConcurrentSubagents: clampMaxConcurrent(exp.MaxConcurrentSubagents),
		ExtraConfig:            exp.ExtraConfig,
		CreatedBy:              createdBy,
	}
	if len(exp.ToolGroups) > 0 {
		p.ToolGroups = exp.ToolGroups
	} else {
		p.ToolGroupsAll = true
	}
	return p
}

// resolveSkillRefs maps each export skill (name) to a skill_id. Returns the ids
// and the names that did not resolve (so the caller can build the 422 body).
func (h *Handler) resolveSkillRefs(c *gin.Context, refs []agent.AgentExportSkill) ([]string, []string) {
	ids := make([]string, 0, len(refs))
	var unmatched []string
	for _, r := range refs {
		id, err := h.store.ResolveSkillByName(c.Request.Context(), r.Name)
		if err != nil {
			unmatched = append(unmatched, r.Name)
			continue
		}
		ids = append(ids, id)
	}
	return ids, unmatched
}

// resolveMCPRefs maps each export MCP (name) to an mcp_server_id.
func (h *Handler) resolveMCPRefs(c *gin.Context, refs []agent.AgentExportMCP) ([]string, []string) {
	ids := make([]string, 0, len(refs))
	var unmatched []string
	for _, r := range refs {
		id, err := h.store.ResolveMCPByName(c.Request.Context(), r.Name)
		if err != nil {
			unmatched = append(unmatched, r.Name)
			continue
		}
		ids = append(ids, id)
	}
	return ids, unmatched
}

// readImportBody reads the import JSON from either a multipart "file" field or
// the raw application/json body. On error it responds and returns ok=false.
func readImportBody(c *gin.Context) ([]byte, bool) {
	if fh, err := c.FormFile("file"); err == nil {
		f, err := fh.Open()
		if err != nil {
			httperr.Respond(c, agent.ErrInvalidRequestBody)
			return nil, false
		}
		defer func() { _ = f.Close() }()
		b, err := io.ReadAll(io.LimitReader(f, 2<<20)) // 2 MiB cap
		if err != nil {
			httperr.Respond(c, agent.ErrInvalidRequestBody)
			return nil, false
		}
		return b, true
	}
	b, err := io.ReadAll(io.LimitReader(c.Request.Body, 2<<20))
	if err != nil {
		httperr.Respond(c, agent.ErrInvalidRequestBody)
		return nil, false
	}
	return b, true
}

// defaultIfEmpty returns def when s is empty.
func defaultIfEmpty(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// nowRFC3339 returns the current time as an RFC3339 string (UTC). Kept as a
// function so tests can stub it if needed via a package-level var.
func nowRFC3339() string {
	return nowFn().UTC().Format(timeRFC3339)
}
