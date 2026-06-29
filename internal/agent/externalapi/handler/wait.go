package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/agentmesh/agentmesh/internal/agent/run"
	"github.com/agentmesh/agentmesh/pkg/httperr"
)

// RunWait handles POST /api/v1/agents/:id/runs/wait. It writes the pending run
// row, then polls runs.status every second until a terminal state or the wait
// timeout (504 run_timeout). v0.1 placeholder: Phase 6 replaces the poll with
// a Redis Pub/Sub subscribe on run:{run_id}:complete for instant wake-up.
func (h *Handler) RunWait(c *gin.Context) {
	agentID := agentID(c)
	req, ok := validateRunRequest(c)
	if !ok {
		return
	}

	res, err := h.creator.CreateRun(c.Request.Context(), run.CreateRunInput{
		AgentID:    agentID,
		ThreadID:   req.ThreadID,
		Input:      req.Input,
		Source:     run.SourceAPI,
		ClientIP:   c.ClientIP(),
		ClientUA:   c.Request.UserAgent(),
		AuthMethod: authMethod(c),
	})
	if err != nil {
		httperr.Respond(c, err)
		return
	}

	final, status := h.waitForTerminal(c.Request.Context(), agentID, res.RunID)
	switch status {
	case waitStatusTerminal:
		respond(c, http.StatusOK, runResponse{RunResult: final})
	case waitStatusTimeout:
		httperr.Respond(c, run.ErrRunTimeout.WithDetail("run_id", res.RunID))
	case waitStatusCanceled:
		// Client disconnected; ctx done. No response to write.
	case waitStatusError:
		// A poll error (run vanished or infra) is surfaced as 500 so the client
		// retries rather than caching a transient not-found.
		httperr.Respond(c, httperr.ErrInternal)
	}
}

// waitStatus is the outcome of waitForTerminal.
type waitStatus int

const (
	waitStatusTerminal waitStatus = iota // reached success/failed/cancelled
	waitStatusTimeout                    // deadline exceeded
	waitStatusCanceled                   // ctx canceled (client disconnect)
	waitStatusError                      // store error during poll
)

// waitForTerminal polls runs.status at waitPollInterval until the run reaches a
// terminal state, the deadline (waitTimeout) expires, or the context is
// canceled. On terminal it returns the full RunResult; on error it returns the
// error-bearing result for the caller to map. The poll is a pure read with no
// lock — the worker is the writer.
func (h *Handler) waitForTerminal(ctx context.Context, agentID, runID string) (run.RunResult, waitStatus) {
	deadline := time.NewTimer(h.waitTimeout)
	defer deadline.Stop()
	ticker := time.NewTimer(0) // first poll immediately
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return run.RunResult{}, waitStatusCanceled
		case <-deadline.C:
			return run.RunResult{}, waitStatusTimeout
		case <-ticker.C:
			status, err := h.store.GetRunStatus(ctx, agentID, runID)
			if err != nil {
				return run.RunResult{}, waitStatusError
			}
			if run.IsTerminal(status) {
				final, err := h.store.GetRun(ctx, agentID, runID)
				if err != nil {
					return run.RunResult{}, waitStatusError
				}
				return final, waitStatusTerminal
			}
			ticker.Reset(h.pollInterval)
		}
	}
}
