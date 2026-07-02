package worker

import (
	"fmt"
	"net/url"

	"github.com/PheromoneAI/pheromoneai/internal/agent/callback"
)

// defaultCallbackParamName is the tool-args key injected when an MCP server's
// callback_param_name config is empty (mcp_servers.callback_param_name is
// nullable). The MCP server reads the callback URL from this key.
const defaultCallbackParamName = "callback_url"

// BuildCallbackURL constructs the callback URL the Worker hands an MCP tool so
// the MCP server can POST its async result back. Mirrors the design.md template:
//
//	{base}/api/v1/callbacks/mcp/{threadID}/{runID}?ref_token={token}
//
// baseURL is worker.callback_base_url (the gateway's external URL). The
// ref_token is URL-encoded so a JWT's dots/padding survive query-string
// transport. Returns an error if baseURL is empty (the run is failed with
// callback_base_url_not_configured at the call site, per the spec).
func BuildCallbackURL(baseURL, threadID, runID, refToken string) (string, error) {
	if baseURL == "" {
		return "", errCallbackBaseURLNotConfigured
	}
	// Trim a trailing slash so the template does not double-slash.
	base := baseURL
	if len(base) > 0 && base[len(base)-1] == '/' {
		base = base[:len(base)-1]
	}
	return fmt.Sprintf("%s/api/v1/callbacks/mcp/%s/%s?ref_token=%s",
		base, url.PathEscape(threadID), url.PathEscape(runID), url.QueryEscape(refToken)), nil
}

// errCallbackBaseURLNotConfigured is returned when BuildCallbackURL is called
// with an empty base URL. The runner fails the run with this message so the
// spec's "callback_base_url_not_configured" error_message surfaces.
var errCallbackBaseURLNotConfigured = fmt.Errorf("callback_base_url_not_configured")

// InjectCallbackArg returns a copy of args with the callback URL injected under
// callbackParamName (falling back to defaultCallbackParamName when empty). The
// MCP server reads the URL from this key on its side. The original args map is
// not mutated.
func InjectCallbackArg(args map[string]any, callbackParamName, callbackURL string) map[string]any {
	if args == nil {
		args = map[string]any{}
	}
	out := make(map[string]any, len(args)+1)
	for k, v := range args {
		out[k] = v
	}
	name := callbackParamName
	if name == "" {
		name = defaultCallbackParamName
	}
	out[name] = callbackURL
	return out
}

// SignRefToken signs a ref_token binding the run + the about-to-be-called MCP
// tool. toolCallID may be empty when eino has not yet assigned it (the eino MCP
// tool's InvokableRun receives only the model-generated args JSON, not the
// framework-assigned tool_call_id); the Worker pre-generates one when it drives
// the callback injection. The 24h TTL is the callback.RefTokenTTL default.
func SignRefToken(s *callback.RefTokenSigner, threadID, runID, toolCallID, mcpServer, toolName string) (string, error) {
	return s.Sign(callback.RefClaims{
		ThreadID:   threadID,
		RunID:      runID,
		ToolCallID: toolCallID,
		MCPServer:  mcpServer,
		ToolName:   toolName,
	}, callback.RefTokenTTL)
}

// MCPCallbackContext is the per-run callback machinery the Worker holds when
// the eino MCP client is wired (a later proposal). Today buildTools does not
// consume it; it exists so the pure helpers above have a typed carrier and a
// unit-test target, and so the runner can be constructed nil-safe before the
// MCP client lands. Signer is nil when the worker is not in the JWT domain
// (config.worker.callback_base_url empty AND no callback_enabled tool).
type MCPCallbackContext struct {
	Signer  *callback.RefTokenSigner
	BaseURL string
}

// PrepareMCPCallback builds the per-run MCPCallbackContext from the runner's
// configured signer + base URL. The task carries the run_id/thread_id the
// callback URL will bind. Today this is a pure constructor; the MCP client
// proposal will call it in buildTools to wrap each callback-enabled MCP tool.
func PrepareMCPCallback(signer *callback.RefTokenSigner, baseURL string, task Run) MCPCallbackContext {
	_ = task // task is the binding source once buildTools consumes this
	return MCPCallbackContext{Signer: signer, BaseURL: baseURL}
}
