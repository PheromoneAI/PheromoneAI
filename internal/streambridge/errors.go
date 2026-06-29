package streambridge

import "errors"

// Sentinel errors for the batcher/publisher/subscriber. Callers may branch on
// these to retry or surface a stable code; the gateway SSE path treats
// ErrReconnectExhausted as "close the connection".
var (
	errBatcherNoWriter  = errors.New("streambridge: batcher requires a writer")
	errBatcherBadWindow = errors.New("streambridge: batch.window_ms must be in [1, 1000]ms")
	errBatcherBadBuffer = errors.New("streambridge: batch.max_buffer must be in [10, 10000]")

	// ErrReconnectExhausted is returned (and the channel closed) when the
	// Subscriber exceeds its reconnect attempts.
	ErrReconnectExhausted = errors.New("streambridge: reconnect attempts exhausted")

	// ErrEventLogExpired is returned by Subscribe when lastEventID is non-empty
	// but the run's Stream key no longer exists (TTL expired or never created).
	// The caller (gateway SSE handler) maps this to HTTP 410 event_log_expired
	// before upgrading to SSE, so the client falls back to REST GET /runs/:rid.
	// An empty lastEventID never triggers this — it starts from "0-0".
	ErrEventLogExpired = errors.New("streambridge: event log expired")
)
