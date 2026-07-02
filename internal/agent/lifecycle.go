// Package agent implements the Agent platform subdomain: Agent CRUD, the
// draft→published→disabled→archived lifecycle, duplicate, and import/export.
// It owns the request/response DTOs, validation, the state machine, domain
// error codes, and the Store interface that the postgres layer implements
// (interface defined at the consumer, per project convention).
package agent

import (
	"fmt"
	"net/http"

	"github.com/PheromoneAI/pheromoneai/pkg/httperr"
)

// Status constants mirror the agents.status CHECK constraint ('draft' /
// 'published' / 'disabled' / 'archived') defined in migration 0004.
const (
	StatusDraft     = "draft"
	StatusPublished = "published"
	StatusDisabled  = "disabled"
	StatusArchived  = "archived"
)

// Action constants are the lifecycle verbs exposed by the admin endpoints
// POST /api/agents/{name}/{action}.
const (
	ActionPublish = "publish"
	ActionDisable = "disable"
	ActionArchive = "archive"
	ActionRestore = "restore"
)

// Domain error codes. Each maps to a fixed HTTP status via httperr.New; detail
// fields are attached per-call (e.g. current_status / requested_action on
// invalid_status_transition) so the frontend can render actionable messages.
var (
	ErrInvalidAgentName               = httperr.New(400, "invalid_agent_name", "agent name is invalid")
	ErrToolGroupUnknown               = httperr.New(400, "tool_group_unknown", "one or more tool groups are not registered")
	ErrInvalidExportSchema            = httperr.New(400, "invalid_export_schema", "export schema_version is not supported")
	ErrInvalidRequestBody             = httperr.New(400, "invalid_body", "request body is invalid")
	ErrAgentNotFound                  = httperr.New(404, "agent_not_found", "agent not found")
	ErrAgentRoleDenied                = httperr.New(403, "agent_role_denied", "Permission denied")
	ErrAgentRoleDeniedVisibility      = httperr.New(403, "agent_role_denied_visibility", "changing visibility requires agent admin or team owner")
	ErrAgentNameTaken                 = httperr.New(409, "agent_name_taken", "an agent with this name already exists in the team")
	ErrInvalidStatusTransition        = httperr.New(409, "invalid_status_transition", "this status transition is not allowed")
	ErrSoulRequired                   = httperr.New(422, "soul_required", "agent soul is required before publishing")
	ErrModelNotAvailable              = httperr.New(422, "model_not_available", "the configured model is not available or enabled")
	ErrModelNotMatched                = httperr.New(422, "model_not_matched", "no enabled team model matches the import")
	ErrSkillNotFound                  = httperr.New(422, "skill_not_found", "one or more skills are not registered in the target team")
	ErrMCPNotFound                    = httperr.New(422, "mcp_not_found", "one or more mcp servers are not registered")
	ErrCrossTeamDuplicateNotSupported = httperr.New(http.StatusNotImplemented, "cross_team_duplicate_not_supported", "cross-team duplicate is not supported in v0.1")
)

// TransitionError carries the context of a rejected lifecycle transition so the
// handler can attach current_status / requested_action to the 409 body (spec:
// Agent 状态机非法转移). It wraps ErrInvalidStatusTransition for errors.Is.
type TransitionError struct {
	CurrentStatus   string
	RequestedAction string
}

func (e *TransitionError) Error() string {
	return fmt.Sprintf("cannot %s from %s", e.RequestedAction, e.CurrentStatus)
}

// Is makes errors.Is(e, ErrInvalidStatusTransition) true for any TransitionError.
func (e *TransitionError) Is(target error) bool {
	return target == ErrInvalidStatusTransition
}

// legalTransitions is the (from, action) → to map implementing the state
// machine (design: 状态机表达). Restoring an archived agent goes to draft — the
// caller must re-publish; there is no archived→published shortcut. Soft-deleted
// restoration is not exposed in v0.1.
var legalTransitions = map[[2]string]string{
	{StatusDraft, ActionPublish}:     StatusPublished,
	{StatusPublished, ActionDisable}: StatusDisabled,
	{StatusDisabled, ActionPublish}:  StatusPublished,
	{StatusDraft, ActionArchive}:     StatusArchived,
	{StatusPublished, ActionArchive}: StatusArchived,
	{StatusDisabled, ActionArchive}:  StatusArchived,
	{StatusArchived, ActionRestore}:  StatusDraft,
}

// CanTransition reports the target status for a lifecycle action applied to an
// agent in status from. An illegal or unknown transition returns a
// *TransitionError (errors.Is → ErrInvalidStatusTransition) carrying the
// current status and requested action for the 409 body.
func CanTransition(from, action string) (string, error) {
	to, ok := legalTransitions[[2]string{from, action}]
	if !ok {
		return "", &TransitionError{CurrentStatus: from, RequestedAction: action}
	}
	return to, nil
}
