package streambridge

import (
	"context"
	"log/slog"
	"time"

	redislib "github.com/redis/go-redis/v9"

	redisstore "github.com/PheromoneAI/pheromoneai/internal/store/redis"
)

// PublisherConfig tunes the RedisPublisher. Values come from
// config.StreamBridgeConfig; defaults applied by the cmd main.
type PublisherConfig struct {
	Window    time.Duration // batch window (20ms default)
	MaxBuffer int           // per-run buffer cap (1000 default)
	MaxLen    int64         // XADD MAXLEN ~ N (5000 default)
	TTL       time.Duration // stream key TTL (1h default)
}

// RedisPublisher implements Publisher over a Redis Stream + Pub/Sub. It composes
// an EventBatcher for the 20ms micro-batch and writes each flush through a
// single Redis pipeline (XADD * N + PUBLISH + EXPIRE). PublishEnd and
// PublishCancel bypass the batcher: end flushes + writes status, cancel is a
// bare PUBLISH that never touches the stream.
type RedisPublisher struct {
	rdb     *redisstore.Client
	cfg     PublisherConfig
	batcher *EventBatcher
	logger  *slog.Logger
}

// compile-time check: RedisPublisher is a Publisher and a streamWriter.
var (
	_ Publisher    = (*RedisPublisher)(nil)
	_ streamWriter = (*RedisPublisher)(nil)
)

// NewRedisPublisher builds a Publisher over rdb with the given batch tuning.
// metrics may be nil. The logger defaults to slog.Default().
func NewRedisPublisher(rdb *redisstore.Client, cfg PublisherConfig, metrics *Metrics) (*RedisPublisher, error) {
	// PublisherConfig and BatcherConfig share the same field layout (Window /
	// MaxBuffer / MaxLen / TTL); convert rather than re-literal so the two
	// cannot drift out of sync.
	batcher, err := NewEventBatcher(nil, BatcherConfig(cfg), metrics)
	if err != nil {
		return nil, err
	}
	p := &RedisPublisher{rdb: rdb, cfg: cfg, batcher: batcher, logger: slog.Default()}
	// The publisher is its own batcher's writer. SetWriter breaks the
	// construction cycle (batcher needs a writer, publisher needs the batcher).
	batcher.SetWriter(p)
	return p, nil
}

// Publish buffers an event through the EventBatcher (20ms window). It returns
// immediately; Redis writes happen on flush.
func (p *RedisPublisher) Publish(_ context.Context, runID, eventType string, data []byte) error {
	return p.batcher.Add(runID, eventType, data)
}

// PublishEnd flushes the run's buffered events immediately, appends an `end`
// event (not buffered), publishes a notify wake-up, and sets the status key to
// "ended" with a 1h TTL so a late Subscriber can detect completion.
func (p *RedisPublisher) PublishEnd(ctx context.Context, runID string, endData []byte) error {
	if err := p.batcher.FlushRun(runID); err != nil {
		p.logger.Warn("streambridge_publish_end_flush_failed", "run_id", runID, "error", err)
		// Continue: the end marker is more important than the trailing batch.
	}
	pipe := p.rdb.Pipeline()
	pipe.XAdd(ctx, &redislib.XAddArgs{
		Stream: streamKey(runID),
		MaxLen: p.cfg.MaxLen,
		Approx: true,
		Values: []any{"type", EventTypeEnd, "data", string(endData)},
	})
	pipe.Publish(ctx, notifyChannel(runID), "end")
	pipe.Set(ctx, statusKey(runID), "ended", p.cfg.TTL)
	pipe.Expire(ctx, streamKey(runID), p.cfg.TTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return err
	}
	p.batcher.metrics.IncPublish(EventTypeEnd)
	return nil
}

// PublishCancel sends the cancel signal on the run's cancel Stream. It XADDs
// one entry (action=interrupt) to run:{runID}:cancel and refreshes its 1h TTL.
// It does NOT touch the event stream and does NOT write the status key — cancel
// is control plane only. The Worker's SubscribeCancel XREADs this stream; a
// durable entry (vs the old Pub/Sub fire-and-forget) means a cancel issued while
// the Worker was between subscriptions is still delivered on the next XREAD.
func (p *RedisPublisher) PublishCancel(ctx context.Context, runID string) error {
	pipe := p.rdb.Pipeline()
	pipe.XAdd(ctx, &redislib.XAddArgs{
		Stream: cancelChannel(runID),
		Values: []any{"action", "interrupt"},
	})
	pipe.Expire(ctx, cancelChannel(runID), p.cfg.TTL)
	_, err := pipe.Exec(ctx)
	return err
}

// PublishStatus PUBLISHes the run's terminal status to run:{runID}:status so an
// a2a_call synchronous waiter (SUBSCRIBEd to that Pub/Sub channel) wakes the
// instant the run ends. It is fire-and-forget (Pub/Sub, no persistence): the
// waiter polls the run status first to catch a run that already finished before
// it SUBSCRIBEd, so a missed message is not lost. The status value is the bare
// terminal status string ("success"/"failed"/"cancelled"/"timeout").
func (p *RedisPublisher) PublishStatus(ctx context.Context, runID, status string) error {
	return p.rdb.Publish(ctx, statusChannel(runID), status).Err()
}

// Close stops the batcher's timers. Buffered events are dropped (the Worker is
// shutting down); flush PublishEnd first if a clean end marker matters.
func (p *RedisPublisher) Close() error {
	return p.batcher.Close()
}

// Flush is the streamWriter hook the EventBatcher calls. It writes the batched
// entries through one Redis pipeline (XADD * N + one PUBLISH + one EXPIRE) so a
// 20ms window of events costs a single round-trip. The first XADD carries the
// MAXLEN trim; subsequent ones omit it (one trim per flush is enough).
func (p *RedisPublisher) Flush(ctx context.Context, runID string, entries []batchEntry, maxlen int64, ttl time.Duration) (string, error) {
	pipe := p.rdb.Pipeline()
	key := streamKey(runID)
	var lastCmd *redislib.StringCmd
	for i, e := range entries {
		args := &redislib.XAddArgs{
			Stream: key,
			Values: []any{"type", e.EventType, "data", string(e.Data)},
		}
		if i == 0 {
			args.MaxLen = maxlen
			args.Approx = true // "~" approximate trim, cheaper than exact
		}
		lastCmd = pipe.XAdd(ctx, args)
	}
	pipe.Publish(ctx, notifyChannel(runID), "events")
	pipe.Expire(ctx, key, ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return "", err
	}
	lastID := ""
	if lastCmd != nil {
		lastID, _ = lastCmd.Result()
	}
	return lastID, nil
}
