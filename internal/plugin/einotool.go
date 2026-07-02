package plugin

import (
	"context"
	"encoding/json"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// einoTool adapts an pheromoneai plugin.Tool to eino's tool.InvokableTool so the
// worker's adk agent can call built-in (web/file) tools. eino's ToolsNode calls
// InvokableRun with the model's tool-call arguments as a JSON string; the
// adapter decodes them into the map[string]any the pheromoneai Tool.Invoke
// expects, calls Invoke, and re-encodes the result as a JSON string for the
// model.
//
// Parameter schema is intentionally nil: pheromoneai Tools accept a free-form
// args map and document their parameters in the description (the model infers
// the shape from the description). A later proposal can add per-tool JSON
// schema metadata and wire it via schema.NewParamsOneOfByParams.
type einoTool struct {
	inner Tool
}

// Compile-time check: einoTool is an eino InvokableTool.
var _ tool.InvokableTool = (*einoTool)(nil)

// NewEinoTool wraps an pheromoneai Tool as an eino InvokableTool. The caller
// (the worker runner) builds one per ToolGroup tool and hands the slice to
// adk.ToolsConfig.Tools.
func NewEinoTool(t Tool) tool.InvokableTool {
	return &einoTool{inner: t}
}

// NewEinoTools wraps a slice of pheromoneai Tools as eino InvokableTools.
func NewEinoTools(ts []Tool) []tool.BaseTool {
	out := make([]tool.BaseTool, 0, len(ts))
	for _, t := range ts {
		out = append(out, NewEinoTool(t))
	}
	return out
}

// Info returns the eino ToolInfo (name + description). ParamsOneOf is nil — see
// the package doc on parameter schema.
func (e *einoTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: e.inner.Name(),
		Desc: e.inner.Description(),
	}, nil
}

// InvokableRun decodes the JSON arguments, calls the pheromoneai Tool, and returns
// the result as a JSON string. A Tool error is returned as the error — eino's
// ReAct loop treats a tool error as a tool_result with is_error (the runner does
// NOT fail the run on a tool error, per the design).
func (e *einoTool) InvokableRun(ctx context.Context, argumentsInJSON string, _ ...tool.Option) (string, error) {
	args := map[string]any{}
	if argumentsInJSON != "" {
		if err := json.Unmarshal([]byte(argumentsInJSON), &args); err != nil {
			// A malformed tool-call argument is the model's fault, not a run
			// failure: hand the decode error back to the model as the tool
			// result so it can retry with valid JSON. Returns nil error
			// deliberately (tool errors do not fail the run).
			return errorResultJSON(e.inner.Name(), "invalid_arguments: "+err.Error()), nil //nolint:nilerr // intentional: tool error → tool_result, not run failure
		}
	}
	result, err := e.inner.Invoke(ctx, args)
	if err != nil {
		// Tool error → is_error tool_result (not a run failure). eino wraps this
		// into a tool message; the LLM decides whether to retry or apologize.
		// Returns nil error deliberately (tool errors do not fail the run).
		return errorResultJSON(e.inner.Name(), err.Error()), nil //nolint:nilerr // intentional: tool error → tool_result, not run failure
	}
	payload, err := json.Marshal(result)
	if err != nil {
		return errorResultJSON(e.inner.Name(), "result_marshal: "+err.Error()), nil //nolint:nilerr // intentional: marshal failure → tool_result, not run failure
	}
	return string(payload), nil
}

// errorResultJSON renders a tool-error result the model can read: an is_error
// flag plus the error text. Kept as a JSON object (not bare text) so the SSE
// tool_result event shape is uniform across success/error.
func errorResultJSON(toolName, errMsg string) string {
	b, _ := json.Marshal(map[string]any{
		"is_error": true,
		"error":    errMsg,
		"tool":     toolName,
	})
	return string(b)
}
