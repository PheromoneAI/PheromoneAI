package sse

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
)

func init() { gin.SetMode(gin.TestMode) }

// newContext builds a gin.Context backed by a ResponseRecorder and a cancelable
// request context (so ServeSSE's ctx.Done() path is exercisable).
func newContext(t *testing.T) (*gin.Context, *httptest.ResponseRecorder, context.Context, context.CancelFunc) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	ctx, cancel := context.WithCancel(context.Background())
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
	return c, w, ctx, cancel
}

// TestServeSSE_ForwardsEventsAndEnd verifies the happy path: an InitialFrame is
// written, then real events forwarded as SSE frames, and the connection closes
// after the end event.
func TestServeSSE_ForwardsEventsAndEnd(t *testing.T) {
	mb := streambridge.NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })

	ctx := context.Background()
	if err := mb.Publish(ctx, "run-1", streambridge.EventTypeToken, []byte(`{"delta":"hi"}`)); err != nil {
		t.Fatal(err)
	}
	if err := mb.PublishEnd(ctx, "run-1", []byte(`{"status":"success"}`)); err != nil {
		t.Fatal(err)
	}

	c, w, _, cancel := newContext(t)
	defer cancel()
	pending := []byte("event: pending\ndata: {\"run_id\":\"run-1\"}\n\n")
	err := ServeSSE(c, StreamConfig{
		Subscriber:   mb,
		RunID:        "run-1",
		InitialFrame: pending,
		HeartbeatGap: time.Hour, // disable heartbeat for this test
	})
	if err != nil {
		t.Fatalf("ServeSSE: %v", err)
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	if w.Header().Get("X-Accel-Buffering") != "no" {
		t.Errorf("X-Accel-Buffering missing")
	}
	body := w.Body.String()
	if !strings.Contains(body, "event: pending") {
		t.Errorf("body missing initial pending frame:\n%s", body)
	}
	if !strings.Contains(body, "event: token") || !strings.Contains(body, `{"delta":"hi"}`) {
		t.Errorf("body missing forwarded token event:\n%s", body)
	}
	if !strings.Contains(body, "event: end") {
		t.Errorf("body missing end event:\n%s", body)
	}
}

// TestServeSSE_Heartbeat verifies the heartbeat comment line is emitted while
// waiting for events. ServeSSE runs in a goroutine; we let one heartbeat tick,
// end the run, then read the body only after ServeSSE returns (no concurrent
// access to the recorder).
func TestServeSSE_Heartbeat(t *testing.T) {
	mb := streambridge.NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })

	c, w, _, cancel := newContext(t)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- ServeSSE(c, StreamConfig{
			Subscriber:   mb,
			RunID:        "run-hb",
			HeartbeatGap: 20 * time.Millisecond,
		})
	}()

	// Give the ticker time to fire at least one heartbeat before ending the run.
	time.Sleep(60 * time.Millisecond)
	if err := mb.PublishEnd(context.Background(), "run-hb", []byte(`{"status":"success"}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("ServeSSE did not return after end")
	}
	if !strings.Contains(w.Body.String(), ": heartbeat") {
		t.Errorf("body missing heartbeat:\n%s", w.Body.String())
	}
}

// TestServeSSE_ClientDisconnect verifies ctx cancellation tears the loop down
// promptly (no leaked goroutine, no further writes).
func TestServeSSE_ClientDisconnect(t *testing.T) {
	mb := streambridge.NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })

	c, _, _, cancel := newContext(t)
	done := make(chan error, 1)
	go func() {
		done <- ServeSSE(c, StreamConfig{
			Subscriber:   mb,
			RunID:        "run-disc",
			HeartbeatGap: time.Hour,
		})
	}()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("ServeSSE on ctx cancel = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("ServeSSE did not return on ctx cancel")
	}
}

// TestServeSSE_EventLogExpired verifies a non-empty lastEventID against a
// missing Stream returns ErrEventLogExpired WITHOUT writing SSE headers (so the
// handler can still emit a 410 JSON body).
func TestServeSSE_EventLogExpired(t *testing.T) {
	mb := streambridge.NewMemoryBackend()
	t.Cleanup(func() { _ = mb.Close() })

	c, w, _, cancel := newContext(t)
	defer cancel()
	err := ServeSSE(c, StreamConfig{
		Subscriber:   mb,
		RunID:        "run-expired",
		LastEventID:  "0-5",
		HeartbeatGap: time.Hour,
	})
	if !errors.Is(err, streambridge.ErrEventLogExpired) {
		t.Fatalf("ServeSSE expired = %v, want ErrEventLogExpired", err)
	}
	// No SSE upgrade must have happened: the handler still owns a pristine
	// ResponseWriter so it can emit a 410 JSON body.
	if ct := w.Header().Get("Content-Type"); ct == "text/event-stream" {
		t.Errorf("SSE headers set on 410 path; handler can no longer emit JSON; body=%s", w.Body.String())
	}
	if w.Body.Len() != 0 {
		t.Errorf("body written on 410 path; body=%s", w.Body.String())
	}
}
