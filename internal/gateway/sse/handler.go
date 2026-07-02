// Package sse implements the gateway's Server-Sent-Events forwarding: it
// subscribes to a streambridge.Subscriber for one run and drains the events as
// SSE frames to the HTTP client, with a heartbeat keep-alive and graceful
// shutdown on client disconnect or run end.
//
// The three SSE entry points (external runs/stream, sandbox, join) share this
// single ServeSSE so the header/heartbeat/flush/410 behavior cannot drift
// between them. A handler does only "auth + write runs", then calls ServeSSE.
package sse

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
)

// DefaultHeartbeatGap is the SSE keep-alive cadence (spec: 15s). nginx's default
// proxy_read_timeout is 60s, so a 15s heartbeat gives two missed-heartbeat
// retries of margin before an idle proxy would close the connection.
const DefaultHeartbeatGap = 15 * time.Second

// StreamConfig describes one SSE forwarding session. InitialFrame (the pending
// event for stream/sandbox, nil for join) is written once after the SSE
// upgrade; LastEventID (from the Last-Event-ID header) drives resume.
type StreamConfig struct {
	Subscriber   streambridge.Subscriber
	RunID        string
	LastEventID  string        // empty → start from "0-0"
	HeartbeatGap time.Duration // zero → DefaultHeartbeatGap
	InitialFrame []byte        // optional first frame (pending event)
}

// ServeSSE upgrades the response to SSE, writes the optional initial frame,
// then forwards streambridge events as SSE frames until the run ends, the client
// disconnects, or the heartbeat loop fails. It returns nil on a clean close.
//
// A non-nil error means the SSE upgrade did NOT happen: Subscribe failed before
// any bytes were written (notably streambridge.ErrEventLogExpired when a
// Last-Event-ID resume target is gone). The caller checks c.Writer.Written():
// when false, it may still emit a normal JSON error (e.g. 410) ; when true, the
// stream is already closed and no further write is possible.
func ServeSSE(c *gin.Context, cfg StreamConfig) error {
	gap := cfg.HeartbeatGap
	if gap <= 0 {
		gap = DefaultHeartbeatGap
	}

	// Subscribe BEFORE writing headers: a non-empty LastEventID against a gone
	// Stream returns ErrEventLogExpired synchronously, and the caller must 410
	// before the SSE upgrade (the body would be unparseable JSON-on-SSE).
	ch, err := cfg.Subscriber.Subscribe(c.Request.Context(), cfg.RunID, cfg.LastEventID)
	if err != nil {
		return err
	}

	writeSSEHeaders(c)
	fw := newFlushWriter(c.Writer)

	if len(cfg.InitialFrame) > 0 {
		if _, werr := fw.Write(cfg.InitialFrame); werr != nil {
			return nil // client gone; nothing more to do
		}
	}

	ticker := time.NewTicker(gap)
	defer ticker.Stop()
	for {
		select {
		case <-c.Request.Context().Done():
			return nil
		case ev, ok := <-ch:
			if !ok {
				// Channel closed: end event delivered (or reconnect exhausted).
				// The end frame was already forwarded as a normal event; just
				// close the connection.
				return nil
			}
			if _, werr := fw.Write(streambridge.FormatSSEFrame(ev)); werr != nil {
				return nil // client gone
			}
		case <-ticker.C:
			if _, werr := fw.Write(streambridge.HeartbeatFrame()); werr != nil {
				return nil // heartbeat write failed → client disconnected
			}
		}
	}
}

// IsEventLogExpired reports whether err is the streambridge TTL-expiry sentinel.
// Handlers branch on this to emit HTTP 410 instead of a generic 500.
func IsEventLogExpired(err error) bool { return errors.Is(err, streambridge.ErrEventLogExpired) }

// writeSSEHeaders sets the SSE response headers and flushes the 200 status. Per
// the spec these are Content-Type / Cache-Control / Connection / X-Accel-Buffering.
func writeSSEHeaders(c *gin.Context) {
	h := c.Writer.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)
}

// flushWriter wraps an http.ResponseWriter so every Write immediately flushes.
// nginx and cloud load balancers buffer responses by default; SSE must push
// each event straight through or the client sees nothing until the buffer fills.
type flushWriter struct {
	w http.ResponseWriter
	f http.Flusher
}

// newFlushWriter wraps c.Writer. gin's ResponseWriter implements http.Flusher
// in production; a writer that does not is a programming error (panic on
// startup of the handler path, never silently drop flushes).
func newFlushWriter(w http.ResponseWriter) *flushWriter {
	f, ok := w.(http.Flusher)
	if !ok {
		panic("sse: ResponseWriter does not implement http.Flusher")
	}
	return &flushWriter{w: w, f: f}
}

func (fw *flushWriter) Write(p []byte) (int, error) {
	n, err := fw.w.Write(p)
	fw.f.Flush()
	return n, err
}
