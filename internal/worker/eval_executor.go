package worker

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/PheromoneAI/pheromoneai/internal/agent"
	"github.com/PheromoneAI/pheromoneai/internal/eval"
	"github.com/PheromoneAI/pheromoneai/internal/model"
)

// Compile-time guarantee: *Runner satisfies eval.StepExecutor. The Engine
// drives each scenario step through ExecuteStep; the Runner reuses its eino
// agent build + Run/Resume + drain logic but writes NO runs/run_events/PublishEnd
// (those are the default-runner path; eval writes eval_* tables itself).
var _ eval.StepExecutor = (*Runner)(nil)

// errEvalAgentDeleted is returned when the agent under evaluation is soft-deleted
// (eval may run draft/disabled agents, but a deleted agent has no model config).
var errEvalAgentDeleted = errors.New("eval: agent is deleted")

// ExecuteStep runs one eval step's messages against the agent and returns the
// observed outcome (AI output text, tool calls in order, token usage, latency).
// It mirrors Runner.Execute's load chain (Agent → Model → Capabilities → eino
// agent → adk.Runner → drain) but:
//   - skips the published-status check (eval may exercise draft agents, same as
//     sandbox runs) — only soft-delete blocks it;
//   - writes nothing to runs/run_events and does not PublishEnd (the Engine
//     owns eval_* persistence + the eval progress Pub/Sub channel);
//   - drains tool calls out of the event stream (the default runner's
//     drainIterator discards them; eval needs them for tool_called/sequence
//     assertions).
//
// A terminal iterator error (ev.Err or HITL interrupt) is returned as the
// ExecuteStep error; the Engine then marks the step errored and skips
// assertions. ctx cancellation propagates as the return error.
func (r *Runner) ExecuteStep(ctx context.Context, agentID, threadID string, messages []eval.EvalMessage) (eval.StepOutcome, error) {
	start := r.now()

	ag, err := r.loadEvalAgent(ctx, agentID)
	if err != nil {
		return eval.StepOutcome{}, err
	}

	cm, provider, err := r.loadEvalModel(ctx, ag)
	if err != nil {
		return eval.StepOutcome{}, err
	}

	tools, err := r.loadEvalTools(ctx, agentID)
	if err != nil {
		return eval.StepOutcome{}, err
	}

	eAgent, err := r.buildAgent(ctx, ag, cm, tools)
	if err != nil {
		return eval.StepOutcome{}, errors.New("agent_build_failed: " + err.Error())
	}

	msgs, err := evalMessagesToSchema(messages)
	if err != nil {
		return eval.StepOutcome{}, err
	}

	adkRunner := adk.NewRunner(ctx, adk.RunnerConfig{
		Agent:           eAgent,
		EnableStreaming: true,
		CheckPointStore: r.cpStore,
	})
	iter := adkRunner.Run(ctx, msgs, adk.WithCheckPointID(threadID))

	outcome, termErr := drainForEval(iter, provider, r.metrics)
	outcome.LatencyMs = r.now().Sub(start).Milliseconds()
	if termErr != nil {
		return eval.StepOutcome{}, termErr
	}
	return outcome, nil
}

// loadEvalAgent loads the agent and enforces the eval-only guard: a soft-deleted
// agent is rejected (it has no usable model config); draft/disabled are allowed
// (eval can exercise unpublished agents, like sandbox runs).
func (r *Runner) loadEvalAgent(ctx context.Context, agentID string) (agent.AgentRow, error) {
	ag, err := r.agents.GetAgentByID(ctx, agentID)
	if err != nil {
		return agent.AgentRow{}, errors.New("agent_load_failed: " + err.Error())
	}
	if ag.DeletedAt != nil {
		return agent.AgentRow{}, errEvalAgentDeleted
	}
	return ag, nil
}

// loadEvalModel loads the eino chat model for the agent. An agent with no model
// is rejected (same guard as the default runner).
func (r *Runner) loadEvalModel(ctx context.Context, ag agent.AgentRow) (model.EinoChatModel, string, error) {
	if ag.ModelName == "" {
		return nil, "", errors.New("model_unavailable: agent has no model")
	}
	cm, provider, err := r.models.LoadEinoModel(ctx, ag.ModelName)
	if err != nil {
		return nil, "", errors.New("model_unavailable: " + err.Error())
	}
	return cm, provider, nil
}

// loadEvalTools loads the agent's capabilities and flattens them to eino tools.
func (r *Runner) loadEvalTools(ctx context.Context, agentID string) ([]tool.BaseTool, error) {
	caps, err := r.plugins.LoadCapabilities(ctx, agentID)
	if err != nil {
		return nil, errors.New("capabilities_load_failed: " + err.Error())
	}
	return r.buildTools(caps), nil
}

// drainForEval consumes the eino AsyncIterator for one eval step, collecting:
//   - output: the last assistant message's text content;
//   - usage: token counts from the final message's ResponseMeta.Usage;
//   - toolCalls: every tool call observed across the stream, in order, with
//     their function arguments parsed from the JSON string eino carries.
//
// It does NOT forward events through the eventConverter (eval has no run stream
// to populate) — it only reads what the assertions need. A terminal error
// (iterator Err or HITL interrupt) is returned; ctx cancellation surfaces as
// the iterator's Err.
func drainForEval(iter *adk.AsyncIterator[*adk.AgentEvent], provider string, m *Metrics) (eval.StepOutcome, error) {
	var (
		outcome eval.StepOutcome
		termErr error
		tcIdx   int
	)
	for {
		ev, ok := iter.Next()
		if !ok {
			break
		}
		if ev.Err != nil {
			termErr = ev.Err
		}
		if ev.Action != nil && ev.Action.Interrupted != nil {
			// HITL pause — v0.1 has no resume endpoint, so treat as terminal.
			termErr = errInterrupted
		}
		if ev.Output == nil || ev.Output.MessageOutput == nil {
			continue
		}
		mv := ev.Output.MessageOutput
		if content, _ := getMessageContent(mv); content != "" && mv.Role == schema.Assistant {
			outcome.AIOutput = content
		}
		if mv.Message != nil {
			outcome.InputTokens, outcome.OutputTokens, outcome.TotalTokens = mergeUsage(mv.Message, provider, m, outcome)
			for _, tc := range mv.Message.ToolCalls {
				outcome.ToolCalls = append(outcome.ToolCalls, eval.ToolCallEvent{
					Name:  tc.Function.Name,
					Args:  parseToolCallArgs(tc.Function.Arguments),
					Index: tcIdx,
				})
				tcIdx++
			}
		}
	}
	return outcome, termErr
}

// mergeUsage extracts token counts from a message's ResponseMeta.Usage and
// returns the latest non-zero counts. eino populates Usage on the terminal
// assistant message; intermediate tool messages carry none, so "latest non-zero"
// is effectively "the terminal message's usage". extractUsage also records the
// llm_tokens_total metric side-effect; we reuse it to avoid duplicating the
// clamp/metric logic.
func mergeUsage(msg *schema.Message, provider string, m *Metrics, cur eval.StepOutcome) (int32, int32, int32) {
	u := extractUsage(msg, provider, m)
	in, out, tot := cur.InputTokens, cur.OutputTokens, cur.TotalTokens
	if u.input > 0 {
		in = u.input
	}
	if u.output > 0 {
		out = u.output
	}
	if u.total > 0 {
		tot = u.total
	}
	return in, out, tot
}

// parseToolCallArgs unmarshals a tool call's function arguments (a JSON string
// from eino) into a map. An empty/unparseable arguments string yields nil (the
// assertion engine treats a nil Args map as "no args recorded").
func parseToolCallArgs(arguments string) map[string]any {
	if arguments == "" {
		return nil
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(arguments), &args); err != nil {
		return nil
	}
	return args
}

// evalMessagesToSchema converts the eval-package EvalMessage slice (role/content)
// into eino schema.Messages. Roles map 1:1 to schema.RoleType; an unknown role
// is an error (the Engine only emits user/assistant/system, but a malformed
// scenario would surface here rather than silently mis-role a message).
func evalMessagesToSchema(messages []eval.EvalMessage) ([]*schema.Message, error) {
	if len(messages) == 0 {
		return nil, errors.New("eval: no messages")
	}
	out := make([]*schema.Message, 0, len(messages))
	for _, m := range messages {
		role, err := evalRoleToSchema(m.Role)
		if err != nil {
			return nil, err
		}
		out = append(out, &schema.Message{Role: role, Content: m.Content})
	}
	return out, nil
}

// evalRoleToSchema maps an eval message role string to eino's schema.RoleType.
func evalRoleToSchema(role string) (schema.RoleType, error) {
	switch role {
	case "user":
		return schema.User, nil
	case "assistant":
		return schema.Assistant, nil
	case "system":
		return schema.System, nil
	default:
		return "", errors.New("eval: unknown message role: " + role)
	}
}
