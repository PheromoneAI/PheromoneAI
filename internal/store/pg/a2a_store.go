package pg

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/PheromoneAI/pheromoneai/internal/a2a"
	"github.com/PheromoneAI/pheromoneai/internal/store/pg/gen"
)

// Compile-time checks: *AgentStore satisfies the a2a card/discover surfaces,
// and *RunStore satisfies the a2a run surface.
var (
	_ a2a.CardStore         = (*AgentStore)(nil)
	_ a2a.CardEndpointStore = (*AgentStore)(nil)
	_ a2a.DiscoverStore     = (*AgentStore)(nil)
	_ a2a.A2ARunStore       = (*RunStore)(nil)
)

// ListAgentSkills returns the agent's enabled skills as a2a.SkillRef (name +
// description) for Agent Card construction. Reuses ListEnabledSkillsForAgent
// (the loader's query) so the card reflects exactly what the Worker loads.
func (s *AgentStore) ListAgentSkills(ctx context.Context, agentID string) ([]a2a.SkillRef, error) {
	rows, err := s.q.ListEnabledSkillsForAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	out := make([]a2a.SkillRef, 0, len(rows))
	for _, r := range rows {
		out = append(out, a2a.SkillRef{Name: r.Name, Description: r.Description})
	}
	return out, nil
}

// UpdateAgentCard writes the rebuilt Agent Card JSONB to agents.agent_card.
// Called by the publish / PATCH handlers after a2a.MaybeRebuildAgentCard.
func (s *AgentStore) UpdateAgentCard(ctx context.Context, agentID string, card json.RawMessage) error {
	return s.q.UpdateAgentCard(ctx, gen.UpdateAgentCardParams{
		AgentID:   agentID,
		AgentCard: card,
	})
}

// GetAgentForCard reads the .well-known endpoint's view: the card JSONB +
// visibility/team/status + soft-delete marker. pgx.ErrNoRows (no such agent)
// maps to a2a.ErrA2ATargetNotFound.
func (s *AgentStore) GetAgentForCard(ctx context.Context, agentID string) (a2a.AgentCardRow, error) {
	row, err := s.q.GetAgentForCard(ctx, agentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return a2a.AgentCardRow{}, a2a.ErrA2ATargetNotFound
		}
		return a2a.AgentCardRow{}, err
	}
	out := a2a.AgentCardRow{
		AgentID:    row.AgentID,
		Card:       jsonRaw(row.AgentCard),
		Visibility: row.Visibility,
		TeamID:     row.TeamID,
		Status:     row.Status,
	}
	if row.DeletedAt.Valid {
		ts := row.DeletedAt.Time.Format("2006-01-02T15:04:05Z07:00")
		out.DeletedAt = &ts
	}
	return out, nil
}

// DiscoverAgents runs the visibility-filtered catalog query for the
// discover_agents tool + GET /a2a/agents. Returns up to 50 agents.
func (s *AgentStore) DiscoverAgents(ctx context.Context, f a2a.DiscoverFilter) ([]a2a.DiscoveredAgent, error) {
	rows, err := s.q.DiscoverAgents(ctx, gen.DiscoverAgentsParams{
		CallerAgentID: f.CallerAgentID,
		CallerTeamID:  f.CallerTeamID,
		Skill:         f.Skill,
		Keyword:       f.Keyword,
	})
	if err != nil {
		return nil, err
	}
	out := make([]a2a.DiscoveredAgent, 0, len(rows))
	for _, r := range rows {
		out = append(out, a2a.DiscoveredAgent{
			AgentID: r.AgentID,
			Name:    r.Name,
			Label:   r.Description,
			Card:    jsonRaw(r.AgentCard),
		})
	}
	return out, nil
}

// CreateA2ARun inserts a pending A2A run carrying the caller binding columns.
// Empty CallerAgentID / CallerRunID are stored as NULL (a direct user call has
// no caller agent). Returns the inserted row projected to a2a.A2ATask.
func (s *RunStore) CreateA2ARun(ctx context.Context, in a2a.A2ATaskInput) (a2a.A2ATask, error) {
	row, err := s.q.CreateA2ARun(ctx, gen.CreateA2ARunParams{
		RunID:         in.RunID,
		ThreadID:      in.ThreadID,
		AssistantID:   in.TargetAgentID,
		Input:         in.Input,
		MetadataJson:  in.MetadataJSON,
		CallerAgentID: strPtrIf(in.CallerAgentID),
		CallerRunID:   strPtrIf(in.CallerRunID),
		A2aSessionID:  strPtrIf(in.SessionID),
		A2aWaitMode:   &in.WaitMode,
	})
	if err != nil {
		return a2a.A2ATask{}, err
	}
	return a2a.A2ATask{
		RunID:   row.RunID,
		Status:  row.Status,
		AgentID: row.AssistantID,
	}, nil
}

// GetA2ATask reads a run scoped by the caller agent (tasks/get). pgx.ErrNoRows
// (wrong caller or missing run) maps to a2a.ErrA2ATargetNotFound. When
// callerAgentID is empty (a direct user JWT), the caller ownership is enforced
// by the handler via the join-style RBAC path BEFORE this call, so passing an
// empty caller here would match any row — the handler must NOT call this with
// an empty caller for a user-scoped read.
func (s *RunStore) GetA2ATask(ctx context.Context, runID, callerAgentID string) (a2a.A2ATask, error) {
	row, err := s.q.GetA2ATask(ctx, gen.GetA2ATaskParams{
		RunID:         runID,
		CallerAgentID: strPtrIf(callerAgentID),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return a2a.A2ATask{}, a2a.ErrA2ATargetNotFound
		}
		return a2a.A2ATask{}, err
	}
	out := a2a.A2ATask{
		RunID:   row.RunID,
		Status:  row.Status,
		Output:  jsonRaw(row.Output),
		AgentID: row.AssistantID,
	}
	if row.ErrorMessage != nil {
		out.ErrorMessage = *row.ErrorMessage
	}
	return out, nil
}

// FindCallerRun resolves a caller_run_id to its thread_id + agent_id for the
// async-callback inject path. Returns (zero, false, nil) when the caller run
// vanished (the Worker skips the callback with a WARN).
func (s *RunStore) FindCallerRun(ctx context.Context, callerRunID string) (a2a.CallerRun, bool, error) {
	row, err := s.q.FindCallerRun(ctx, callerRunID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return a2a.CallerRun{}, false, nil
		}
		return a2a.CallerRun{}, false, err
	}
	return a2a.CallerRun{ThreadID: row.ThreadID, AgentID: row.AssistantID}, true, nil
}

// FindA2ASession checks whether the caller already owns a run in the given
// a2a_session_id (same-caller-only reuse rule). Returns the prior thread_id +
// found=true on a hit; found=false when no prior run (the handler generates a
// fresh session). The query keys on (a2a_session_id, caller_agent_id).
func (s *RunStore) FindA2ASession(ctx context.Context, sessionID, callerAgentID string) (string, bool, error) {
	threadID, err := s.q.FindA2ASession(ctx, gen.FindA2ASessionParams{
		A2aSessionID:  strPtrIf(sessionID),
		CallerAgentID: strPtrIf(callerAgentID),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", false, nil
		}
		return "", false, err
	}
	return threadID, true, nil
}

// strPtrIf returns a *string of s when s is non-empty, nil otherwise. Used for
// the nullable A2A caller columns (caller_agent_id/caller_run_id/a2a_session_id).
func strPtrIf(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
