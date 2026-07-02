package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/PheromoneAI/pheromoneai/internal/a2a"
	"github.com/PheromoneAI/pheromoneai/internal/plugin"
)

// callTool implements plugin.Tool for a2a_call.
type callTool struct {
	gw      a2a.A2AGateway
	metrics a2a.Metrics
	now     func() time.Time
}

// NewCallTool builds the a2a_call tool. gw is the Gateway-call surface (HTTP +
// Redis wait); metrics records a2a_tasks_total + a2a_call_latency_seconds.
func NewCallTool(gw a2a.A2AGateway, metrics a2a.Metrics) plugin.Tool {
	if metrics == nil {
		metrics = a2a.NoopMetrics()
	}
	return &callTool{gw: gw, metrics: metrics, now: time.Now}
}

// Name is the eino tool invocation identifier.
func (t *callTool) Name() string { return "a2a_call" }

// Description is the LLM-facing summary.
func (t *callTool) Description() string {
	return "Invoke another agent (A2A) to perform a sub-task. " +
		"Parameters: agent_id (target agent, from discover_agents), message (the task), " +
		"session_id (optional, reuse a prior A2A conversation), " +
		"wait (true=synchronous, return the result; false=async, return a task_id immediately " +
		"and receive the result later as an external_event; default true), " +
		"timeout_seconds (sync wait ceiling, default 300), " +
		"webhook_url (external async callback; empty for internal agent-to-agent). " +
		"Sync returns {status, result?, error?}; async returns {task_id, status:'pending'}."
}

// Invoke runs the a2a_call. Args: agent_id (required), message (required),
// session_id?, wait (default true), timeout_seconds (default 300), webhook_url?.
// The caller identity + Service Token come from the Worker-injected context.
func (t *callTool) Invoke(ctx context.Context, args map[string]any) (any, error) {
	targetID, _ := args["agent_id"].(string)
	if targetID == "" {
		return nil, fmt.Errorf("a2a_call: agent_id is required")
	}
	message, _ := args["message"].(string)
	if message == "" {
		return nil, fmt.Errorf("a2a_call: message is required")
	}
	waitMode := true
	if w, ok := args["wait"].(bool); ok {
		waitMode = w
	}
	timeout := a2a.DefaultCallTimeout
	if ts, ok := args["timeout_seconds"]; ok {
		timeout = parseTimeout(ts, timeout)
	}
	webhookURL, _ := args["webhook_url"].(string)

	caller := a2a.CallerFromContext(ctx)
	req := a2a.SendTaskRequest{
		TargetAgentID: targetID,
		Message:       message,
		SessionID:     stringArg(args, "session_id"),
		WaitMode:      waitMode,
		WebhookURL:    webhookURL,
		ServiceToken:  a2a.ServiceTokenFromContext(ctx),
		CallerAgentID: caller.AgentID,
		CallerRunID:   a2a.CallerRunIDFromContext(ctx),
	}

	start := t.now()
	waitModeLabel := "true"
	if !waitMode {
		waitModeLabel = "false"
	}

	resp, err := t.gw.SendTask(ctx, req)
	if err != nil {
		t.metrics.TaskCompleted(caller.AgentID, targetID, waitModeLabel, "send_failed", t.now().Sub(start).Seconds())
		return nil, fmt.Errorf("a2a_call: send failed: %w", err)
	}

	// Async: return the task_id immediately; the Worker injects the result as
	// an external_event when the target run finishes.
	if !waitMode {
		t.metrics.TaskCompleted(caller.AgentID, targetID, waitModeLabel, "pending", t.now().Sub(start).Seconds())
		t.metrics.CallLatency(waitModeLabel, t.now().Sub(start).Seconds())
		return map[string]any{
			"task_id":    resp.TaskID,
			"status":     "pending",
			"session_id": resp.SessionID,
		}, nil
	}

	// Sync: wait for the target run to reach a terminal status, then fetch the
	// result. A timeout issues a cancel and returns *A2ATimeoutError.
	t.metrics.SessionActive(1)
	defer t.metrics.SessionActive(-1)

	status, werr := t.gw.WaitStatus(ctx, resp.TaskID, timeout)
	if werr != nil {
		// Timeout (or ctx cancel): cancel the target run, then surface a timeout
		// error to the LLM. Cancel is best-effort; a failure is logged via the
		// returned error chain but does not mask the timeout.
		// Cancel is best-effort; a failure is non-fatal (the target run may
		// already be terminal; the heartbeat reaper / TTL eventually clears it).
		_ = t.gw.CancelTask(ctx, resp.TaskID)
		finalStatus := "timeout"
		if status != "" {
			finalStatus = status
		}
		t.metrics.TaskCompleted(caller.AgentID, targetID, waitModeLabel, finalStatus, t.now().Sub(start).Seconds())
		t.metrics.CallLatency(waitModeLabel, t.now().Sub(start).Seconds())
		return nil, &a2a.A2ATimeoutError{TaskID: resp.TaskID}
	}

	task, gerr := t.gw.GetTask(ctx, resp.TaskID)
	if gerr != nil {
		t.metrics.TaskCompleted(caller.AgentID, targetID, waitModeLabel, "error", t.now().Sub(start).Seconds())
		t.metrics.CallLatency(waitModeLabel, t.now().Sub(start).Seconds())
		return nil, fmt.Errorf("a2a_call: get result failed: %w", gerr)
	}

	result := map[string]any{
		"task_id":    resp.TaskID,
		"status":     task.Status,
		"session_id": resp.SessionID,
	}
	if task.Status == "success" {
		result["result"] = json.RawMessage(task.Output)
	} else if task.ErrorMessage != "" {
		result["error"] = task.ErrorMessage
	}
	t.metrics.TaskCompleted(caller.AgentID, targetID, waitModeLabel, task.Status, t.now().Sub(start).Seconds())
	t.metrics.CallLatency(waitModeLabel, t.now().Sub(start).Seconds())
	return result, nil
}

// parseTimeout reads a timeout_seconds arg (int or float64) and clamps it to a
// positive Duration; falls back to def on zero/invalid.
func parseTimeout(v any, def time.Duration) time.Duration {
	switch n := v.(type) {
	case int:
		if n > 0 {
			return time.Duration(n) * time.Second
		}
	case int64:
		if n > 0 {
			return time.Duration(n) * time.Second
		}
	case float64:
		if n > 0 {
			return time.Duration(n * float64(time.Second)) //nolint:gosec // bounded by timeout ceiling
		}
	}
	return def
}
