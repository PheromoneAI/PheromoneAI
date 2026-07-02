package pg

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PheromoneAI/pheromoneai/internal/eval"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
)

// EvalStore implements eval.Store against the six eval_* tables (migration
// 0006) + the error_message column added by 0012. JSONB columns (steps_json,
// var_sets, eval_config, snapshot_config, input_vars, assertion_results,
// llm_judge_scores, tool_calls_json, scenario_json) are marshaled at the
// boundary to generic Go values / domain types.
type EvalStore struct {
	pool *pgxpool.Pool
	q    *gen.Queries
}

// NewEvalStore builds an EvalStore against the given pool.
func NewEvalStore(pool *pgxpool.Pool) *EvalStore {
	return &EvalStore{pool: pool, q: gen.New(pool)}
}

// Compile-time check: *EvalStore satisfies eval.Store.
var _ eval.Store = (*EvalStore)(nil)

// noRows maps a pgx.ErrNoRows to the given eval sentinel; other errors pass
// through unchanged.
func noRows(err error, sentinel error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return sentinel
	}
	return err
}

// ===========================================================================
// Scenarios

func (s *EvalStore) CreateScenario(ctx context.Context, in eval.CreateScenarioInput) (eval.ScenarioDTO, error) {
	row, err := s.q.CreateEvalScenario(ctx, gen.CreateEvalScenarioParams{
		ScenarioID:  in.ScenarioID,
		AgentID:     in.AgentID,
		Name:        in.Name,
		Description: in.Description,
		TemplateID:  ptrIfSet(in.TemplateID),
		EvalConfig:  jsonBytes(in.EvalConfig),
		VarSets:     jsonBytes(in.VarSets),
		StepsJson:   jsonBytes(in.Steps),
		CreatedBy:   in.CreatedBy,
	})
	if err != nil {
		return eval.ScenarioDTO{}, err
	}
	return scenarioDTOFromRow(row), nil
}

func (s *EvalStore) GetScenario(ctx context.Context, scenarioID string) (eval.ScenarioDTO, error) {
	row, err := s.q.GetEvalScenario(ctx, scenarioID)
	if err != nil {
		return eval.ScenarioDTO{}, noRows(err, eval.ErrScenarioNotFound)
	}
	return scenarioDTOFromRow(row), nil
}

func (s *EvalStore) GetScenarioAgentID(ctx context.Context, scenarioID string) (string, error) {
	agentID, err := s.q.GetEvalScenarioAgentID(ctx, scenarioID)
	if err != nil {
		return "", noRows(err, eval.ErrScenarioNotFound)
	}
	return agentID, nil
}

func (s *EvalStore) ListScenariosByAgent(ctx context.Context, agentID string) ([]eval.ScenarioDTO, error) {
	rows, err := s.q.ListEvalScenariosByAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	out := make([]eval.ScenarioDTO, len(rows))
	for i, r := range rows {
		out[i] = scenarioDTOFromRow(r)
	}
	return out, nil
}

func (s *EvalStore) UpdateScenario(ctx context.Context, scenarioID string, in eval.CreateScenarioInput) (eval.ScenarioDTO, error) {
	row, err := s.q.UpdateEvalScenario(ctx, gen.UpdateEvalScenarioParams{
		ScenarioID:  scenarioID,
		Name:        in.Name,
		Description: in.Description,
		EvalConfig:  jsonBytes(in.EvalConfig),
		VarSets:     jsonBytes(in.VarSets),
		StepsJson:   jsonBytes(in.Steps),
	})
	if err != nil {
		return eval.ScenarioDTO{}, noRows(err, eval.ErrScenarioNotFound)
	}
	return scenarioDTOFromRow(row), nil
}

func (s *EvalStore) DeleteScenario(ctx context.Context, scenarioID string) error {
	return s.q.SoftDeleteEvalScenario(ctx, scenarioID)
}

func (s *EvalStore) DuplicateScenario(ctx context.Context, newID, agentID, name, createdBy, sourceID string) (eval.ScenarioDTO, error) {
	row, err := s.q.DuplicateEvalScenario(ctx, gen.DuplicateEvalScenarioParams{
		ScenarioID:   newID,
		AgentID:      agentID,
		Name:         name,
		CreatedBy:    createdBy,
		ScenarioID_2: sourceID,
	})
	if err != nil {
		return eval.ScenarioDTO{}, noRows(err, eval.ErrScenarioNotFound)
	}
	return scenarioDTOFromRow(row), nil
}

func scenarioDTOFromRow(r gen.EvalScenario) eval.ScenarioDTO {
	dto := eval.ScenarioDTO{
		ScenarioID:  r.ScenarioID,
		AgentID:     r.AgentID,
		Name:        r.Name,
		Description: r.Description,
		EvalConfig:  mapFromJSON(r.EvalConfig),
		VarSets:     varSetsFromJSON(r.VarSets),
		Steps:       stepsFromJSON(r.StepsJson),
		CreatedBy:   r.CreatedBy,
		CreatedAt:   tsTime(r.CreatedAt),
		UpdatedAt:   tsTime(r.UpdatedAt),
	}
	if r.TemplateID != nil {
		dto.TemplateID = *r.TemplateID
	}
	return dto
}

// ===========================================================================
// Templates

func (s *EvalStore) ListTemplates(ctx context.Context, createdBy, category string) ([]eval.TemplateDTO, error) {
	rows, err := s.q.ListEvalTemplates(ctx, gen.ListEvalTemplatesParams{
		CreatedBy: ptrIfSet(createdBy),
		Category:  category,
	})
	if err != nil {
		return nil, err
	}
	out := make([]eval.TemplateDTO, len(rows))
	for i, r := range rows {
		out[i] = templateDTOFromRow(r)
	}
	return out, nil
}

func (s *EvalStore) GetTemplate(ctx context.Context, templateID string) (eval.TemplateDTO, error) {
	row, err := s.q.GetEvalTemplate(ctx, templateID)
	if err != nil {
		return eval.TemplateDTO{}, noRows(err, eval.ErrTemplateNotFound)
	}
	return templateDTOFromRow(row), nil
}

func (s *EvalStore) CreateTemplate(ctx context.Context, t eval.TemplateDTO) (eval.TemplateDTO, error) {
	row, err := s.q.CreateEvalTemplate(ctx, gen.CreateEvalTemplateParams{
		TemplateID:   t.TemplateID,
		Name:         t.Name,
		Description:  t.Description,
		Category:     t.Category,
		Source:       t.Source,
		CreatedBy:    ptrIfSet(t.CreatedBy),
		ScenarioJson: jsonBytes(t.ScenarioJSON),
	})
	if err != nil {
		return eval.TemplateDTO{}, err
	}
	return templateDTOFromRow(row), nil
}

func (s *EvalStore) IncrementTemplateUsage(ctx context.Context, templateID string) error {
	return s.q.IncrementEvalTemplateUsage(ctx, templateID)
}

func (s *EvalStore) DeleteTemplate(ctx context.Context, templateID string) error {
	return s.q.SoftDeleteEvalTemplate(ctx, templateID)
}

func templateDTOFromRow(r gen.EvalTemplate) eval.TemplateDTO {
	dto := eval.TemplateDTO{
		TemplateID:   r.TemplateID,
		Name:         r.Name,
		Description:  r.Description,
		Category:     r.Category,
		Source:       r.Source,
		ScenarioJSON: mapFromJSON(r.ScenarioJson),
		UsageCount:   r.UsageCount,
	}
	if r.CreatedBy != nil {
		dto.CreatedBy = *r.CreatedBy
	}
	return dto
}

// ===========================================================================
// Eval runs

func (s *EvalStore) CreateEvalRun(ctx context.Context, in eval.CreateEvalRunInput) (eval.EvalRunDTO, error) {
	row, err := s.q.CreateEvalRun(ctx, gen.CreateEvalRunParams{
		EvalRunID:      in.EvalRunID,
		ScenarioID:     in.ScenarioID,
		AgentID:        in.AgentID,
		SnapshotConfig: jsonBytes(in.SnapshotConfig),
		TotalTestCases: in.TotalTestCases,
		TotalSteps:     in.TotalSteps,
		CreatedBy:      in.CreatedBy,
	})
	if err != nil {
		return eval.EvalRunDTO{}, err
	}
	return evalRunDTOFromRow(row), nil
}

func (s *EvalStore) GetEvalRun(ctx context.Context, evalRunID string) (eval.EvalRunDTO, error) {
	row, err := s.q.GetEvalRun(ctx, evalRunID)
	if err != nil {
		return eval.EvalRunDTO{}, noRows(err, eval.ErrEvalRunNotFound)
	}
	return evalRunDTOFromRow(row), nil
}

func (s *EvalStore) GetEvalRunAgentID(ctx context.Context, evalRunID string) (string, error) {
	agentID, err := s.q.GetEvalRunAgentID(ctx, evalRunID)
	if err != nil {
		return "", noRows(err, eval.ErrEvalRunNotFound)
	}
	return agentID, nil
}

func (s *EvalStore) MarkEvalRunRunning(ctx context.Context, evalRunID string) error {
	return s.q.MarkEvalRunRunning(ctx, evalRunID)
}

func (s *EvalStore) MarkEvalRunCancelled(ctx context.Context, evalRunID, reason string) error {
	return s.q.MarkEvalRunCancelled(ctx, gen.MarkEvalRunCancelledParams{
		EvalRunID:    evalRunID,
		ErrorMessage: ptrIfSet(reason),
	})
}

func (s *EvalStore) FinalizeEvalRun(ctx context.Context, in eval.FinalizeEvalRunInput) error {
	return s.q.FinalizeEvalRun(ctx, gen.FinalizeEvalRunParams{
		EvalRunID:       in.EvalRunID,
		Status:          in.Status,
		PassedTestCases: in.PassedTestCases,
		FailedTestCases: in.FailedTestCases,
		ErrorTestCases:  in.ErrorTestCases,
		PassedSteps:     in.PassedSteps,
		FailedSteps:     in.FailedSteps,
		TotalTokens:     in.TotalTokens,
		TotalDurationMs: in.TotalDurationMs,
		AvgLatencyMs:    in.AvgLatencyMs,
		ErrorMessage:    ptrIfSet(in.ErrorMessage),
	})
}

func (s *EvalStore) ListEvalRunsByAgent(ctx context.Context, agentID, status string, limit, offset int32) ([]eval.EvalRunDTO, error) {
	rows, err := s.q.ListEvalRunsByAgent(ctx, gen.ListEvalRunsByAgentParams{
		AgentID: agentID,
		Status:  status,
		Limit:   limit,
		Offset:  offset,
	})
	if err != nil {
		return nil, err
	}
	out := make([]eval.EvalRunDTO, len(rows))
	for i, r := range rows {
		out[i] = evalRunDTOFromRow(r)
	}
	return out, nil
}

func (s *EvalStore) CountEvalRunsByAgent(ctx context.Context, agentID, status string) (int32, error) {
	n, err := s.q.CountEvalRunsByAgent(ctx, gen.CountEvalRunsByAgentParams{
		AgentID: agentID,
		Status:  status,
	})
	if err != nil {
		return 0, err
	}
	if n > 2147483647 {
		return 2147483647, nil
	}
	return int32(n), nil //nolint:gosec // G115: guarded by the MaxInt32 check above
}

func evalRunDTOFromRow(r gen.EvalRun) eval.EvalRunDTO {
	dto := eval.EvalRunDTO{
		EvalRunID:       r.EvalRunID,
		ScenarioID:      r.ScenarioID,
		AgentID:         r.AgentID,
		SnapshotConfig:  mapFromJSON(r.SnapshotConfig),
		Status:          r.Status,
		TotalTestCases:  r.TotalTestCases,
		PassedTestCases: r.PassedTestCases,
		FailedTestCases: r.FailedTestCases,
		ErrorTestCases:  r.ErrorTestCases,
		TotalSteps:      r.TotalSteps,
		PassedSteps:     r.PassedSteps,
		FailedSteps:     r.FailedSteps,
		TotalTokens:     r.TotalTokens,
		TotalDurationMs: r.TotalDurationMs,
		AvgLatencyMs:    float64(r.AvgLatencyMs),
		CreatedBy:       r.CreatedBy,
		CreatedAt:       tsTime(r.CreatedAt),
		StartedAt:       tsPtrTime(r.StartedAt),
		CompletedAt:     tsPtrTime(r.CompletedAt),
	}
	if r.ErrorMessage != nil {
		dto.ErrorMessage = *r.ErrorMessage
	}
	return dto
}

// ===========================================================================
// Eval run results (per test_case)

func (s *EvalStore) CreateEvalRunResult(ctx context.Context, resultID, evalRunID string, testIndex int32, inputVars map[string]any) (eval.RunResultDTO, error) {
	row, err := s.q.CreateEvalRunResult(ctx, gen.CreateEvalRunResultParams{
		ResultID:  resultID,
		EvalRunID: evalRunID,
		TestIndex: testIndex,
		InputVars: jsonBytes(inputVars),
	})
	if err != nil {
		return eval.RunResultDTO{}, err
	}
	return runResultDTOFromRow(row), nil
}

func (s *EvalStore) UpdateEvalRunResult(ctx context.Context, resultID, status string, totalSteps, passedSteps, failedSteps, totalTokens int32, durationMs int64, threadID string) error {
	return s.q.UpdateEvalRunResult(ctx, gen.UpdateEvalRunResultParams{
		ResultID:    resultID,
		Status:      status,
		TotalSteps:  totalSteps,
		PassedSteps: passedSteps,
		FailedSteps: failedSteps,
		TotalTokens: totalTokens,
		DurationMs:  durationMs,
		ThreadID:    ptrIfSet(threadID),
	})
}

func (s *EvalStore) GetEvalRunResults(ctx context.Context, evalRunID string) ([]eval.RunResultDTO, error) {
	rows, err := s.q.GetEvalRunResults(ctx, evalRunID)
	if err != nil {
		return nil, err
	}
	out := make([]eval.RunResultDTO, len(rows))
	for i, r := range rows {
		out[i] = runResultDTOFromRow(r)
	}
	return out, nil
}

func runResultDTOFromRow(r gen.EvalRunResult) eval.RunResultDTO {
	dto := eval.RunResultDTO{
		ResultID:    r.ResultID,
		EvalRunID:   r.EvalRunID,
		TestIndex:   r.TestIndex,
		InputVars:   mapFromJSON(r.InputVars),
		Status:      r.Status,
		TotalSteps:  r.TotalSteps,
		PassedSteps: r.PassedSteps,
		FailedSteps: r.FailedSteps,
		TotalTokens: r.TotalTokens,
		DurationMs:  r.DurationMs,
	}
	if r.ThreadID != nil {
		dto.ThreadID = *r.ThreadID
	}
	return dto
}

// ===========================================================================
// Step results (per step within a test_case)

func (s *EvalStore) CreateEvalStepResult(ctx context.Context, stepResultID, resultID string, stepOrder int32, description, userMessage string) (eval.StepResultDTO, error) {
	row, err := s.q.CreateEvalStepResult(ctx, gen.CreateEvalStepResultParams{
		StepResultID:    stepResultID,
		ResultID:        resultID,
		StepOrder:       stepOrder,
		StepDescription: description,
		UserMessage:     userMessage,
	})
	if err != nil {
		return eval.StepResultDTO{}, err
	}
	return stepResultDTOFromRow(row), nil
}

func (s *EvalStore) UpdateEvalStepResult(ctx context.Context, in eval.StepResultDTO) error {
	return s.q.UpdateEvalStepResult(ctx, gen.UpdateEvalStepResultParams{
		StepResultID:     in.StepResultID,
		Status:           in.Status,
		ToolCallsJson:    jsonBytes(in.ToolCalls),
		AiOutput:         in.AIOutput,
		InputTokens:      in.InputTokens,
		OutputTokens:     in.OutputTokens,
		TotalTokens:      in.TotalTokens,
		LatencyMs:        in.LatencyMs,
		LlmJudgeScores:   jsonBytes(in.LLMJudgeScores),
		AssertionResults: jsonBytes(in.AssertionResults),
		ErrorMessage:     ptrIfSet(in.ErrorMessage),
	})
}

func (s *EvalStore) GetEvalStepResultsByResult(ctx context.Context, resultID string) ([]eval.StepResultDTO, error) {
	rows, err := s.q.GetEvalStepResultsByResult(ctx, resultID)
	if err != nil {
		return nil, err
	}
	out := make([]eval.StepResultDTO, len(rows))
	for i, r := range rows {
		out[i] = stepResultDTOFromRow(r)
	}
	return out, nil
}

func (s *EvalStore) GetEvalStepResultsByRun(ctx context.Context, evalRunID string) ([]eval.StepResultDTO, error) {
	rows, err := s.q.GetEvalStepResultsByRun(ctx, evalRunID)
	if err != nil {
		return nil, err
	}
	out := make([]eval.StepResultDTO, len(rows))
	for i, r := range rows {
		out[i] = stepResultDTOFromRow(r)
	}
	return out, nil
}

func stepResultDTOFromRow(r gen.EvalStepResult) eval.StepResultDTO {
	dto := eval.StepResultDTO{
		StepResultID:     r.StepResultID,
		ResultID:         r.ResultID,
		StepOrder:        r.StepOrder,
		StepDescription:  r.StepDescription,
		UserMessage:      r.UserMessage,
		ToolCalls:        toolCallsFromJSON(r.ToolCallsJson),
		AIOutput:         r.AiOutput,
		InputTokens:      r.InputTokens,
		OutputTokens:     r.OutputTokens,
		TotalTokens:      r.TotalTokens,
		LatencyMs:        r.LatencyMs,
		LLMJudgeScores:   judgeScoresFromJSON(r.LlmJudgeScores),
		AssertionResults: assertionResultsFromJSON(r.AssertionResults),
		Status:           r.Status,
	}
	if r.ErrorMessage != nil {
		dto.ErrorMessage = *r.ErrorMessage
	}
	return dto
}

// ===========================================================================
// Share links

func (s *EvalStore) CreateShareLink(ctx context.Context, link eval.ShareLinkDTO) (eval.ShareLinkDTO, error) {
	row, err := s.q.CreateEvalShareLink(ctx, gen.CreateEvalShareLinkParams{
		ShareToken:      link.ShareToken,
		EvalRunID:       link.EvalRunID,
		CreatedBy:       link.CreatedBy,
		ExpiresAt:       tsFromTime(link.ExpiresAt),
		RequirePassword: link.RequirePassword,
		PasswordHash:    ptrIfSet(link.PasswordHash),
	})
	if err != nil {
		return eval.ShareLinkDTO{}, err
	}
	return shareLinkDTOFromRow(row), nil
}

func (s *EvalStore) GetShareLink(ctx context.Context, token string) (eval.ShareLinkDTO, error) {
	row, err := s.q.GetEvalShareLink(ctx, token)
	if err != nil {
		return eval.ShareLinkDTO{}, noRows(err, eval.ErrShareTokenInvalid)
	}
	return shareLinkDTOFromRow(row), nil
}

func (s *EvalStore) IncrementShareAccess(ctx context.Context, token string) error {
	return s.q.IncrementEvalShareAccess(ctx, token)
}

func shareLinkDTOFromRow(r gen.EvalShareLink) eval.ShareLinkDTO {
	dto := eval.ShareLinkDTO{
		ShareToken:      r.ShareToken,
		EvalRunID:       r.EvalRunID,
		CreatedBy:       r.CreatedBy,
		CreatedAt:       tsTime(r.CreatedAt),
		ExpiresAt:       tsTime(r.ExpiresAt),
		AccessCount:     r.AccessCount,
		RequirePassword: r.RequirePassword,
	}
	if r.PasswordHash != nil {
		dto.PasswordHash = *r.PasswordHash
	}
	return dto
}

// ===========================================================================
// JSONB decode helpers specific to eval

func varSetsFromJSON(b []byte) []map[string]any {
	if len(b) == 0 {
		return nil
	}
	var s []map[string]any
	if err := json.Unmarshal(b, &s); err != nil {
		return nil
	}
	return s
}

func stepsFromJSON(b []byte) []eval.StepDef {
	if len(b) == 0 {
		return nil
	}
	var s []eval.StepDef
	if err := json.Unmarshal(b, &s); err != nil {
		return nil
	}
	return s
}

func toolCallsFromJSON(b []byte) []eval.ToolCallEvent {
	if len(b) == 0 {
		return nil
	}
	var s []eval.ToolCallEvent
	if err := json.Unmarshal(b, &s); err != nil {
		return nil
	}
	return s
}

func judgeScoresFromJSON(b []byte) map[string]float64 {
	if len(b) == 0 {
		return nil
	}
	var m map[string]float64
	if err := json.Unmarshal(b, &m); err != nil {
		return nil
	}
	return m
}

func assertionResultsFromJSON(b []byte) []eval.AssertionResult {
	if len(b) == 0 {
		return nil
	}
	var s []eval.AssertionResult
	if err := json.Unmarshal(b, &s); err != nil {
		return nil
	}
	return s
}

// ===========================================================================
// timestamp helpers (pgtype.Timestamptz ↔ time.Time)

func tsTime(t pgtype.Timestamptz) time.Time {
	if t.Valid {
		return t.Time
	}
	return time.Time{}
}

func tsPtrTime(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	tt := t.Time
	return &tt
}

func tsFromTime(t time.Time) pgtype.Timestamptz {
	if t.IsZero() {
		return pgtype.Timestamptz{Valid: false}
	}
	return pgtype.Timestamptz{Time: t, Valid: true}
}
