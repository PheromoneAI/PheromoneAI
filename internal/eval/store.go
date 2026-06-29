package eval

import (
	"context"
	"errors"
	"time"
)

// Sentinel errors for the eval store. The handler maps these to HTTP via httperr.
var (
	ErrScenarioNotFound  = errors.New("scenario_not_found")
	ErrEvalRunNotFound   = errors.New("eval_run_not_found")
	ErrTemplateNotFound  = errors.New("template_not_found")
	ErrShareTokenInvalid = errors.New("share_token_invalid")
	ErrShareTokenExpired = errors.New("share_token_expired")
	ErrSharePasswordReqd = errors.New("share_password_required")
)

// Eval status constants (mirror the 0006 CHECK constraints). eval_runs uses
// 'completed' (NOT 'success') — the worker's StatusSuccess maps to this.
const (
	RunStatusPending   = "pending"
	RunStatusRunning   = "running"
	RunStatusCompleted = "completed"
	RunStatusFailed    = "failed"
	RunStatusCancelled = "cancelled"

	ResultStatusPending = "pending"
	ResultStatusRunning = "running"
	ResultStatusPassed  = "passed"
	ResultStatusFailed  = "failed"
	ResultStatusError   = "error"
)

// ScenarioDTO is the domain view of an eval_scenarios row. JSONB columns are
// decoded to generic Go values at the store boundary.
type ScenarioDTO struct {
	ScenarioID  string           `json:"scenario_id"`
	AgentID     string           `json:"agent_id"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	TemplateID  string           `json:"template_id,omitempty"`
	EvalConfig  map[string]any   `json:"eval_config"`
	VarSets     []map[string]any `json:"var_sets"`
	Steps       []StepDef        `json:"steps"`
	CreatedBy   string           `json:"created_by"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
}

// StepDef is one step in a scenario's steps_json: a user message template (with
// {{var}} placeholders) plus the assertions to run against the step's outcome.
type StepDef struct {
	Order       int         `json:"order"`
	Description string      `json:"description"`
	UserMessage string      `json:"user_message"`
	Assertions  []Assertion `json:"assertions"`
}

// TemplateDTO is the domain view of an eval_templates row.
type TemplateDTO struct {
	TemplateID   string         `json:"template_id"`
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	Category     string         `json:"category"`
	Source       string         `json:"source"`
	CreatedBy    string         `json:"created_by,omitempty"`
	ScenarioJSON map[string]any `json:"scenario_json"`
	UsageCount   int32          `json:"usage_count"`
}

// EvalRunDTO is the domain view of an eval_runs row.
type EvalRunDTO struct {
	EvalRunID       string         `json:"eval_run_id"`
	ScenarioID      string         `json:"scenario_id"`
	AgentID         string         `json:"agent_id"`
	SnapshotConfig  map[string]any `json:"snapshot_config"`
	Status          string         `json:"status"`
	TotalTestCases  int32          `json:"total_test_cases"`
	PassedTestCases int32          `json:"passed_test_cases"`
	FailedTestCases int32          `json:"failed_test_cases"`
	ErrorTestCases  int32          `json:"error_test_cases"`
	TotalSteps      int32          `json:"total_steps"`
	PassedSteps     int32          `json:"passed_steps"`
	FailedSteps     int32          `json:"failed_steps"`
	TotalTokens     int32          `json:"total_tokens"`
	TotalDurationMs int64          `json:"total_duration_ms"`
	AvgLatencyMs    float64        `json:"avg_latency_ms"`
	StartedAt       *time.Time     `json:"started_at,omitempty"`
	CompletedAt     *time.Time     `json:"completed_at,omitempty"`
	CreatedBy       string         `json:"created_by"`
	CreatedAt       time.Time      `json:"created_at"`
	ErrorMessage    string         `json:"error_message,omitempty"`
}

// RunResultDTO is one test_case's aggregated outcome within a run.
type RunResultDTO struct {
	ResultID    string         `json:"result_id"`
	EvalRunID   string         `json:"eval_run_id"`
	TestIndex   int32          `json:"test_index"`
	InputVars   map[string]any `json:"input_vars"`
	Status      string         `json:"status"`
	TotalSteps  int32          `json:"total_steps"`
	PassedSteps int32          `json:"passed_steps"`
	FailedSteps int32          `json:"failed_steps"`
	TotalTokens int32          `json:"total_tokens"`
	DurationMs  int64          `json:"duration_ms"`
	ThreadID    string         `json:"thread_id,omitempty"`
}

// StepResultDTO is one step's observed outcome + assertion results.
type StepResultDTO struct {
	StepResultID     string             `json:"step_result_id"`
	ResultID         string             `json:"result_id"`
	StepOrder        int32              `json:"step_order"`
	StepDescription  string             `json:"step_description"`
	UserMessage      string             `json:"user_message"`
	ToolCalls        []ToolCallEvent    `json:"tool_calls"`
	AIOutput         string             `json:"ai_output"`
	InputTokens      int32              `json:"input_tokens"`
	OutputTokens     int32              `json:"output_tokens"`
	TotalTokens      int32              `json:"total_tokens"`
	LatencyMs        int64              `json:"latency_ms"`
	LLMJudgeScores   map[string]float64 `json:"llm_judge_scores"`
	AssertionResults []AssertionResult  `json:"assertion_results"`
	Status           string             `json:"status"`
	ErrorMessage     string             `json:"error_message,omitempty"`
}

// ShareLinkDTO is the domain view of an eval_share_links row.
type ShareLinkDTO struct {
	ShareToken      string    `json:"share_token"`
	EvalRunID       string    `json:"eval_run_id"`
	CreatedBy       string    `json:"created_by"`
	CreatedAt       time.Time `json:"created_at"`
	ExpiresAt       time.Time `json:"expires_at"`
	AccessCount     int32     `json:"access_count"`
	RequirePassword bool      `json:"require_password"`
	PasswordHash    string    `json:"-"`
}

// CreateScenarioInput is the write payload for a new scenario.
type CreateScenarioInput struct {
	ScenarioID  string
	AgentID     string
	Name        string
	Description string
	TemplateID  string
	EvalConfig  map[string]any
	VarSets     []map[string]any
	Steps       []StepDef
	CreatedBy   string
}

// CreateEvalRunInput is the write payload for a new eval run.
type CreateEvalRunInput struct {
	EvalRunID      string
	ScenarioID     string
	AgentID        string
	SnapshotConfig map[string]any
	TotalTestCases int32
	TotalSteps     int32
	CreatedBy      string
}

// FinalizeEvalRunInput is the aggregated outcome the Engine writes on completion.
type FinalizeEvalRunInput struct {
	EvalRunID       string
	Status          string // completed/failed
	PassedTestCases int32
	FailedTestCases int32
	ErrorTestCases  int32
	PassedSteps     int32
	FailedSteps     int32
	TotalTokens     int32
	TotalDurationMs int64
	AvgLatencyMs    float64
	ErrorMessage    string
}

// Store is the persistence surface the eval handler + engine consume. The pg
// implementation lives in internal/store/pg; tests use a fake.
type Store interface {
	// Scenarios
	CreateScenario(ctx context.Context, in CreateScenarioInput) (ScenarioDTO, error)
	GetScenario(ctx context.Context, scenarioID string) (ScenarioDTO, error)
	GetScenarioAgentID(ctx context.Context, scenarioID string) (string, error)
	ListScenariosByAgent(ctx context.Context, agentID string) ([]ScenarioDTO, error)
	UpdateScenario(ctx context.Context, scenarioID string, in CreateScenarioInput) (ScenarioDTO, error)
	DeleteScenario(ctx context.Context, scenarioID string) error
	DuplicateScenario(ctx context.Context, newID, agentID, name, createdBy, sourceID string) (ScenarioDTO, error)

	// Templates
	ListTemplates(ctx context.Context, createdBy, category string) ([]TemplateDTO, error)
	GetTemplate(ctx context.Context, templateID string) (TemplateDTO, error)
	CreateTemplate(ctx context.Context, t TemplateDTO) (TemplateDTO, error)
	IncrementTemplateUsage(ctx context.Context, templateID string) error
	DeleteTemplate(ctx context.Context, templateID string) error

	// Eval runs
	CreateEvalRun(ctx context.Context, in CreateEvalRunInput) (EvalRunDTO, error)
	GetEvalRun(ctx context.Context, evalRunID string) (EvalRunDTO, error)
	GetEvalRunAgentID(ctx context.Context, evalRunID string) (string, error)
	MarkEvalRunRunning(ctx context.Context, evalRunID string) error
	MarkEvalRunCancelled(ctx context.Context, evalRunID, reason string) error
	FinalizeEvalRun(ctx context.Context, in FinalizeEvalRunInput) error
	ListEvalRunsByAgent(ctx context.Context, agentID, status string, limit, offset int32) ([]EvalRunDTO, error)
	CountEvalRunsByAgent(ctx context.Context, agentID, status string) (int32, error)

	// Eval run results (per test_case)
	CreateEvalRunResult(ctx context.Context, resultID, evalRunID string, testIndex int32, inputVars map[string]any) (RunResultDTO, error)
	UpdateEvalRunResult(ctx context.Context, resultID, status string, totalSteps, passedSteps, failedSteps, totalTokens int32, durationMs int64, threadID string) error
	GetEvalRunResults(ctx context.Context, evalRunID string) ([]RunResultDTO, error)

	// Step results (per step within a test_case)
	CreateEvalStepResult(ctx context.Context, stepResultID, resultID string, stepOrder int32, description, userMessage string) (StepResultDTO, error)
	UpdateEvalStepResult(ctx context.Context, in StepResultDTO) error
	GetEvalStepResultsByResult(ctx context.Context, resultID string) ([]StepResultDTO, error)
	GetEvalStepResultsByRun(ctx context.Context, evalRunID string) ([]StepResultDTO, error)

	// Share links
	CreateShareLink(ctx context.Context, link ShareLinkDTO) (ShareLinkDTO, error)
	GetShareLink(ctx context.Context, token string) (ShareLinkDTO, error)
	IncrementShareAccess(ctx context.Context, token string) error
}
