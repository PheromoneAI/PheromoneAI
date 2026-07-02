package memory

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Message is the role/content pair the middleware filters from a run's input.
// It mirrors run.Message's shape but is declared here so the memory package
// does not import internal/agent/run (the runner adapts run.Message → memory.Message).
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// OnRunEndParams is the data the runner hands the middleware when a run reaches
// terminal success. UID/AgentID/ThreadID locate the context key; InputMessages
// + Output reconstruct the dialogue for the extractor; Metadata carries sandbox
// /eval/uid signals (the runner pre-extracts uid so the middleware does not
// re-decode metadata_json).
type OnRunEndParams struct {
	UID           string
	AgentID       string
	ThreadID      string
	Output        string    // final assistant text (drainIterator's captured output)
	InputMessages []Message // decoded task.Input (user + assistant pairs)
}

// Middleware is the pheromoneai-owned hook the runner calls on run success. It is
// NOT an eino callback.Handler (eino v0.9.1's adk.Runner.Run returns an
// AsyncIterator with no callback injection point); the runner invokes OnRunEnd
// directly from finishRun. Errors are best-effort: a middleware failure never
// fails the run.
type Middleware interface {
	OnRunEnd(ctx context.Context, p OnRunEndParams)
}

// MiddlewareConfig tunes the context-key TTL + debounce window. ContextTTL must
// exceed DebounceSeconds (validated at startup).
type MiddlewareConfig struct {
	ContextTTLSeconds int // memory:ctx:* key TTL (300)
	DebounceSeconds   int // ZADD score offset (30)
}

// maxMessages and maxMessageChars are the truncation guards from the spec:
// at most 10 messages, each ≤5000 chars, so a runaway dialogue does not bloat
// the Redis context key or the extraction Prompt.
const (
	maxMessages     = 10
	maxMessageChars = 5000
)

// defaultMiddleware is the production Middleware: filter → truncate →
// SET memory:ctx → ZADD memory:queue.
type defaultMiddleware struct {
	queue  Queue
	rdb    *redis.Client
	cfg    MiddlewareConfig
	logger *slog.Logger
}

// NewMiddleware builds the default Middleware. rdb is used for the memory:ctx:*
// context key; queue schedules extraction. Either nil disables the middleware
// (the runner checks nil before calling).
func NewMiddleware(queue Queue, rdb *redis.Client, cfg MiddlewareConfig, logger *slog.Logger) Middleware {
	if logger == nil {
		logger = slog.Default()
	}
	return &defaultMiddleware{queue: queue, rdb: rdb, cfg: cfg, logger: logger}
}

// OnRunEnd implements the spec's enqueue rules. It is safe to call on any
// terminal run; the runner only calls it on success, but the sandbox/eval/uid
// guards here are defense-in-depth (a future caller might invoke it earlier).
func (m *defaultMiddleware) OnRunEnd(ctx context.Context, p OnRunEndParams) {
	if m.queue == nil || m.rdb == nil {
		return
	}
	if p.UID == "" {
		m.logger.Debug("memory_skip_no_uid", "thread_id", p.ThreadID)
		return
	}
	if isEvalThread(p.ThreadID) {
		return
	}

	dialogue := buildDialogue(p.InputMessages, p.Output)
	if len(dialogue) == 0 {
		m.logger.Debug("memory_skip_empty_dialogue", "thread_id", p.ThreadID)
		return
	}

	// SET memory:ctx:{uid}:{agent_id}:{thread_id} <json> EX context_ttl.
	key := ctxKey(p.UID, p.AgentID, p.ThreadID)
	data, err := json.Marshal(dialogue)
	if err != nil {
		m.logger.Warn("memory_ctx_marshal_failed", "thread_id", p.ThreadID, "error", err)
		return
	}
	if err := m.rdb.Set(ctx, key, data, time.Duration(m.cfg.ContextTTLSeconds)*time.Second).Err(); err != nil {
		m.logger.Warn("memory_ctx_set_failed", "thread_id", p.ThreadID, "error", err)
		return
	}

	// ZADD memory:queue {now + debounce} "{uid}:{agent_id}".
	if err := m.queue.Enqueue(ctx, p.UID, p.AgentID, m.cfg.DebounceSeconds); err != nil {
		m.logger.Warn("memory_enqueue_failed", "thread_id", p.ThreadID, "error", err)
	}
}

// buildDialogue filters user + assistant messages from the input, appends the
// final assistant output, truncates to 10 messages / 5000 chars each. Tool
// messages and intermediate steps are excluded (the extractor needs the
// human-readable dialogue only).
func buildDialogue(input []Message, output string) []Message {
	var filtered []Message
	for _, msg := range input {
		if msg.Role == "user" || msg.Role == "assistant" {
			filtered = append(filtered, truncateMessage(msg))
		}
	}
	// Append the captured final assistant output if it is not already the last
	// assistant message (drainIterator may have captured a streamed chunk not in
	// the input).
	if output != "" {
		if n := len(filtered); n == 0 || filtered[n-1].Role != "assistant" || filtered[n-1].Content != output {
			filtered = append(filtered, truncateMessage(Message{Role: "assistant", Content: output}))
		}
	}
	if len(filtered) > maxMessages {
		filtered = filtered[len(filtered)-maxMessages:]
	}
	return filtered
}

// truncateMessage caps a single message's content at maxMessageChars.
func truncateMessage(msg Message) Message {
	if len(msg.Content) > maxMessageChars {
		msg.Content = msg.Content[:maxMessageChars]
	}
	return msg
}

// ctxKey formats the Redis context key: memory:ctx:{uid}:{agent_id}:{thread_id}.
func ctxKey(uid, agentID, threadID string) string {
	return "memory:ctx:" + uid + ":" + agentID + ":" + threadID
}

// isEvalThread detects eval runs by thread_id prefix (spec: thread_id starts
// with "eval-"). Eval runs must not pollute production memory.
func isEvalThread(threadID string) bool {
	return strings.HasPrefix(threadID, "eval-")
}

// ErrMiddlewareDisabled is unused sentinel kept for future explicit disabling;
// the nil-check in OnRunEnd is the current mechanism.
var ErrMiddlewareDisabled = errors.New("memory: middleware disabled")
