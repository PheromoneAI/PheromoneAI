package a2a

import (
	"encoding/json"
	"fmt"

	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
)

// a2aResultTag wraps an async A2A call's result so the LLM can tell it apart
// from user input: it is a platform-injected system message carrying another
// agent's asynchronous result, not something the user typed. Mirrors the MCP
// external_event tag (callback.BuildExternalEventMessage) but carries the A2A
// binding fields (task_id/agent_id/status/result/error/session_id).
const a2aResultTag = "external_event"

// a2aResultPayload is the JSON body inside the <external_event type="a2a_result">
// tag. result is the raw target-run output (omitted when nil); error carries the
// failure message (only when status=failed).
type a2aResultPayload struct {
	TaskID    string          `json:"task_id"`
	AgentID   string          `json:"agent_id"`
	Status    string          `json:"status"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     string          `json:"error,omitempty"`
	SessionID string          `json:"session_id"`
}

// BuildA2AResultMessage constructs the SystemMessage the Worker injects as an
// inject run's input when an async A2A call (wait_mode=false) finishes. The
// message wraps the target run's output in an <external_event type="a2a_result">
// tag carrying the binding fields, so the caller's eino Resume appends it to the
// conversation and the caller Agent can act on the async result.
//
// result is the target run's output JSONB (nil for failed/cancelled). errMsg is
// the failure message (only meaningful when status=failed). The caller Worker
// writes the inject run via run.CallbackStore.InsertInjectRun with
// metadata.source="a2a_callback".
func BuildA2AResultMessage(taskID, agentID, status string, result json.RawMessage, errMsg, sessionID string) run.Message {
	payload := a2aResultPayload{
		TaskID:    taskID,
		AgentID:   agentID,
		Status:    status,
		Result:    result,
		Error:     errMsg,
		SessionID: sessionID,
	}
	body, _ := json.Marshal(payload)
	text := fmt.Sprintf(`<%s type="a2a_result">
%s
</%s>`, a2aResultTag, string(body), a2aResultTag)
	return run.Message{
		Role:    "system",
		Content: text,
	}
}
