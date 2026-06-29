package streambridge

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// fakeWriter records every Flush call so batcher tests can assert batching
// without a Redis connection.
type fakeWriter struct {
	mu       sync.Mutex
	flushes  []fakeFlush
	failNext error // non-nil → next Flush returns this and drops nothing
}

type fakeFlush struct {
	runID   string
	entries []batchEntry
	maxlen  int64
	ttl     time.Duration
}

func (f *fakeWriter) Flush(_ context.Context, runID string, entries []batchEntry, maxlen int64, ttl time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNext != nil {
		err := f.failNext
		f.failNext = nil
		return "", err
	}
	// Copy so later mutation of the batcher buffer does not rewrite history.
	cp := make([]batchEntry, len(entries))
	copy(cp, entries)
	f.flushes = append(f.flushes, fakeFlush{runID: runID, entries: cp, maxlen: maxlen, ttl: ttl})
	return "0-0", nil
}

func (f *fakeWriter) snapshot() []fakeFlush {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakeFlush, len(f.flushes))
	copy(out, f.flushes)
	return out
}

func newTestBatcher(t *testing.T, w *fakeWriter, opts ...BatcherOption) *EventBatcher {
	t.Helper()
	cfg := BatcherConfig{
		Window:    5 * time.Millisecond,
		MaxBuffer: 1000,
		MaxLen:    5000,
		TTL:       time.Hour,
	}
	for _, o := range opts {
		o(&cfg)
	}
	// Metrics is nil-safe; only the metric-asserting test builds a real one.
	b, err := NewEventBatcher(w, cfg, nil)
	if err != nil {
		t.Fatalf("NewEventBatcher: %v", err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

func TestBatcher_20msWindowBatches(t *testing.T) {
	w := &fakeWriter{}
	b := newTestBatcher(t, w)

	for i := 0; i < 5; i++ {
		if err := b.Add("run-A", "token", []byte("x")); err != nil {
			t.Fatalf("Add %d: %v", i, err)
		}
	}
	// Wait past the window for a flush.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if len(w.snapshot()) > 0 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	flushes := w.snapshot()
	if len(flushes) != 1 {
		t.Fatalf("expected 1 flush within window, got %d: %+v", len(flushes), flushes)
	}
	if len(flushes[0].entries) != 5 {
		t.Fatalf("flushed %d entries, want 5", len(flushes[0].entries))
	}
	if flushes[0].runID != "run-A" {
		t.Fatalf("runID = %q, want run-A", flushes[0].runID)
	}
	if flushes[0].maxlen != 5000 {
		t.Fatalf("maxlen = %v, want 5000", flushes[0].maxlen)
	}
	if flushes[0].ttl != time.Hour {
		t.Fatalf("ttl = %v, want 1h", flushes[0].ttl)
	}
}

func TestBatcher_FlushEndImmediately(t *testing.T) {
	w := &fakeWriter{}
	b := newTestBatcher(t, w)

	for i := 0; i < 3; i++ {
		_ = b.Add("run-B", "token", []byte("y"))
	}
	// FlushEnd must drain the buffered events immediately (not wait for window).
	if err := b.FlushRun("run-B"); err != nil {
		t.Fatalf("FlushRun: %v", err)
	}
	flushes := w.snapshot()
	if len(flushes) != 1 {
		t.Fatalf("expected 1 immediate flush, got %d", len(flushes))
	}
	if len(flushes[0].entries) != 3 {
		t.Fatalf("flushed %d entries, want 3", len(flushes[0].entries))
	}
}

func TestBatcher_BufferOverflowDropsOldest(t *testing.T) {
	w := &fakeWriter{}
	b := newTestBatcher(t, w, func(c *BatcherConfig) {
		c.MaxBuffer = 10 // spec min; add 15, expect 10 kept (FIFO drop 5)
		c.Window = time.Second
	})

	// Add 15 events into a 10-slot buffer. Oldest 5 dropped FIFO.
	for i := 0; i < 15; i++ {
		_ = b.Add("run-C", "token", []byte{byte('a' + i)})
	}
	if err := b.FlushRun("run-C"); err != nil {
		t.Fatalf("FlushRun: %v", err)
	}
	flushes := w.snapshot()
	if len(flushes) != 1 {
		t.Fatalf("expected 1 flush, got %d", len(flushes))
	}
	if len(flushes[0].entries) != 10 {
		t.Fatalf("after overflow kept %d entries, want 10 (FIFO drop)", len(flushes[0].entries))
	}
	// First kept entry should be 'f' (a-e dropped).
	if string(flushes[0].entries[0].Data) != "f" {
		t.Fatalf("first kept entry = %q, want 'f'", flushes[0].entries[0].Data)
	}
}

func TestBatcher_FlushFailureRetainsBuffer(t *testing.T) {
	w := &fakeWriter{failNext: errors.New("redis down")}
	b := newTestBatcher(t, w)

	_ = b.Add("run-D", "token", []byte("z"))
	if err := b.FlushRun("run-D"); err == nil {
		t.Fatal("expected flush error, got nil")
	}
	// Buffer retained: a successful retry flush should still deliver the event.
	w.failNext = nil
	if err := b.FlushRun("run-D"); err != nil {
		t.Fatalf("retry FlushRun: %v", err)
	}
	flushes := w.snapshot()
	if len(flushes) != 1 || len(flushes[0].entries) != 1 {
		t.Fatalf("expected 1 entry after retry, got %+v", flushes)
	}
}

func TestBatcher_BufferSizeMetric(t *testing.T) {
	reg := prometheus.NewRegistry()
	m, _ := NewMetrics(reg)
	w := &fakeWriter{}
	cfg := BatcherConfig{
		Window: time.Second, MaxBuffer: 1000, MaxLen: 5000, TTL: time.Hour,
	}
	b, err := NewEventBatcher(w, cfg, m)
	if err != nil {
		t.Fatalf("NewEventBatcher: %v", err)
	}
	t.Cleanup(func() { _ = b.Close() })

	_ = b.Add("run-E", "token", []byte("1"))
	_ = b.Add("run-E", "token", []byte("2"))
	_ = b.Add("run-F", "token", []byte("3"))
	// buffer_size aggregates across runs.
	if got := collectGauge(t, reg, "streambridge_buffer_size"); got != 3 {
		t.Fatalf("buffer_size = %v, want 3", got)
	}
	_ = b.FlushRun("run-E")
	if got := collectGauge(t, reg, "streambridge_buffer_size"); got != 1 {
		t.Fatalf("buffer_size after flush = %v, want 1", got)
	}
}
