package callback

import (
	"encoding/json"
	"fmt"

	"github.com/PheromoneAI/pheromoneai/internal/agent/run"
)

// externalEventTag wraps the MCP server's callback result so the LLM can tell
// it apart from user input: it is a platform-injected system message carrying a
// tool's asynchronous result, not something the user typed. XML-like tags make
// the tool_call_id / tool_name / server fields structurally visible to the
// model (markdown would also work, but XML is more parseable — see design.md
// §external_event 消息形式).
const externalEventTag = "external_event"

// BuildExternalEventMessage constructs the SystemMessage the Gateway injects as
// an inject run's input when an async MCP callback arrives. The message wraps
// the MCP server's result JSON in an <external_event ...> tag carrying the
// binding fields, so the Worker's eino Resume appends it to the conversation
// history and the Agent can act on the async result.
//
// resultJSON is the raw callback body. nil/empty yields an empty body inside
// the tag (the MCP server may POST an empty result for a fire-and-forget task).
func BuildExternalEventMessage(toolCallID, toolName, mcpServer string, resultJSON json.RawMessage) run.Message {
	body := string(resultJSON)
	if body == "" {
		body = "null"
	}
	text := fmt.Sprintf(`<%s tool_call_id="%s" tool_name="%s" server="%s">
%s
</%s>`,
		externalEventTag, toolCallID, toolName, mcpServer, body, externalEventTag)
	return run.Message{
		Role:    "system",
		Content: text,
	}
}
