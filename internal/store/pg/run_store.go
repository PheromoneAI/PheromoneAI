package pg

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/agentmesh/agentmesh/internal/agent/run"
	"github.com/agentmesh/agentmesh/internal/store/pg/gen"
)

// Compile-time check that RunStore satisfies run.Store + run.CancelStore +
// run.CallbackStore.
var (
	_ run.Store         = (*RunStore)(nil)
	_ run.CancelStore   = (*RunStore)(nil)
	_ run.CallbackStore = (*RunStore)(nil)
)

// RunStore implements run.Store against the runs table. It writes pending rows
// on run creation and reads scoped by assistant_id (the agent reference column;
// no FK by design). The pool is held for future transactional use; current
// queries are single-statement.
type RunStore struct {
	pool *pgxpool.Pool
	q    *gen.Queries
}

// NewRunStore builds a RunStore over the given pool.
func NewRunStore(pool *pgxpool.Pool) *RunStore {
	return &RunStore{pool: pool, q: gen.New(pool)}
}

// CreateRun inserts a pending run row. The Creator has already resolved RunID,
// ThreadID, InputJSON, and MetadataJSON; the Store just writes. source defaults
// to run.SourceAPI ("api") when empty.
func (s *RunStore) CreateRun(ctx context.Context, in run.CreateRunInput) (run.RunResult, error) {
	source := in.Source
	if source == "" {
		source = run.SourceAPI
	}
	row, err := s.q.CreateRun(ctx, gen.CreateRunParams{
		RunID:        in.RunID,
		ThreadID:     in.ThreadID,
		AssistantID:  in.AgentID,
		Source:       source,
		Input:        in.InputJSON,
		MetadataJson: in.MetadataJSON,
	})
	if err != nil {
		return run.RunResult{}, err
	}
	return runResultFromGen(row), nil
}

// GetRun returns the run scoped by agent. pgx.ErrNoRows → run.ErrRunNotFound
// (covers both missing and cross-agent, no enumeration leak).
func (s *RunStore) GetRun(ctx context.Context, agentID, runID string) (run.RunResult, error) {
	row, err := s.q.GetRunByIDAndAgent(ctx, gen.GetRunByIDAndAgentParams{
		RunID:       runID,
		AssistantID: agentID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return run.RunResult{}, run.ErrRunNotFound
		}
		return run.RunResult{}, err
	}
	return runResultFromGen(row), nil
}

// GetRunStatus returns the bare status string for the wait poll. No rows →
// run.ErrRunNotFound (a vanished run mid-poll is treated as not found).
func (s *RunStore) GetRunStatus(ctx context.Context, agentID, runID string) (string, error) {
	status, err := s.q.GetRunStatus(ctx, gen.GetRunStatusParams{
		RunID:       runID,
		AssistantID: agentID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", run.ErrRunNotFound
		}
		return "", err
	}
	return status, nil
}

// GetRunAgentID resolves a run to its agent (assistant_id) without scope, for
// the join endpoint's RBAC check. No rows → run.ErrRunNotFound.
func (s *RunStore) GetRunAgentID(ctx context.Context, runID string) (string, error) {
	agentID, err := s.q.GetRunAgentID(ctx, runID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", run.ErrRunNotFound
		}
		return "", err
	}
	return agentID, nil
}

// runResultFromGen maps a gen.Run row to run.RunResult. Nullable timestamps
// become *time.Time only when Valid; output ([]byte) is passed through as
// json.RawMessage (nil when the DB column is NULL).
func runResultFromGen(r gen.Run) run.RunResult {
	out := run.RunResult{
		RunID:        r.RunID,
		AgentID:      r.AssistantID,
		ThreadID:     r.ThreadID,
		Status:       r.Status,
		Output:       jsonRaw(r.Output),
		InputTokens:  r.InputTokens,
		OutputTokens: r.OutputTokens,
		TotalTokens:  r.TotalTokens,
	}
	if r.StartedAt.Valid {
		t := r.StartedAt.Time
		out.StartedAt = &t
	}
	if r.CompletedAt.Valid {
		t := r.CompletedAt.Time
		out.CompletedAt = &t
	}
	if r.ErrorMessage != nil {
		out.ErrorMessage = *r.ErrorMessage
	}
	return out
}

// jsonRaw returns b as json.RawMessage, or nil when b is empty (SQL NULL). This
// makes the Output field omit from JSON when absent.
func jsonRaw(b []byte) json.RawMessage {
	if len(b) == 0 {
		return nil
	}
	return json.RawMessage(b)
}

// MarkRunInterrupted flips a pending/running run to 'interrupted' and merges
// abort_action into metadata_json. pgx.ErrNoRows (the UPDATE matched 0 rows
// because the run was already interrupted or terminal, or does not exist) maps
// to run.ErrRunNotFound — the caller then reads GetRunStatusByID to distinguish
// idempotent-interrupted (202) from terminal (409) from truly-missing (404).
func (s *RunStore) MarkRunInterrupted(ctx context.Context, runID, action string) (run.RunResult, error) {
	row, err := s.q.MarkRunInterrupted(ctx, gen.MarkRunInterruptedParams{
		RunID:       runID,
		AbortAction: action,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return run.RunResult{}, run.ErrRunNotFound
		}
		return run.RunResult{}, err
	}
	return runResultFromGen(row), nil
}

// GetRunStatusByID reads the bare status by run_id (unscoped). Used by the
// cancel path after a 0-row MarkRunInterrupted. pgx.ErrNoRows → run.ErrRunNotFound.
func (s *RunStore) GetRunStatusByID(ctx context.Context, runID string) (string, error) {
	status, err := s.q.GetRunStatusByID(ctx, runID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", run.ErrRunNotFound
		}
		return "", err
	}
	return status, nil
}

// CheckRunOwner confirms run_id belongs to agentID. pgx.ErrNoRows (no matching
// row — wrong agent or missing run) → run.ErrRunNotFound. The 1 returned by the
// query is discarded; existence is the only signal.
func (s *RunStore) CheckRunOwner(ctx context.Context, runID, agentID string) error {
	_, err := s.q.GetRunForCancelCheck(ctx, gen.GetRunForCancelCheckParams{
		RunID:       runID,
		AssistantID: agentID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return run.ErrRunNotFound
		}
		return err
	}
	return nil
}

// FindRunByToolCallID looks up a run by (thread_id, tool_call_id) within the
// given statuses for the async-callback dedup checks. pgx.ErrNoRows (no matching
// row) → run.ErrRunNotFound (the caller treats "not found" as "no inflight /
// already-processed run for this tool_call" and proceeds to insert).
func (s *RunStore) FindRunByToolCallID(ctx context.Context, threadID, toolCallID string, statuses []string) (run.CallbackRunRef, error) {
	row, err := s.q.FindRunByToolCallID(ctx, gen.FindRunByToolCallIDParams{
		ThreadID:   threadID,
		ToolCallID: toolCallID,
		Statuses:   statuses,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return run.CallbackRunRef{}, run.ErrRunNotFound
		}
		return run.CallbackRunRef{}, err
	}
	return run.CallbackRunRef{RunID: row.RunID, Status: row.Status}, nil
}

// InsertInjectRun inserts a pending inject run at elevated priority (10). The
// Creator has already generated RunID + JSONB payloads. A concurrent insert for
// the same (thread_id, tool_call_id) violates uq_runs_thread_tool_call (23505)
// → run.ErrCallbackAlreadyInflight; other errors pass through. pgx.ErrNoRows is
// not expected (RETURNING * on an INSERT), but mapped defensively.
func (s *RunStore) InsertInjectRun(ctx context.Context, in run.InjectRunInput) (run.RunResult, error) {
	row, err := s.q.InsertInjectRun(ctx, gen.InsertInjectRunParams{
		RunID:        in.RunID,
		ThreadID:     in.ThreadID,
		AssistantID:  in.AgentID,
		Input:        in.InputJSON,
		MetadataJson: in.MetadataJSON,
		Priority:     in.Priority,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
			return run.RunResult{}, run.ErrCallbackAlreadyInflight
		}
		return run.RunResult{}, err
	}
	return runResultFromGen(row), nil
}

// GetInjectRunStatus reads the bare status + output/error_message for the
// wait=true poll. pgx.ErrNoRows (the inject run vanished mid-poll) →
// run.ErrRunNotFound.
func (s *RunStore) GetInjectRunStatus(ctx context.Context, runID string) (run.InjectRunStatus, error) {
	row, err := s.q.GetInjectRunStatus(ctx, runID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return run.InjectRunStatus{}, run.ErrRunNotFound
		}
		return run.InjectRunStatus{}, err
	}
	st := run.InjectRunStatus{Status: row.Status, Output: jsonRaw(row.Output)}
	if row.ErrorMessage != nil {
		st.ErrorMessage = *row.ErrorMessage
	}
	return st, nil
}
