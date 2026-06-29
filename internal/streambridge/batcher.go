package streambridge

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// batchEntry is one buffered event awaiting a flush.
type batchEntry struct {
	EventType string
	Data      []byte
}

// streamWriter is the Redis surface the batcher needs to flush a run's batched
// events. Declared here (consumer-side) so the batcher is unit-testable with a
// fake and so RedisPublisher composes it without the batcher importing go-redis.
type streamWriter interface {
	// Flush writes entries to run:{runID}:stream via a pipeline (XADD * N +
	// PUBLISH + EXPIRE) and returns the last entry id, or an error to retain
	// the buffer for retry.
	Flush(ctx context.Context, runID string, entries []batchEntry, maxlen int64, ttl time.Duration) (string, error)
}

// BatcherConfig tunes the EventBatcher. Zero values are invalid; NewEventBatcher
// validates ranges (window ∈ [1ms, 1s], maxBuffer ∈ [10, 10000]).
type BatcherConfig struct {
	Window    time.Duration // 20ms default; flush trigger
	MaxBuffer int           // 1000 default; FIFO drop above this
	MaxLen    int64         // XADD MAXLEN ~ N (approximate trim)
	TTL       time.Duration // EXPIRE per XADD (stream retention)
}

// BatcherOption mutates BatcherConfig (functional-options style).
type BatcherOption func(*BatcherConfig)

// WithBatcherWindow overrides the flush window.
func WithBatcherWindow(d time.Duration) BatcherOption {
	return func(c *BatcherConfig) { c.Window = d }
}

// EventBatcher aggregates Publish calls per runID behind a short window and
// flushes them through a single Redis pipeline. One batcher is shared across
// all concurrent runs in a Worker process; each runID gets its own bucket
// (entries + timer) so runs never block each other.
//
// A single mutex guards both the bucket map and every bucket's entries. The
// critical sections are tiny (append / slice copy / length read), and the
// expensive work (the Redis pipeline) happens outside the lock, so the global
// lock is not a contention point at the spec's 50-100 concurrent-run scale.
// Keeping one lock (rather than per-bucket locks) avoids a lock-ordering
// deadlock between the map lock and the per-bucket lock on the buffer-size
// aggregation.
type EventBatcher struct {
	writer  streamWriter
	cfg     BatcherConfig
	metrics *Metrics
	logger  *slog.Logger

	mu      sync.Mutex
	buckets map[string]*bucket
}

type bucket struct {
	runID   string
	entries []batchEntry
	timer   *time.Timer
}

// NewEventBatcher builds a batcher. writer may be nil when the caller intends
// to set it later via SetWriter (the RedisPublisher does this to break a
// construction cycle — the publisher is its own batcher's writer). metrics may
// be nil (nil-safe). The logger defaults to slog.Default().
func NewEventBatcher(writer streamWriter, cfg BatcherConfig, metrics *Metrics) (*EventBatcher, error) {
	if cfg.Window < time.Millisecond || cfg.Window > time.Second {
		return nil, errBatcherBadWindow
	}
	if cfg.MaxBuffer < 10 || cfg.MaxBuffer > 10000 {
		return nil, errBatcherBadBuffer
	}
	return &EventBatcher{
		writer:  writer,
		cfg:     cfg,
		metrics: metrics,
		logger:  slog.Default(),
		buckets: make(map[string]*bucket),
	}, nil
}

// SetWriter wires the Redis writer after construction. RedisPublisher uses this
// to make itself its batcher's writer without a constructor cycle.
func (b *EventBatcher) SetWriter(w streamWriter) {
	b.mu.Lock()
	b.writer = w
	b.mu.Unlock()
}

// Add buffers an event for runID. It never blocks on Redis; overflow drops the
// oldest entry (FIFO) with a warning. The per-run timer is armed on the first
// event of a window so a quiet run still flushes within one window.
func (b *EventBatcher) Add(runID, eventType string, data []byte) error {
	bk, dropped := b.appendEntry(runID, eventType, data)
	if dropped > 0 {
		b.logger.Warn("streambridge_buffer_overflow",
			"run_id", runID,
			"dropped_count", dropped,
		)
	}
	b.armTimer(bk)
	return nil
}

// FlushRun drains a runID's buffer immediately (used by PublishEnd) and returns
// the writer error so the caller can decide to retry. A successful flush clears
// the bucket's entries; a failed flush retains them for the next attempt.
func (b *EventBatcher) FlushRun(runID string) error {
	b.mu.Lock()
	bk, ok := b.buckets[runID]
	b.mu.Unlock()
	if !ok {
		return nil
	}
	return b.flushBucket(context.Background(), bk, false)
}

// Close stops every bucket timer. Buffered-but-unflushed events are dropped
// (the Worker is shutting down); callers should FlushRun explicitly first.
func (b *EventBatcher) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, bk := range b.buckets {
		if bk.timer != nil {
			bk.timer.Stop()
			bk.timer = nil
		}
	}
	return nil
}

// appendEntry adds the event under the batcher lock and reports how many oldest
// entries were dropped to respect MaxBuffer. It also refreshes the buffer-size
// gauge. Returns the bucket (for timer arming) and the drop count.
func (b *EventBatcher) appendEntry(runID, eventType string, data []byte) (*bucket, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	bk, ok := b.buckets[runID]
	if !ok {
		bk = &bucket{runID: runID}
		b.buckets[runID] = bk
	}
	bk.entries = append(bk.entries, batchEntry{EventType: eventType, Data: data})
	dropped := 0
	for len(bk.entries) > b.cfg.MaxBuffer {
		bk.entries = bk.entries[1:]
		dropped++
	}
	b.metrics.SetBufferSize(b.totalBufferedLocked())
	return bk, dropped
}

// armTimer arms the per-bucket window timer if none is running. The window is
// measured from the first event in the window, not the last (matches spec's
// "20ms window" semantics); later Adds within the window are batched into it.
func (b *EventBatcher) armTimer(bk *bucket) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if bk.timer != nil {
		return
	}
	bk.timer = time.AfterFunc(b.cfg.Window, func() {
		_ = b.flushBucket(context.Background(), bk, true)
	})
}

// flushBucket drains entries into the writer. If retainOnFail is true (timer
// path), a failed flush keeps the entries and rearms the timer for retry; the
// explicit FlushRun path returns the error to the caller instead.
func (b *EventBatcher) flushBucket(ctx context.Context, bk *bucket, retainOnFail bool) error {
	if b.writer == nil {
		return errBatcherNoWriter
	}
	entries := b.takeEntries(bk)
	if len(entries) == 0 {
		return nil
	}

	start := time.Now()
	_, err := b.writer.Flush(ctx, bk.runID, entries, b.cfg.MaxLen, b.cfg.TTL)
	latency := time.Since(start).Seconds()
	b.metrics.ObservePublishLatency(latency)

	if err != nil {
		// Retain the unflushed entries at the head so they retry in order.
		b.mu.Lock()
		bk.entries = append(entries, bk.entries...)
		b.metrics.SetBufferSize(b.totalBufferedLocked())
		if retainOnFail {
			bk.timer = time.AfterFunc(b.cfg.Window, func() {
				_ = b.flushBucket(context.Background(), bk, true)
			})
		} else {
			bk.timer = nil
		}
		b.mu.Unlock()
		b.logger.Warn("streambridge_flush_failed",
			"run_id", bk.runID, "error", err, "retry", retainOnFail)
		return err
	}

	// Success: count published events and clear the timer so the next Add
	// re-arms a fresh window.
	for _, e := range entries {
		b.metrics.IncPublish(e.EventType)
	}
	b.mu.Lock()
	b.metrics.SetBufferSize(b.totalBufferedLocked())
	bk.timer = nil
	b.mu.Unlock()
	return nil
}

// takeEntries snapshots and clears a bucket's entries under the lock. Returns
// nil if the bucket was already drained (timer racing FlushRun).
func (b *EventBatcher) takeEntries(bk *bucket) []batchEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	entries := bk.entries
	bk.entries = nil
	return entries
}

// totalBufferedLocked sums entry counts across all buckets for the buffer_size
// gauge. Caller MUST hold b.mu.
func (b *EventBatcher) totalBufferedLocked() int {
	total := 0
	for _, bk := range b.buckets {
		total += len(bk.entries)
	}
	return total
}
