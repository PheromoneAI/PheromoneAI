// Package streambridge is the cross-process event pipe that carries Worker
// execution events to Gateway SSE clients. Worker publishes tokens/thinking/
// tool events through a Redis Stream (durable, replayable) + Pub/Sub (instant
// wake-up); Gateway subscribes and forwards to the browser over SSE.
//
// The package owns only the transport layer. Worker calls Publisher to emit
// events during a run; Gateway (and admin sandbox/join) calls Subscriber to
// drain them. The Redis keys are:
//
//	run:{runID}:stream   — XADD target (capped at MAXLEN, TTL 1h)
//	run:{runID}:notify   — Pub/Sub wake-up channel (one PUBLISH per flush)
//	run:{runID}:cancel   — cancel Stream (XADD action=interrupt, TTL 1h)
//	run:{runID}:status   — SET "ended" EX 3600 on PublishEnd
//
// A memory backend is provided for single-process local dev only.
package streambridge

import "context"

// StreamEvent is one execution event flowing through the bridge. EntryID is the
// Redis Stream entry id ("0-3"); synthetic events (PG fallback, memory backend)
// leave it empty. Data is the raw JSON payload; SSE serialization splits it on
// newlines per the SSE spec.
type StreamEvent struct {
	EntryID   string
	EventType string
	Data      []byte
}

// Publisher emits run events. Worker holds one for the process lifetime and
// shares it across concurrent runs; the EventBatcher multiplexes per run.
//
// Publish batches a normal event (token/thinking/tool_call/...) through the 20ms
// window. PublishEnd flushes immediately and marks the run ended. PublishCancel
// XADDs the cancel signal to run:{runID}:cancel (control-plane only, never the
// event stream). PublishStatus PUBLISHes the terminal status to
// run:{runID}:status so an a2a_call synchronous waiter (SUBSCRIBEd to that
// channel) wakes the moment the run ends. Close drains buffers and releases
// Redis resources.
type Publisher interface {
	Publish(ctx context.Context, runID, eventType string, data []byte) error
	PublishEnd(ctx context.Context, runID string, endData []byte) error
	PublishCancel(ctx context.Context, runID string) error
	PublishStatus(ctx context.Context, runID, status string) error
	Close() error
}

// Subscriber drains a run's event stream. Gateway/admin call Subscribe per SSE
// connection, handing back a receive-only channel that closes when the run ends
// (end event, ctx cancel, or reconnect exhaustion). lastEventID ("0-0" when
// empty) resumes from a known point for reconnect/Last-Event-ID support.
//
// SubscribeCancel is the Worker's half of the cancel channel: it blocks until a
// cancel message arrives or ctx is cancelled, returning a channel that fires
// once. Worker checks it to interrupt a running agent.
type Subscriber interface {
	Subscribe(ctx context.Context, runID, lastEventID string) (<-chan StreamEvent, error)
	SubscribeCancel(ctx context.Context, runID string) (<-chan struct{}, error)
	Close() error
}

// RunStatusChecker is the minimal PG surface the Subscriber's 60s fallback
// needs. Declared here (consumer-side) so streambridge does not import run/pg;
// cmd mains adapt their run.Store to it.
type RunStatusChecker interface {
	GetRunStatus(ctx context.Context, agentID, runID string) (string, error)
}

// terminalStatuses are the run statuses the PG fallback treats as "run ended,
// emit a synthetic end event". Spec includes timeout (which run.IsTerminal
// excludes); kept locally to avoid importing run and to make the set explicit.
var terminalStatuses = map[string]struct{}{
	"success":   {},
	"failed":    {},
	"cancelled": {},
	"timeout":   {},
}

// Event types carried over the stream. The set is closed (≤7 values) so the
// publish_total{event_type} Prometheus label stays low-cardinality. The CHECK
// constraint on run_events.event_type (migration 0005) uses the same spellings.
const (
	EventTypeToken      = "token"
	EventTypeThinking   = "thinking"
	EventTypeToolCall   = "tool_call"
	EventTypeToolResult = "tool_result"
	EventTypeInterrupt  = "interrupt"
	EventTypeError      = "error"
	EventTypeEnd        = "end"
)

// isTerminalStatus reports whether a PG-fetched status should close the SSE
// stream with a synthetic end event.
func isTerminalStatus(status string) bool {
	_, ok := terminalStatuses[status]
	return ok
}

// streamKey / notifyChannel / cancelChannel / statusKey map a runID to its
// Redis key. Centralized so Publisher and Subscriber never disagree.
func streamKey(runID string) string     { return "run:" + runID + ":stream" }
func notifyChannel(runID string) string { return "run:" + runID + ":notify" }
func cancelChannel(runID string) string { return "run:" + runID + ":cancel" }
func statusKey(runID string) string     { return "run:" + runID + ":status" }

// statusChannel is the Pub/Sub channel an a2a_call synchronous waiter SUBSCRIBEs
// to. The Worker PUBLISHes the terminal status here in PublishStatus (distinct
// from statusKey, which is a SET key for late-read completion detection).
func statusChannel(runID string) string { return "run:" + runID + ":status" }
