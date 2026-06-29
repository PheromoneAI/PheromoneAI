package a2a

import "context"

// callerKey is the context key carrying the A2A caller identity (agent_id +
// team_id) the Worker injects when it starts an Agent run. The a2a_call /
// discover_agents tools read it to scope their queries.
type callerKey struct{}

// serviceTokenKey is the context key carrying the Service Token the Worker
// mints per run; a2a_call presents it to the Gateway as X-Service-Token.
type serviceTokenKey struct{}

// callerRunIDKey is the context key carrying the caller's run_id, so an async
// a2a_call's result can be injected back into the caller's thread.
type callerRunIDKey struct{}

// Caller is the A2A caller identity (the agent issuing a2a_call / discover).
type Caller struct {
	AgentID string
	TeamID  string
}

// WithCaller returns a ctx carrying the A2A caller identity. The Worker calls
// this in Runner.Execute before driving the eino agent, so the injected a2a
// tools can read the caller via CallerFromContext.
func WithCaller(ctx context.Context, agentID, teamID string) context.Context {
	return context.WithValue(ctx, callerKey{}, Caller{AgentID: agentID, TeamID: teamID})
}

// CallerFromContext returns the A2A caller identity, if set. Zero value when
// absent (a tool invoked outside a worker run — should not happen in prod).
func CallerFromContext(ctx context.Context) Caller {
	v, _ := ctx.Value(callerKey{}).(Caller)
	return v
}

// WithServiceToken returns a ctx carrying the per-run Service Token (the Worker
// mints one in Runner.Execute). a2a_call reads it via ServiceTokenFromContext
// to set X-Service-Token on its Gateway HTTP call.
func WithServiceToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, serviceTokenKey{}, token)
}

// ServiceTokenFromContext returns the per-run Service Token, or "" when absent.
func ServiceTokenFromContext(ctx context.Context) string {
	v, _ := ctx.Value(serviceTokenKey{}).(string)
	return v
}

// WithCallerRunID returns a ctx carrying the caller's run_id (the run issuing
// a2a_call). The async-callback path uses it to inject the result into the
// caller's thread.
func WithCallerRunID(ctx context.Context, runID string) context.Context {
	return context.WithValue(ctx, callerRunIDKey{}, runID)
}

// CallerRunIDFromContext returns the caller's run_id, or "" when absent.
func CallerRunIDFromContext(ctx context.Context) string {
	v, _ := ctx.Value(callerRunIDKey{}).(string)
	return v
}
