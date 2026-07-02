package worker

import (
	"context"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/model"
)

// buildEinoAgent constructs the eino ChatModelAgent from the loaded model + tools,
// wiring eino's built-in ModelRetryConfig (5xx/network backoff) per the spec's
// "500ms/1s/2s × 3" policy. The spec's hand-rolled wrapper is replaced by eino's
// retry — same behavior, framework-owned. ModelFailoverConfig is NOT wired here:
// the agents table has no fallback_model_name column (spec 9.2 references a
// field that does not exist), so fallback is deferred until that column lands.
func buildEinoAgent(ctx context.Context, ag agent.AgentRow, cm model.EinoChatModel, tools []tool.BaseTool, cfg RunnerConfig) (*adk.ChatModelAgent, error) {
	agentCfg := &adk.ChatModelAgentConfig{
		Name:        ag.Name,
		Description: ag.Description,
		Instruction: ag.Soul, // SOUL is the agent's system prompt
		Model:       cm,
		ToolsConfig: adk.ToolsConfig{
			ToolsNodeConfig: compose.ToolsNodeConfig{Tools: tools},
		},
		MaxIterations: cfg.MaxIterations,
	}
	if cfg.Retry.MaxRetries > 0 {
		agentCfg.ModelRetryConfig = buildRetryConfig(cfg.Retry)
	}
	return adk.NewChatModelAgent(ctx, agentCfg)
}

// buildRetryConfig maps the spec's retry policy (MaxRetries=3, backoffs
// 500ms/1s/2s) onto eino's ModelRetryConfig. ShouldRetry retries on any non-nil
// error except 4xx-class auth/param errors (those fail immediately — retrying a
// bad API key is pointless). BackoffFunc selects the configured delay by
// attempt index.
func buildRetryConfig(rc RetryConfig) *adk.ModelRetryConfig {
	backoffs := rc.Backoffs
	return &adk.ModelRetryConfig{
		MaxRetries: rc.MaxRetries,
		IsRetryAble: func(_ context.Context, err error) bool {
			if err == nil {
				return false
			}
			return !is4xxError(err)
		},
		BackoffFunc: func(_ context.Context, attempt int) time.Duration {
			if attempt <= 0 || attempt > len(backoffs) {
				if len(backoffs) > 0 {
					return backoffs[len(backoffs)-1]
				}
				return 500 * time.Millisecond
			}
			return backoffs[attempt-1]
		},
	}
}

// is4xxError reports whether err looks like a 4xx client error (auth/param).
// eino-ext providers surface HTTP status via wrapped errors; a 4xx is not
// retryable. This is a conservative string check (the providers do not expose a
// typed status code) — false negatives (treating a 4xx as retryable) just waste
// two retries, never correctness.
func is4xxError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	// Common 4xx markers from openai/claude/qwen eino-ext adapters.
	for _, marker := range []string{"401", "403", "400", "422", "invalid_api_key", "authentication"} {
		if contains(msg, marker) {
			return true
		}
	}
	return false
}

// contains is a tiny strings.Contains without the import (kept local so the
// error-class check stays dependency-free).
func contains(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
